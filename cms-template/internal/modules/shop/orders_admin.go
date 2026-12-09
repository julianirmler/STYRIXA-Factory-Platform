package shop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Shop · Bestellungen (Session 5.5, minimal): Liste, Detail mit allen
// Snapshots (Positionen, Steuertöpfe, Zustimmungen, Rechtstext-Fassungen,
// Ereignisse), Zahlungseingang bei Vorkasse bestätigen, offene Bestellung
// stornieren. Nur Admins. Erstattungen, Rechnungen und Widerrufe folgen in
// 5.7/5.8.

func (m *module) mountOrders(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/shop/orders", m.orderList)
	mux.HandleFunc("GET /admin/shop/orders/{number}", m.orderDetail)
	mux.HandleFunc("POST /admin/shop/orders/{number}/paid", m.orderMarkPaid)
	mux.HandleFunc("POST /admin/shop/orders/{number}/cancel", m.orderCancel)
	mux.HandleFunc("POST /admin/shop/orders/{number}/mail/{id}", m.orderResendMail)
	mux.HandleFunc("POST /admin/shop/orders/{number}/downloads", m.orderRenewDownloads)
	mux.HandleFunc("GET /admin/shop/orders/{number}/vertragsunterlagen.pdf", m.orderContractPDF)
}

var orderStatusLabels = map[string]string{
	"pending": "wartet auf Zahlung", "paid": "bezahlt", "processing": "in Bearbeitung", "shipped": "versendet",
	"completed": "abgeschlossen", "cancelled": "storniert", "refunded": "erstattet",
}

var paymentStatusLabels = map[string]string{
	PayOpen: "offen", PayProcessing: "in Prüfung", PayPaid: "bezahlt", PayFailed: "fehlgeschlagen", PayExpired: "abgelaufen",
	PayRefunded: "erstattet", PayPartiallyRefunded: "teilweise erstattet",
}

var providerLabels = map[string]string{"stripe": "Stripe", "prepayment": "Vorkasse"}

var consentLabels = map[string]string{
	consentTerms: "AGB akzeptiert", consentDigitalStart: "Download: sofortige Bereitstellung", consentDigitalLoss: "Download: Verlust des Widerrufsrechts bestätigt",
	consentServiceStart: "Dienstleistung: Beginn vor Fristende verlangt", consentServiceAck: "Dienstleistung: anteilige Zahlung bestätigt", consentAge: "Alter bestätigt",
}

var legalKindLabels = map[string]string{
	string(core.LegalTerms): "AGB", string(core.LegalWithdrawal): "Widerrufsbelehrung",
	string(core.LegalWithdrawalForm): "Muster-Widerrufsformular", string(core.LegalPrivacy): "Datenschutzerklärung",
}

// ---------- Liste ----------

type orderListRow struct {
	Number, Created, Email, Total, Provider, PayStatus, Status, StatusKey string
	Oversold                                                              bool
	MinAge                                                                int
}

type orderListView struct {
	Tabs   []tab
	Status string
	Query  string
	Rows   []orderListRow
	Saved  string
}

// orderFilters: Reiter der Liste (Wert von ?status=).
var orderFilters = []struct{ Key, Label, Where string }{
	{"", "Alle", "1=1"},
	{"pending", "Offen", "status = 'pending'"},
	{"paid", "Bezahlt", "status IN ('paid', 'processing')"},
	{"ueberverkauf", "Überverkauf", "oversold = 1 AND status IN ('paid', 'processing')"},
	{"cancelled", "Storniert", "status = 'cancelled'"},
}

