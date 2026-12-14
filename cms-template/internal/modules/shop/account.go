package shop

import (
	"bytes"
	"context"
	"database/sql"
	"embed"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Kundenkonto: Bestellungen, Belege und Downloads (Session 5.9). Nur, wenn es
// Kundenkonten gibt (core.CustomerAccounts, mod_users). Zuordnung über die
// bestätigte E-Mail-Adresse des Kontos – auch frühere Gastbestellungen
// (Entscheidung 09.12.2026). Anonymisierte Bestellungen erscheinen nicht.

//go:embed public/account.html
var accountFS embed.FS

var accountTmpl = sync.OnceValue(func() *template.Template {
	return template.Must(template.New("account").ParseFS(accountFS, "public/account.html"))
})

const pathAccountOrders = "/konto/bestellungen"

// AccountLinks implementiert core.AccountSection.
func (m *module) AccountLinks() []core.AccountLink {
	return []core.AccountLink{{Title: "Bestellungen", Text: "Status, Rechnungen, Vertragsunterlagen und Downloads.", Path: pathAccountOrders}}
}

func (m *module) mountAccount(mux *http.ServeMux) {
	if m.d.DB == nil || !core.CustomerAccountsOn(m.d.Modules) {
		return
	}
	db := m.d.DB
	mux.Handle("GET /konto/bestellungen", core.RequireCustomer(db, m.accountOrders))
	mux.Handle("GET /konto/bestellungen/{number}", core.RequireCustomer(db, m.accountOrder))
	mux.Handle("GET /konto/bestellungen/{number}/beleg/{id}", core.RequireCustomer(db, m.accountInvoicePDF))
	mux.Handle("GET /konto/bestellungen/{number}/vertragsunterlagen.pdf", core.RequireCustomer(db, m.accountContractPDF))
}

func (m *module) renderAccount(w http.ResponseWriter, r *http.Request, name, title string, data any) {
	var b bytes.Buffer
	if err := accountTmpl().ExecuteTemplate(&b, name, data); err != nil {
		m.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if m.d.Site == nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(b.Bytes())
		return
	}
	m.d.Site.Page(w, r, http.StatusOK, core.PublicView{Title: title, Path: r.URL.Path, NoIndex: true, NoStore: true,
		Body: template.HTML(b.String())})
}

type accountOrderRow struct{ Number, Date, Status, Total string }

func (m *module) accountOrders(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cu, _ := core.CurrentCustomer(ctx)
	e, err := m.env(ctx)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	rows, err := m.d.DB.QueryContext(ctx, `SELECT number, created_at, status, total_cents FROM shop_orders
		WHERE customer_email = ? COLLATE NOCASE AND anonymized_at IS NULL ORDER BY created_at DESC, id DESC`, cu.Email)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	defer rows.Close()
	var out []accountOrderRow
	for rows.Next() {
		var o accountOrderRow
		var created, status string
		var total int64
		if err := rows.Scan(&o.Number, &created, &status, &total); err != nil {
			m.fail(w, r, err)
			return
		}
		t, _ := time.ParseInLocation(historyLayout, created, time.UTC)
		o.Date, o.Status, o.Total = localDate(t), orderStatusLabels[status], e.money(Cents(total))
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		m.fail(w, r, err)
		return
	}
	m.renderAccount(w, r, "orders", "Meine Bestellungen", map[string]any{"Orders": out})
}

// ownOrder liefert die ID der Bestellung {number}, wenn sie zum Konto gehört.
func (m *module) ownOrder(ctx context.Context, r *http.Request) (int64, error) {
	cu, _ := core.CurrentCustomer(ctx)
	var id int64
	err := m.d.DB.QueryRowContext(ctx, `SELECT id FROM shop_orders WHERE number = ? AND customer_email = ? COLLATE NOCASE
		AND anonymized_at IS NULL`, r.PathValue("number"), cu.Email).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errNotFound
	}
	return id, err
}

func (m *module) accountNotFound(w http.ResponseWriter, r *http.Request, err error) bool {
	if errors.Is(err, errNotFound) {
		if m.d.Site != nil {
			m.d.Site.Error(w, r, http.StatusNotFound)
		} else {
			http.NotFound(w, r)
		}
		return true
	}
	if err != nil {
		m.fail(w, r, err)
		return true
	}
	return false
}

