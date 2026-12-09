package shop

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Bestell-Admin für Versand, Belege und Erstattungen (Session 5.8).

func (m *module) mountInvoices(mux *http.ServeMux) {
	mux.HandleFunc("POST /admin/shop/orders/{number}/shipped", m.orderShipped)
	mux.HandleFunc("GET /admin/shop/orders/{number}/beleg/{id}", m.orderInvoicePDF)
	mux.HandleFunc("POST /admin/shop/orders/{number}/refund", m.orderRefund)
	mux.HandleFunc("POST /admin/shop/orders/{number}/refund/{id}/retry", m.orderRefundRetry)
}

type invoiceRow struct {
	ID                        int64
	Kind, Number, Date, Total string
	Ref                       string
}

type refundItemView struct {
	ID         int64
	Name, Unit string
	Max        int64
}

// orderMoneyView ergänzt das Bestelldetail um 5.8.
type orderMoneyView struct {
	Invoices       []invoiceRow
	Refunds        []refundView
	RefundItems    []refundItemView
	CanShip        bool
	ShippedAt      string
	Tracking       string
	CanRefund      bool
	RefundStripe   bool
	RefundShipping string // Betrag, wenn der Versand noch erstattbar ist
	CancelledPaid  bool   // Zahlung auf stornierte Bestellung
	ExternalRefund string // laut Anbieter mehr erstattet als erfasst
	RefundOpen     string // noch erstattbarer Betrag
	InvoicePending bool   // bezahlt, Ware noch nicht versendet
}

func (m *module) loadOrderMoney(ctx context.Context, e reqEnv, id int64, v *orderDetailView) error {
	var status, pay, provider string
	var shipped, tracking sql.NullString
	var total, provRefunded int64
	var skip bool
	if err := m.d.DB.QueryRowContext(ctx, `SELECT status, payment_status, payment_provider, shipped_at, tracking_number, total_cents,
		provider_refunded_cents, invoice_skip FROM shop_orders WHERE id = ?`, id).
		Scan(&status, &pay, &provider, &shipped, &tracking, &total, &provRefunded, &skip); err != nil {
		return err
	}
	mv := &v.Money
	if shipped.Valid {
		if t, err := time.ParseInLocation(historyLayout, shipped.String, time.UTC); err == nil {
			mv.ShippedAt = adminLocal(t)
		}
	}
	mv.Tracking = tracking.String
	rows, err := m.d.DB.QueryContext(ctx, `SELECT v.id, v.kind, v.number, v.issued_at, v.total_cents, COALESCE(r.number, '')
		FROM shop_invoices v LEFT JOIN shop_invoices r ON r.id = v.ref_invoice_id WHERE v.order_id = ? ORDER BY v.id`, id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var r invoiceRow
		var t int64
		if err := rows.Scan(&r.ID, &r.Kind, &r.Number, &r.Date, &t, &r.Ref); err != nil {
			rows.Close()
			return err
		}
		if r.Kind == kindCreditNote {
			r.Kind, r.Total = textCreditTitle, "-"+e.money(Cents(t))
		} else {
			r.Kind, r.Total = textInvoiceTitle, e.money(Cents(t))
		}
		if at, err := time.ParseInLocation(historyLayout, r.Date, time.UTC); err == nil {
			r.Date = localDate(at)
		}
		mv.Invoices = append(mv.Invoices, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if mv.Refunds, err = m.loadRefunds(ctx, e, id); err != nil {
		return err
	}

	physical := false
	for _, it := range v.Items {
		physical = physical || it.TypeKey == TypePhysical
	}
	paid := pay == PayPaid || pay == PayPartiallyRefunded
	mv.CanShip = paid && physical && (status == "paid" || status == "processing")
	mv.InvoicePending = mv.CanShip && !skip && len(mv.Invoices) == 0
	mv.CancelledPaid = status == "cancelled" && paid

	done, err := loadRefunded(ctx, m.d.DB, id, true)
	if err != nil {
		return err
	}
	if Cents(provRefunded) > done.amount {
		mv.ExternalRefund = e.money(Cents(provRefunded) - done.amount)
	}
	open := Cents(total) - done.amount
	busy := false
	for _, r := range mv.Refunds {
		busy = busy || r.StatusKey != "done"
	}
	mv.CanRefund = open > 0 && !busy && (paid || mv.ExternalRefund != "")
	mv.RefundStripe = provider == "stripe" && paid
	mv.RefundOpen = e.money(open)
	if !mv.CanRefund {
		return nil
	}
	o, err := m.loadOrderDoc(ctx, id)
	if err != nil {
		return err
	}
	for _, it := range o.Items {
		if n := it.Qty - done.qty[it.ID]; n > 0 {
			mv.RefundItems = append(mv.RefundItems, refundItemView{ID: it.ID, Name: it.Name(), Unit: e.money(it.Unit), Max: n})
		}
	}
	if o.ShippingCost > 0 && done.shipping == 0 {
		mv.RefundShipping = e.money(o.ShippingCost)
	}
	return nil
}

// ---------- Versand ----------

var errNotShippable = inputError("Nur bezahlte Bestellungen mit Ware können als versendet markiert werden.")

// markShipped setzt eine bezahlte Bestellung mit Ware auf „versendet“; die
// Rechnung (Lieferdatum = Versanddatum) folgt direkt danach.
func markShipped(ctx context.Context, db *sql.DB, number, tracking string, now time.Time) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var id int64
	err = tx.QueryRowContext(ctx, `SELECT o.id FROM shop_orders o WHERE o.number = ? AND o.status IN ('paid', 'processing')
		AND o.payment_status IN ('paid', 'partially_refunded')
		AND EXISTS (SELECT 1 FROM shop_order_items i WHERE i.order_id = o.id AND i.product_type = 'physical')`, number).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errNotShippable
	}
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE shop_orders SET status = 'shipped', shipped_at = ?, tracking_number = ?, updated_at = datetime('now')
		WHERE id = ?`, now.UTC().Format(historyLayout), nullIfEmpty(tracking), id); err != nil {
		return 0, err
	}
	ev := "Als versendet markiert"
	if tracking != "" {
		ev += ", Sendungsnummer " + tracking
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO shop_order_events (order_id, kind, data) VALUES (?, 'status_change', ?)`, id, ev); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