func (m *module) orderList(w http.ResponseWriter, r *http.Request) {
	if m.d.DB == nil || m.d.Admin == nil {
		http.Error(w, msgUnavailable, http.StatusServiceUnavailable)
		return
	}
	ctx := r.Context()
	fail := func(err error) {
		slog.Error("shop: Bestellungen", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
	}
	e, err := m.env(ctx)
	if err != nil {
		fail(err)
		return
	}
	v := orderListView{Status: r.URL.Query().Get("status"), Query: strings.TrimSpace(r.URL.Query().Get("q")), Saved: r.URL.Query().Get("gespeichert")}
	if len(v.Query) > 100 {
		v.Query = v.Query[:100]
	}
	where := ""
	for _, f := range orderFilters {
		var n int
		if err := m.d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM shop_orders WHERE `+f.Where).Scan(&n); err != nil {
			fail(err)
			return
		}
		u := pathOrders
		if f.Key != "" {
			u += "?status=" + f.Key
		}
		v.Tabs = append(v.Tabs, tab{Label: f.Label, URL: u, Count: n, Current: f.Key == v.Status})
		if f.Key == v.Status {
			where = f.Where
		}
	}
	if where == "" {
		v.Status, where = "", "1=1"
		v.Tabs[0].Current = true
	}
	args := []any{}
	if v.Query != "" {
		where += ` AND (number LIKE ? ESCAPE '\' OR customer_email LIKE ? ESCAPE '\')`
		like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(v.Query) + "%"
		args = append(args, like, like)
	}
	rows, err := m.d.DB.QueryContext(ctx, `SELECT number, created_at, customer_email, total_cents, payment_provider, payment_status,
		status, oversold, min_age FROM shop_orders WHERE `+where+` ORDER BY id DESC LIMIT 200`, args...)
	if err != nil {
		fail(err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var o orderListRow
		var total int64
		if err := rows.Scan(&o.Number, &o.Created, &o.Email, &total, &o.Provider, &o.PayStatus, &o.StatusKey, &o.Oversold, &o.MinAge); err != nil {
			fail(err)
			return
		}
		o.Total, o.Status = e.money(Cents(total)), orderStatusLabels[o.StatusKey]
		o.Provider, o.PayStatus = providerLabels[o.Provider], paymentStatusLabels[o.PayStatus]
		o.Created = adminTime(o.Created)
		v.Rows = append(v.Rows, o)
	}
	if err := rows.Err(); err != nil {
		fail(err)
		return
	}
	m.d.Admin.Render(w, r, http.StatusOK, core.AdminPage{Title: "Shop · Bestellungen", Template: "shop/orders.html", Data: struct {
		orderListView
		Disclaimer string
		Ready      *readyState
	}{v, core.LegalDisclaimer, m.readyState(ctx)}})
}

// adminTime kürzt „2026-12-08 10:15:00“ (UTC) auf „2026-12-08 10:15 UTC“.
func adminTime(s string) string {
	if len(s) >= 16 {
		return s[:16] + " UTC"
	}
	return s
}

// ---------- Detail ----------

type orderItemView struct {
	SKU, Title, Variant, Type, TypeKey, Price, Total, Rate, Supply string
	Qty                                                            int64
	DeliveryDays                                                   int
}

type orderDetailView struct {
	Number, Created, Email, Status, StatusKey, PayStatus, PayStatusKey, Provider, ProviderKey, PaymentRef, ShipMethod string
	Billing, Shipping                                                                                                 *address
	Subtotal, Shipping2, Total, Tax                                                                                   string
	Items                                                                                                             []orderItemView
	Taxes                                                                                                             []string
	Consents                                                                                                          []struct{ Label, Text, At string }
	Legal                                                                                                             []struct {
		Label    string
		Revision int64
	}
	Events                             []struct{ At, Kind, Data string }
	Oversold, ServiceEarly, HasService bool
	MinAge                             int
	CanMarkPaid, CanCancel             bool
	Error, Saved                       string
	Mails                              []orderMailView
	Grants                             []orderGrantView
	CanRenew                           bool
	Withdrawals                        []withdrawalRow
	Money                              orderMoneyView
}

type orderMailView struct {
	ID                             int64
	Kind, Status, StatusKey, Error string
	Attempts                       int
	SentAt                         string
	CanResend                      bool
}

type orderGrantView struct {
	Name, Until string
	Uses, Max   int64
	Expired     bool
}

var mailStatusLabels = map[string]string{"pending": "wartet", "sending": "wird gesendet", "sent": "gesendet", "failed": "fehlgeschlagen"}

var errOrderState = inputError("Die Bestellung ist nicht mehr in diesem Zustand – bitte die Seite neu laden.")

func (m *module) loadOrder(ctx context.Context, e reqEnv, number string) (orderDetailView, int64, error) {
	var v orderDetailView
	var id, subtotal, shipping, total, tax int64
	var billing, ship string
	var ref, shipMethod sql.NullString
	err := m.d.DB.QueryRowContext(ctx, `SELECT id, number, created_at, customer_email, status, payment_status, payment_provider,
		payment_ref, shipping_method, billing_json, shipping_json, subtotal_cents, shipping_cents, total_cents, tax_cents,
		oversold, service_early, min_age FROM shop_orders WHERE number = ?`, number).
		Scan(&id, &v.Number, &v.Created, &v.Email, &v.StatusKey, &v.PayStatusKey, &v.ProviderKey, &ref, &shipMethod,
			&billing, &ship, &subtotal, &shipping, &total, &tax, &v.Oversold, &v.ServiceEarly, &v.MinAge)
	if errors.Is(err, sql.ErrNoRows) {
		return v, 0, errNotFound
	}
	if err != nil {
		return v, 0, err
	}
	v.Created, v.PaymentRef, v.ShipMethod = adminTime(v.Created), ref.String, shipMethod.String
	v.Status, v.PayStatus, v.Provider = orderStatusLabels[v.StatusKey], paymentStatusLabels[v.PayStatusKey], providerLabels[v.ProviderKey]
	v.Subtotal, v.Shipping2, v.Total, v.Tax = e.money(Cents(subtotal)), e.money(Cents(shipping)), e.money(Cents(total)), e.money(Cents(tax))
	var b, s address
	// Nur zur Anzeige: Ländercode als Name.
	if json.Unmarshal([]byte(billing), &b) == nil && b.Name != "" {
		b.Country = core.CountryName(b.Country)
		v.Billing = &b
	}
	if json.Unmarshal([]byte(ship), &s) == nil && s.Name != "" {
		s.Country = core.CountryName(s.Country)
		v.Shipping = &s
	}
	v.CanMarkPaid = v.ProviderKey == "prepayment" && v.StatusKey == "pending" && v.PayStatusKey == PayOpen
	v.CanCancel = v.StatusKey == "pending" && v.PayStatusKey != PayPaid && v.PayStatusKey != PayProcessing

	rows, err := m.d.DB.QueryContext(ctx, `SELECT sku, title, variant_name, product_type, qty, unit_price_cents, line_total_cents,
		tax_rate_bp, supply_country, delivery_days FROM shop_order_items WHERE order_id = ? ORDER BY id`, id)
	if err != nil {
		return v, id, err
	}
	for rows.Next() {
		var it orderItemView
		var price, lt, bp int64
		if err := rows.Scan(&it.SKU, &it.Title, &it.Variant, &it.Type, &it.Qty, &price, &lt, &bp, &it.Supply, &it.DeliveryDays); err != nil {
			rows.Close()
			return v, id, err
		}
		it.Price, it.Total, it.Rate = e.money(Cents(price)), e.money(Cents(lt)), rateText(bp)+" %"
		v.HasService = v.HasService || it.Type == TypeService
		it.TypeKey, it.Type = it.Type, typeLabel(it.Type)
		v.Items = append(v.Items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return v, id, err
	}
	trows, err := m.d.DB.QueryContext(ctx, `SELECT supply_country, tax_country, rate_bp, gross_cents, tax_cents FROM shop_order_taxes
		WHERE order_id = ? ORDER BY tax_country, rate_bp DESC`, id)
	if err != nil {
		return v, id, err
	}
	for trows.Next() {
		var sc, tc string
		var bp, g, t int64
		if err := trows.Scan(&sc, &tc, &bp, &g, &t); err != nil {
			trows.Close()
			return v, id, err
		}
		v.Taxes = append(v.Taxes, core.CountryName(tc)+" "+rateText(bp)+" %: brutto "+e.money(Cents(g))+", USt. "+e.money(Cents(t))+
			" (Leistungsort "+core.CountryName(sc)+")")
	}
	trows.Close()
	if err := trows.Err(); err != nil {
		return v, id, err
	}
	crows, err := m.d.DB.QueryContext(ctx, `SELECT kind, text, given_at FROM shop_order_consents WHERE order_id = ? ORDER BY rowid`, id)
	if err != nil {
		return v, id, err
	}
	for crows.Next() {
		var c struct{ Label, Text, At string }
		var kind string
		if err := crows.Scan(&kind, &c.Text, &c.At); err != nil {
			crows.Close()
			return v, id, err
		}
		c.Label = consentLabels[kind]
		v.Consents = append(v.Consents, c)
	}
	crows.Close()
	if err := crows.Err(); err != nil {
		return v, id, err
	}
	lrows, err := m.d.DB.QueryContext(ctx, `SELECT kind, revision_id FROM shop_order_legal WHERE order_id = ? ORDER BY kind`, id)
	if err != nil {
		return v, id, err
	}
	for lrows.Next() {
		var l struct {
			Label    string
			Revision int64
		}
		var kind string
		if err := lrows.Scan(&kind, &l.Revision); err != nil {
			lrows.Close()
			return v, id, err
		}
		l.Label = legalKindLabels[kind]
		v.Legal = append(v.Legal, l)
	}
	lrows.Close()
	if err := lrows.Err(); err != nil {
		return v, id, err
	}
	erows, err := m.d.DB.QueryContext(ctx, `SELECT at, kind, data FROM shop_order_events WHERE order_id = ? ORDER BY rowid`, id)
	if err != nil {
		return v, id, err
	}
	for erows.Next() {
		var ev struct{ At, Kind, Data string }
		if err := erows.Scan(&ev.At, &ev.Kind, &ev.Data); err != nil {
			erows.Close()
			return v, id, err
		}
		ev.At = adminTime(ev.At)
		v.Events = append(v.Events, ev)
	}
	erows.Close()
	if err := erows.Err(); err != nil {
		return v, id, err
	}
	if err := m.loadOrderMails(ctx, id, &v); err != nil {
		return v, id, err
	}
	if err := m.loadOrderMoney(ctx, e, id, &v); err != nil {
		return v, id, err
	}
	return v, id, nil
}

// loadOrderMails: Mail-Warteschlange und Download-Freigaben (5.6).
func (m *module) loadOrderMails(ctx context.Context, id int64, v *orderDetailView) error {
	rows, err := m.d.DB.QueryContext(ctx, `SELECT id, kind, status, attempts, last_error, COALESCE(sent_at, '')
		FROM shop_mail_outbox WHERE order_id = ? ORDER BY id`, id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var mv orderMailView
		if err := rows.Scan(&mv.ID, &mv.Kind, &mv.StatusKey, &mv.Attempts, &mv.Error, &mv.SentAt); err != nil {
			rows.Close()
			return err
		}
		mv.Kind, mv.Status, mv.SentAt = mailKindLabels[mv.Kind], mailStatusLabels[mv.StatusKey], adminTime(mv.SentAt)
		mv.CanResend = mv.StatusKey == "sent" || mv.StatusKey == "failed"
		v.Mails = append(v.Mails, mv)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	grows, err := m.d.DB.QueryContext(ctx, `SELECT d.name, g.expires_at, g.uses, g.max_uses FROM shop_download_grants g
		JOIN shop_downloads d ON d.id = g.download_id WHERE g.order_id = ? ORDER BY g.id`, id)
	if err != nil {
		return err
	}
	defer grows.Close()
	now := time.Now().Unix()
	for grows.Next() {
		var g orderGrantView
		var exp int64
		if err := grows.Scan(&g.Name, &exp, &g.Uses, &g.Max); err != nil {
			return err
		}
		g.Until, g.Expired = time.Unix(exp, 0).UTC().Format("02.01.2006 15:04")+" UTC", exp <= now || g.Uses >= g.Max
		v.Grants = append(v.Grants, g)
	}
	wrows, err := m.d.DB.QueryContext(ctx, `SELECT id, received_at, status FROM shop_withdrawals WHERE order_id = ? ORDER BY id`, id)
	if err != nil {
		return err
	}
	for wrows.Next() {
		var x withdrawalRow
		if err := wrows.Scan(&x.ID, &x.At, &x.StatusKey); err != nil {
			wrows.Close()
			return err
		}
		x.Ref, x.Status = withdrawalRef(x.ID), withdrawalStatusLabel(x.StatusKey)
		if t, err := time.ParseInLocation(historyLayout, x.At, time.UTC); err == nil {
			x.At = adminLocal(t)
		}
		v.Withdrawals = append(v.Withdrawals, x)
	}
	wrows.Close()
	if err := wrows.Err(); err != nil {
		return err
	}
	v.CanRenew = v.PayStatusKey == PayPaid && v.StatusKey != "cancelled" && v.StatusKey != "refunded" && len(v.Grants) > 0
	return grows.Err()
}

func typeLabel(t string) string {
	for _, o := range productTypes {
		if o.Value == t {
			return o.Label
		}
	}
	return t
}

func (m *module) orderDetail(w http.ResponseWriter, r *http.Request) {
	m.renderOrder(w, r, http.StatusOK, "", r.URL.Query().Get("gespeichert"))
}

func (m *module) renderOrder(w http.ResponseWriter, r *http.Request, status int, msg, saved string) {
	if m.d.DB == nil || m.d.Admin == nil {
		http.Error(w, msgUnavailable, http.StatusServiceUnavailable)
		return
	}
	ctx := r.Context()
	e, err := m.env(ctx)
	var v orderDetailView
	if err == nil {
		v, _, err = m.loadOrder(ctx, e, r.PathValue("number"))
	}
	if errors.Is(err, errNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		slog.Error("shop: Bestellung", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	v.Error, v.Saved = msg, saved
	m.d.Admin.Render(w, r, status, core.AdminPage{Title: "Bestellung " + v.Number, Template: "shop/order.html", Data: v})
}

// markPaid bestätigt den Zahlungseingang einer Vorkasse-Bestellung: Status
// bezahlt, paid_at (OSS-Quartal), Lager sinkt – in einer Transaktion.
func markPaid(ctx context.Context, db *sql.DB, number string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM shop_orders WHERE number = ? AND payment_provider = 'prepayment'
		AND status = 'pending' AND payment_status = 'open'`, number).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return errOrderState
	}
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE shop_orders SET status = 'paid', payment_status = 'paid',
		paid_at = COALESCE(paid_at, datetime('now')), updated_at = datetime('now') WHERE id = ?`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO shop_order_events (order_id, kind, data) VALUES (?, 'payment', ?)`,
		id, "Zahlungseingang (Vorkasse) im Admin bestätigt"); err != nil {
		return err
	}
	if err = onPaid(ctx, tx, id, "prepayment", time.Now()); err != nil {
		return err
	}
	return tx.Commit()
}

// cancelPending storniert eine noch nicht bezahlte Bestellung.
func cancelPending(ctx context.Context, db *sql.DB, number, reason string) error {
	res, err := db.ExecContext(ctx, `UPDATE shop_orders SET status = 'cancelled', updated_at = datetime('now')
		WHERE number = ? AND status = 'pending' AND payment_status NOT IN ('paid', 'processing')`, number)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errOrderState
	}
	_, err = db.ExecContext(ctx, `INSERT INTO shop_order_events (order_id, kind, data)
		SELECT id, 'status_change', ? FROM shop_orders WHERE number = ?`, "storniert im Admin"+reason, number)
	return err
}

func (m *module) orderAction(w http.ResponseWriter, r *http.Request, do func(ctx context.Context, number string) error, saved string) {
	if m.d.DB == nil {
		http.Error(w, msgUnavailable, http.StatusServiceUnavailable)
		return
	}
	number := r.PathValue("number")
	err := do(r.Context(), number)
	if msg := userMsg(err); msg != "" {
		m.renderOrder(w, r, http.StatusConflict, msg, "")
		return
	}
	if err != nil {
		slog.Error("shop: Bestellung ändern", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, pathOrders+"/"+url.PathEscape(number)+"?gespeichert="+saved, http.StatusSeeOther)
}

func (m *module) orderMarkPaid(w http.ResponseWriter, r *http.Request) {
	m.orderAction(w, r, func(ctx context.Context, n string) error {
		if err := markPaid(ctx, m.d.DB, n); err != nil {
			return err
		}
		// Ohne Ware ist mit der Zahlung geliefert: Rechnung sofort (5.8).
		_, err := m.issueDue(ctx, time.Now())
		return err
	}, "bezahlt")
	m.kickMail(r)
}

// orderResendMail: „Erneut senden“ für einen Eintrag der Mail-Warteschlange.
func (m *module) orderResendMail(w http.ResponseWriter, r *http.Request) {
	outboxID, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	m.orderAction(w, r, func(ctx context.Context, n string) error {
		var orderID int64
		if err := m.d.DB.QueryRowContext(ctx, `SELECT id FROM shop_orders WHERE number = ?`, n).Scan(&orderID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return errOrderState
			}
			return err
		}
		return resendMail(ctx, m.d.DB, "order_id", orderID, outboxID, time.Now())
	}, "mail")
	m.kickMail(r)
}

// orderRenewDownloads: neue Download-Links (30 Tage, 10 Abrufe) per Mail.
func (m *module) orderRenewDownloads(w http.ResponseWriter, r *http.Request) {
	m.orderAction(w, r, func(ctx context.Context, n string) error { return renewGrants(ctx, m.d.DB, n, time.Now()) }, "downloads")
	m.kickMail(r)
}

// orderContractPDF zeigt die Vertragsunterlagen so, wie der Kunde sie bekommt.
func (m *module) orderContractPDF(w http.ResponseWriter, r *http.Request) {
	if m.d.DB == nil {
		http.Error(w, msgUnavailable, http.StatusServiceUnavailable)
		return
	}
	ctx := r.Context()
	var id int64
	err := m.d.DB.QueryRowContext(ctx, `SELECT id FROM shop_orders WHERE number = ?`, r.PathValue("number")).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	var b []byte
	if err == nil {
		var o orderDoc
		var me mailEnv
		if o, err = m.loadOrderDoc(ctx, id); err == nil {
			if me, err = m.mailEnv(ctx); err == nil {
				b, err = m.contractPDF(ctx, o, me)
			}
		}
	}
	if err != nil {
		slog.Error("shop: Vertragsunterlagen", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `inline; filename="Vertragsunterlagen.pdf"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(b)
}

func (m *module) orderCancel(w http.ResponseWriter, r *http.Request) {
	reason := cleanLine(r.PostFormValue("reason"))
	if len([]rune(reason)) > 200 {
		reason = string([]rune(reason)[:200])
	}
	if reason != "" {
		reason = ": " + reason
	}
	m.orderAction(w, r, func(ctx context.Context, n string) error { return cancelPending(ctx, m.d.DB, n, reason) }, "storniert")
}