type accountDoc struct {
	ID                  int64
	Title, Number, Date string
}

type accountDownload struct{ Name, URL, Until string }

func (m *module) accountOrder(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := m.ownOrder(ctx, r)
	if m.accountNotFound(w, r, err) {
		return
	}
	o, err := m.loadOrderDoc(ctx, id)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	e, err := m.env(ctx)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	var tracking sql.NullString
	if err := m.d.DB.QueryRowContext(ctx, `SELECT tracking_number FROM shop_orders WHERE id = ?`, id).Scan(&tracking); err != nil {
		m.fail(w, r, err)
		return
	}
	type item struct {
		Name string
		Qty  int64
		Line string
	}
	var items []item
	for _, it := range o.Items {
		items = append(items, item{Name: it.Name(), Qty: it.Qty, Line: e.money(it.Line)})
	}
	docs, err := m.accountDocs(ctx, id)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	links, err := m.grantLinks(ctx, o, requestBase(e.siteURL, r))
	if err != nil {
		m.fail(w, r, err)
		return
	}
	var dls []accountDownload
	for _, l := range links {
		if l.Expires.After(e.now) {
			dls = append(dls, accountDownload{Name: l.Name, URL: l.URL, Until: localDate(l.Expires)})
		}
	}
	note := ""
	if o.HasDigital && len(dls) == 0 {
		note = "Download-Links erscheinen hier nach Zahlungseingang und gelten 30 Tage. Ist ein Link abgelaufen, schicken wir Ihnen gern einen neuen."
	}
	m.renderAccount(w, r, "order", "Bestellung "+o.Number, map[string]any{
		"Number": o.Number, "Date": localDate(o.Created), "Status": orderStatusLabels[o.Status],
		"Payment": providerLabels[o.Provider] + " – " + paymentStatusLabels[o.PayStatus], "Tracking": tracking.String,
		"Items": items, "Total": e.money(o.Total), "Docs": docs, "Downloads": dls, "DownloadsNote": note,
		"WithdrawURL": core.PathWithdraw, "WithdrawText": core.TextWithdraw,
	})
}

func (m *module) accountDocs(ctx context.Context, orderID int64) ([]accountDoc, error) {
	rows, err := m.d.DB.QueryContext(ctx, `SELECT id, kind, number, issued_at FROM shop_invoices WHERE order_id = ? ORDER BY id`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []accountDoc
	for rows.Next() {
		var d accountDoc
		var kind, issued string
		if err := rows.Scan(&d.ID, &kind, &d.Number, &issued); err != nil {
			return nil, err
		}
		d.Title = textInvoiceTitle
		if kind == kindCreditNote {
			d.Title = textCreditTitle
		}
		t, _ := time.ParseInLocation(historyLayout, issued, time.UTC)
		d.Date = localDate(t)
		out = append(out, d)
	}
	return out, rows.Err()
}

func writePDF(w http.ResponseWriter, name string, b []byte) {
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `inline; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(b)
}

func (m *module) accountInvoicePDF(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	orderID, err := m.ownOrder(ctx, r)
	if m.accountNotFound(w, r, err) {
		return
	}
	id, _ := strconv.ParseInt(strings.TrimSuffix(r.PathValue("id"), ".pdf"), 10, 64)
	var n int
	if err := m.d.DB.QueryRowContext(ctx, `SELECT count(*) FROM shop_invoices WHERE id = ? AND order_id = ?`, id, orderID).Scan(&n); err != nil {
		m.fail(w, r, err)
		return
	}
	if n != 1 {
		m.accountNotFound(w, r, errNotFound)
		return
	}
	b, d, err := m.invoicePDFBytes(ctx, id)
	if err != nil {
		slog.Error("shop: Beleg-PDF (Konto)", "err", err)
		m.fail(w, r, err)
		return
	}
	writePDF(w, d.title()+"-"+d.Number+".pdf", b)
}

func (m *module) accountContractPDF(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := m.ownOrder(ctx, r)
	if m.accountNotFound(w, r, err) {
		return
	}
	o, err := m.loadOrderDoc(ctx, id)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	me, err := m.mailEnv(ctx)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	b, err := m.contractPDF(ctx, o, me)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	writePDF(w, "Vertragsunterlagen.pdf", b)
}