func (m *module) orderShipped(w http.ResponseWriter, r *http.Request) {
	tracking := cleanLine(r.PostFormValue("tracking"))
	if len([]rune(tracking)) > 100 {
		tracking = string([]rune(tracking)[:100])
	}
	m.orderAction(w, r, func(ctx context.Context, n string) error {
		now := time.Now()
		id, err := markShipped(ctx, m.d.DB, n, tracking, now)
		if err != nil {
			return err
		}
		if _, err := m.issueInvoice(ctx, id, now); err != nil && !errors.Is(err, errNoInvoice) {
			return err
		}
		return nil
	}, "versendet")
	m.kickMail(r)
}

// ---------- Belege ----------

func (m *module) orderInvoicePDF(w http.ResponseWriter, r *http.Request) {
	if m.d.DB == nil {
		http.Error(w, msgUnavailable, http.StatusServiceUnavailable)
		return
	}
	ctx := r.Context()
	id, _ := strconv.ParseInt(strings.TrimSuffix(r.PathValue("id"), ".pdf"), 10, 64)
	var number string
	err := m.d.DB.QueryRowContext(ctx, `SELECT o.number FROM shop_invoices v JOIN shop_orders o ON o.id = v.order_id WHERE v.id = ?`, id).Scan(&number)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && number != r.PathValue("number")) {
		http.NotFound(w, r)
		return
	}
	var b []byte
	var d invoiceDoc
	if err == nil {
		b, d, err = m.invoicePDFBytes(ctx, id)
	}
	if err != nil {
		slog.Error("shop: Beleg-PDF", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `inline; filename="`+d.title()+"-"+d.Number+`.pdf"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(b)
}

// ---------- Erstattungen ----------

func readRefund(r *http.Request) refundRequest {
	req := refundRequest{Items: map[int64]int64{}, Shipping: r.PostFormValue("shipping") == "1",
		Reason: cleanLine(r.PostFormValue("reason")), Mode: r.PostFormValue("mode")}
	if len([]rune(req.Reason)) > 200 {
		req.Reason = string([]rune(req.Reason)[:200])
	}
	_ = r.ParseForm()
	for k, vs := range r.PostForm {
		id, ok := strings.CutPrefix(k, "qty-")
		if !ok || len(vs) == 0 || strings.TrimSpace(vs[0]) == "" {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(vs[0]), 10, 64)
		iid, err2 := strconv.ParseInt(id, 10, 64)
		if err != nil || err2 != nil {
			req.Items[-1] = 1 // ungültig → „Unbekannte Position“
			continue
		}
		if n != 0 {
			req.Items[iid] = n
		}
	}
	return req
}

func (m *module) orderRefund(w http.ResponseWriter, r *http.Request) {
	all := r.PostFormValue("all") == "1"
	req := readRefund(r)
	m.orderAction(w, r, func(ctx context.Context, n string) error {
		var orderID int64
		if err := m.d.DB.QueryRowContext(ctx, `SELECT id FROM shop_orders WHERE number = ?`, n).Scan(&orderID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return errOrderState
			}
			return err
		}
		if all {
			var err error
			if req, err = m.refundAllRequest(ctx, orderID, req.Mode, req.Reason); err != nil {
				return err
			}
		}
		now := time.Now()
		id, err := m.prepareRefund(ctx, orderID, req, now)
		if err != nil {
			return err
		}
		return m.executeRefund(ctx, id, now)
	}, "erstattet")
	m.kickMail(r)
}

func (m *module) orderRefundRetry(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	m.orderAction(w, r, func(ctx context.Context, n string) error {
		var got int64
		err := m.d.DB.QueryRowContext(ctx, `SELECT r.id FROM shop_refunds r JOIN shop_orders o ON o.id = r.order_id
			WHERE r.id = ? AND o.number = ? AND r.status <> 'done'`, id, n).Scan(&got)
		if errors.Is(err, sql.ErrNoRows) {
			return errOrderState
		}
		if err != nil {
			return err
		}
		return m.executeRefund(ctx, id, time.Now())
	}, "erstattet")
	m.kickMail(r)
}

// refundTasks: Zahlung auf stornierte Bestellung, außerhalb erstattete
// Beträge, fehlgeschlagene Erstattungen.
func (m *module) refundTasks(ctx context.Context) ([]core.Task, error) {
	var out []core.Task
	q := func(query, single, many, text string) error {
		rows, err := m.d.DB.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		defer rows.Close()
		var nums []string
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				return err
			}
			nums = append(nums, n)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(nums) == 0 {
			return nil
		}
		link := pathOrders
		if len(nums) == 1 {
			link = pathOrders + "/" + url.PathEscape(nums[0])
		}
		title := single
		if len(nums) > 1 {
			title = many
		}
		out = append(out, core.Task{Title: title, Link: link, Text: text, Level: core.TaskWarn, Icon: "alert"})
		return nil
	}
	if err := q(`SELECT number FROM shop_orders WHERE status = 'cancelled' AND payment_status IN ('paid', 'partially_refunded') ORDER BY id LIMIT 20`,
		"Zahlung auf stornierte Bestellung", "Zahlungen auf stornierte Bestellungen",
		"Für eine stornierte Bestellung ist Geld eingegangen – in der Bestellung „Zahlung erstatten“ wählen."); err != nil {
		return nil, err
	}
	if err := q(`SELECT o.number FROM shop_orders o WHERE o.provider_refunded_cents > (SELECT COALESCE(SUM(r.amount_cents), 0)
		FROM shop_refunds r WHERE r.order_id = o.id AND r.status IN ('done', 'requested', 'failed')) ORDER BY o.id LIMIT 20`,
		"Erstattung erfassen", "Erstattungen erfassen",
		"Beim Zahlungsanbieter wurde mehr erstattet, als im Shop erfasst ist – Positionen in der Bestellung erfassen, damit Rechnungskorrektur und OSS stimmen."); err != nil {
		return nil, err
	}
	if err := q(`SELECT DISTINCT o.number FROM shop_refunds r JOIN shop_orders o ON o.id = r.order_id WHERE r.status = 'failed' ORDER BY o.id LIMIT 20`,
		"Erstattung fehlgeschlagen", "Erstattungen fehlgeschlagen",
		"Eine Erstattung konnte nicht ausgeführt werden – in der Bestellung „Erneut versuchen“ wählen."); err != nil {
		return nil, err
	}
	return out, nil
}
