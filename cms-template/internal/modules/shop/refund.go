package shop

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Erstattungen (Session 5.8, R-WID-7): je Position (Menge) und Versand,
// kein freier Betrag. Ablauf ohne Doppel-Erstattung:
//
//  1. prepareRefund: Datensatz „requested“ mit Positionen und Steuertöpfen.
//  2. executeRefund: Stripe-Erstattung mit Idempotenzschlüssel refund-<Nr>-<id>
//     (ein erneuter Versuch erstattet nie doppelt) – oder nur erfassen
//     (Vorkasse, außerhalb des Shops erstattet).
//  3. finishRefund: „done“, Zahlungs-/Bestellstatus, Widerruf, Korrektur bzw.
//     Erstattungsmail – in einer Transaktion.

const (
	refundStripe = "stripe" // über die Stripe-API erstatten
	refundRecord = "record" // bereits erstattet (Überweisung, Stripe-Dashboard) – nur erfassen
)

// refundRequest ist die Eingabe des Formulars.
type refundRequest struct {
	Items    map[int64]int64 // order_item_id → Menge
	Shipping bool
	Reason   string
	Mode     string
}

var (
	errRefundNothing = inputError("Bitte mindestens eine Position oder den Versand zur Erstattung auswählen.")
	errRefundBusy    = inputError("Eine Erstattung dieser Bestellung ist noch nicht abgeschlossen – bitte zuerst „Erneut versuchen“.")
	errRefundState   = inputError("Diese Bestellung kann nicht erstattet werden (nicht bezahlt oder bereits vollständig erstattet).")
)

// prepareRefund prüft die Eingabe und legt die Erstattung als „requested“ an.
func (m *module) prepareRefund(ctx context.Context, orderID int64, req refundRequest, now time.Time) (int64, error) {
	o, err := m.loadOrderDoc(ctx, orderID)
	if err != nil {
		return 0, err
	}
	tx, err := m.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var pay string
	var provRefunded int64
	if err := tx.QueryRowContext(ctx, `SELECT payment_status, provider_refunded_cents FROM shop_orders WHERE id = ?`, orderID).
		Scan(&pay, &provRefunded); err != nil {
		return 0, err
	}
	// Laut Anbieter vollständig erstattet (Stripe-Dashboard): nur noch erfassen.
	external := pay == PayRefunded && req.Mode == refundRecord
	if pay != PayPaid && pay != PayPartiallyRefunded && !external {
		return 0, errRefundState
	}
	var busy int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM shop_refunds WHERE order_id = ? AND status IN ('requested', 'failed')`, orderID).Scan(&busy); err != nil {
		return 0, err
	}
	if busy > 0 {
		return 0, errRefundBusy
	}
	done, err := loadRefunded(ctx, tx, orderID, true)
	if err != nil {
		return 0, err
	}

	// Positionen
	type part struct {
		item docItem
		qty  int64
	}
	var parts []part
	gross := map[TaxKey]Cents{}
	goods := map[TaxKey]Cents{}
	var goodsTotal, amount Cents
	keyOf := map[int64]TaxKey{}
	krows, err := tx.QueryContext(ctx, `SELECT id, supply_country, tax_country, tax_rate_bp FROM shop_order_items WHERE order_id = ?`, orderID)
	if err != nil {
		return 0, err
	}
	for krows.Next() {
		var id int64
		var k TaxKey
		if err := krows.Scan(&id, &k.Supply, &k.Country, &k.RateBP); err != nil {
			krows.Close()
			return 0, err
		}
		keyOf[id] = k
	}
	krows.Close()
	if err := krows.Err(); err != nil {
		return 0, err
	}
	for _, it := range o.Items {
		k := keyOf[it.ID]
		if it.Type == TypePhysical {
			goods[k] += it.Line
			goodsTotal += it.Line
		}
		q := req.Items[it.ID]
		if q == 0 {
			continue
		}
		if q < 0 || q > it.Qty-done.qty[it.ID] {
			return 0, inputError(fmt.Sprintf("„%s“: höchstens %d Stück erstattbar.", it.Name(), it.Qty-done.qty[it.ID]))
		}
		parts = append(parts, part{it, q})
		g := it.Unit * Cents(q)
		gross[k] += g
		amount += g
	}
	for id := range req.Items {
		if _, ok := keyOf[id]; !ok {
			return 0, inputError("Unbekannte Position.")
		}
	}
	var ship Cents
	if req.Shipping {
		if o.ShippingCost <= 0 || done.shipping > 0 {
			return 0, inputError("Der Versand ist bereits erstattet oder war kostenlos.")
		}
		ship = o.ShippingCost
		for k, v := range distribute(ship, goods, goodsTotal) {
			gross[k] += v
		}
		amount += ship
	}
	if amount <= 0 {
		return 0, errRefundNothing
	}
	if amount > o.Total-done.amount {
		return 0, inputError("Der Betrag übersteigt den noch nicht erstatteten Rest.")
	}
	if external && amount > Cents(provRefunded)-done.amount {
		return 0, inputError("Es kann höchstens erfasst werden, was laut Zahlungsanbieter erstattet wurde.")
	}
	mode := req.Mode
	if o.Provider != "stripe" {
		mode = refundRecord
	}
	if mode != refundStripe && mode != refundRecord {
		return 0, inputError("Bitte die Art der Erstattung wählen.")
	}

	res, err := tx.ExecContext(ctx, `INSERT INTO shop_refunds (order_id, mode, amount_cents, shipping_cents, reason, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`, orderID, mode, amount, ship, req.Reason, now.UTC().Format(historyLayout))
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	for _, p := range parts {
		g := p.item.Unit * Cents(p.qty)
		if _, err := tx.ExecContext(ctx, `INSERT INTO shop_refund_items (refund_id, order_item_id, qty, gross_cents, tax_cents) VALUES (?, ?, ?, ?, ?)`,
			id, p.item.ID, p.qty, g, TaxFromGross(g, p.item.RateBP)); err != nil {
			return 0, err
		}
	}
	// Steuertöpfe: Ist ein Topf danach vollständig erstattet, ist die Steuer
	// genau der Rest – so bleibt nach Vollerstattung kein Rundungscent übrig.
	orderPots := map[TaxKey]docTax{}
	for _, t := range o.Taxes {
		orderPots[TaxKey{Supply: t.Supply, Country: t.Country, RateBP: t.RateBP}] = t
	}
	for _, k := range sortedKeys(gross) {
		g := gross[k]
		tax := TaxFromGross(g, k.RateBP)
		if op, ok := orderPots[k]; ok && done.taxes[k].Gross+g == op.Gross {
			tax = op.Tax - done.taxes[k].Tax
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO shop_refund_taxes (refund_id, supply_country, tax_country, rate_bp, gross_cents, tax_cents)
			VALUES (?, ?, ?, ?, ?, ?)`, id, k.Supply, k.Country, k.RateBP, g, tax); err != nil {
			return 0, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO shop_order_events (order_id, kind, data) VALUES (?, 'refund', ?)`,
		orderID, fmt.Sprintf("Erstattung #%d angelegt (%s)", id, m.moneyPlain(amount))); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

func (m *module) moneyPlain(c Cents) string {
	e, err := m.env(context.Background())
	if err != nil {
		return fmt.Sprintf("%d Cent", c)
	}
	return e.money(c)
}

// executeRefund führt eine angelegte Erstattung aus (auch „Erneut versuchen“).
func (m *module) executeRefund(ctx context.Context, refundID int64, now time.Time) error {
	var orderID int64
	var status, mode, number, intent string
	var amount int64
	err := m.d.DB.QueryRowContext(ctx, `SELECT r.order_id, r.status, r.mode, r.amount_cents, o.number, COALESCE(o.payment_intent, '')
		FROM shop_refunds r JOIN shop_orders o ON o.id = r.order_id WHERE r.id = ?`, refundID).
		Scan(&orderID, &status, &mode, &amount, &number, &intent)
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	if status == "done" {
		return nil
	}
	ref := ""
	if mode == refundStripe {
		ref, err = m.stripeRefund(ctx, number, intent, Cents(amount), refundID)
		if err != nil {
			// Keine Details nach außen, aber für den Admin speichern (ohne Adressen).
			msg := truncate(scrubAddresses(err.Error()), 300)
			slog.Warn("shop: Erstattung fehlgeschlagen", "order", number, "refund", refundID, "err", msg)
			if _, uerr := m.d.DB.ExecContext(ctx, `UPDATE shop_refunds SET status = 'failed', error = ? WHERE id = ?`, msg, refundID); uerr != nil {
				return uerr
			}
			_, _ = m.d.DB.ExecContext(ctx, `INSERT INTO shop_order_events (order_id, kind, data) VALUES (?, 'refund', ?)`,
				orderID, fmt.Sprintf("Erstattung #%d fehlgeschlagen: %s", refundID, msg))
			return inputError("Die Erstattung bei Stripe ist fehlgeschlagen: " + msg + " – bitte später „Erneut versuchen“.")
		}
	}
	return m.finishRefund(ctx, refundID, ref, now)
}

func (m *module) stripeRefund(ctx context.Context, number, intent string, amount Cents, refundID int64) (string, error) {
	if intent == "" {
		return "", errors.New("keine Stripe-Zahlungsreferenz (PaymentIntent) zur Bestellung gespeichert")
	}
	p, ok := m.provider(ctx, "stripe")
	st, isStripe := p.(*Stripe)
	if !ok || !isStripe {
		return "", errors.New("Stripe ist nicht eingerichtet")
	}
	return st.Refund(ctx, number, intent, amount, int(refundID))
}

// finishRefund schließt eine Erstattung ab.
func (m *module) finishRefund(ctx context.Context, refundID int64, providerRef string, now time.Time) error {
	var orderID int64
	if err := m.d.DB.QueryRowContext(ctx, `SELECT order_id FROM shop_refunds WHERE id = ?`, refundID).Scan(&orderID); err != nil {
		return err
	}
	o, err := m.loadOrderDoc(ctx, orderID)
	if err != nil {
		return err
	}
	s, err := m.seller(ctx)
	if err != nil {
		return err
	}
	tx, err := m.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE shop_refunds SET status = 'done', provider_ref = ?, error = '', done_at = ?
		WHERE id = ? AND status IN ('requested', 'failed')`, providerRef, now.UTC().Format(historyLayout), refundID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil // bereits abgeschlossen
	}
	var refunded int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount_cents), 0) FROM shop_refunds WHERE order_id = ? AND status = 'done'`, orderID).Scan(&refunded); err != nil {
		return err
	}
	full := Cents(refunded) >= o.Total
	if full {
		_, err = tx.ExecContext(ctx, `UPDATE shop_orders SET payment_status = ?, status = 'refunded', updated_at = datetime('now') WHERE id = ?`, PayRefunded, orderID)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE shop_orders SET payment_status = ?, updated_at = datetime('now') WHERE id = ?`, PayPartiallyRefunded, orderID)
	}
	if err != nil {
		return err
	}
	var amount int64
	if err := tx.QueryRowContext(ctx, `SELECT amount_cents FROM shop_refunds WHERE id = ?`, refundID).Scan(&amount); err != nil {
		return err
	}
	ev := fmt.Sprintf("Erstattung #%d abgeschlossen: %s", refundID, s.money(Cents(amount)))
	if providerRef != "" {
		ev += " (" + providerRef + ")"
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO shop_order_events (order_id, kind, data) VALUES (?, 'refund', ?)`, orderID, ev); err != nil {
		return err
	}
	if full {
		// Offene Widerrufe dieser Bestellung sind damit erledigt (R-WID-7).
		rows, err := tx.QueryContext(ctx, `SELECT id FROM shop_withdrawals WHERE order_id = ? AND status IN ('received', 'checked', 'goods_received')`, orderID)
		if err != nil {
			return err
		}
		var ws []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ws = append(ws, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, w := range ws {
			if _, err := tx.ExecContext(ctx, `UPDATE shop_withdrawals SET status = 'refunded', updated_at = datetime('now') WHERE id = ?`, w); err != nil {
				return err
			}
			if err := addWithdrawalEvent(ctx, tx, w, "Status: erstattet – Bestellung vollständig erstattet"); err != nil {
				return err
			}
		}
	}
	cn, err := issueCreditNote(ctx, tx, o, s, refundID, now)
	if err != nil {
		return err
	}
	if cn > 0 {
		err = enqueueDocMail(ctx, tx, orderID, cn, refundID, mailCreditNote, now)
	} else {
		err = enqueueDocMail(ctx, tx, orderID, 0, refundID, mailRefund, now)
	}
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if cn > 0 {
		m.archivePDF(ctx, cn)
	}
	return nil
}

func (s sellerEnv) money(c Cents) string { return invoiceDoc{Region: s.region}.money(c) }

// refundView ist eine Erstattung im Bestelldetail.
type refundView struct {
	ID                           int64
	Amount, Status, StatusKey    string
	Mode, Reason, Error, At, Ref string
	CanRetry                     bool
}

var refundStatusLabels = map[string]string{"requested": "läuft", "done": "erstattet", "failed": "fehlgeschlagen"}

func (m *module) loadRefunds(ctx context.Context, e reqEnv, orderID int64) ([]refundView, error) {
	rows, err := m.d.DB.QueryContext(ctx, `SELECT id, amount_cents, status, mode, reason, error, COALESCE(done_at, created_at), provider_ref
		FROM shop_refunds WHERE order_id = ? ORDER BY id`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []refundView
	for rows.Next() {
		var v refundView
		var amount int64
		if err := rows.Scan(&v.ID, &amount, &v.StatusKey, &v.Mode, &v.Reason, &v.Error, &v.At, &v.Ref); err != nil {
			return nil, err
		}
		v.Amount, v.Status, v.At = e.money(Cents(amount)), refundStatusLabels[v.StatusKey], adminTime(v.At)
		v.CanRetry = v.StatusKey != "done"
		if v.Mode == refundRecord {
			v.Mode = "erfasst"
		} else {
			v.Mode = "über Stripe"
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// refundAllRequest: alles, was noch nicht erstattet ist (Storno nach Zahlung).
func (m *module) refundAllRequest(ctx context.Context, orderID int64, mode, reason string) (refundRequest, error) {
	o, err := m.loadOrderDoc(ctx, orderID)
	if err != nil {
		return refundRequest{}, err
	}
	done, err := loadRefunded(ctx, m.d.DB, orderID, true)
	if err != nil {
		return refundRequest{}, err
	}
	req := refundRequest{Items: map[int64]int64{}, Mode: mode, Reason: reason}
	for _, it := range o.Items {
		if q := it.Qty - done.qty[it.ID]; q > 0 {
			req.Items[it.ID] = q
		}
	}
	req.Shipping = o.ShippingCost > 0 && done.shipping == 0
	return req, nil
}

// ---------- Mails zu Belegen ----------

const (
	mailInvoice    = "invoice"
	mailCreditNote = "credit_note"
	mailRefund     = "refund" // Erstattung ohne Rechnung (z. B. Widerruf vor Versand)

	mailSubjectInvoice = "Ihre Rechnung zur Bestellung "
	mailSubjectCredit  = "Erstattung zur Bestellung "
)

func enqueueDocMail(ctx context.Context, tx *sql.Tx, orderID, invoiceID, refundID int64, kind string, now time.Time) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO shop_mail_outbox (order_id, invoice_id, refund_id, kind, next_at) VALUES (?, ?, ?, ?, ?)`,
		orderID, nullID(invoiceID), nullID(refundID), kind, now.UTC().Format(historyLayout))
	return err
}

// docMail baut Rechnungs-, Korrektur- und Erstattungsmails.
func (m *module) docMail(ctx context.Context, orderID, invoiceID, refundID int64, kind string) (msg core.Message, ref string, err error) {
	o, err := m.loadOrderDoc(ctx, orderID)
	if err != nil {
		return msg, "", err
	}
	me, err := m.mailEnv(ctx)
	if err != nil {
		return msg, o.Number, err
	}
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	w("Guten Tag %s,\n\n", o.Billing.Name)
	switch kind {
	case mailInvoice:
		pdfBytes, d, err := m.invoicePDFBytes(ctx, invoiceID)
		if err != nil {
			return msg, o.Number, err
		}
		_, shipped, tracking, err := orderDates(ctx, m.d.DB, orderID)
		if err != nil {
			return msg, o.Number, err
		}
		lead := "im Anhang"
		if !shipped.IsZero() {
			w("Ihre Bestellung %s wurde am %s versendet.", o.Number, localDate(shipped))
			if tracking != "" {
				w(" Sendungsnummer: %s.", tracking)
			}
			w("\n\n")
			lead = "Im Anhang"
		}
		w("%s finden Sie die Rechnung %s zu Ihrer Bestellung %s über %s.\n\n", lead, d.Number, o.Number, me.money(d.Total))
		msg = core.Message{To: o.Email, Subject: mailSubjectInvoice + o.Number, Attachments: []core.Attachment{pdfAttachment("Rechnung-"+d.Number+".pdf", pdfBytes)}}
	case mailCreditNote, mailRefund:
		var amount int64
		if err := m.d.DB.QueryRowContext(ctx, `SELECT amount_cents FROM shop_refunds WHERE id = ? AND order_id = ?`, refundID, orderID).Scan(&amount); err != nil {
			return msg, o.Number, err
		}
		w("wir haben Ihnen zur Bestellung %s einen Betrag von %s erstattet – %s.\n\n", o.Number, me.money(Cents(amount)), refundWay(o.Provider))
		items, err := m.refundItemsText(ctx, refundID, o)
		if err != nil {
			return msg, o.Number, err
		}
		w("%s\n", items)
		msg = core.Message{To: o.Email, Subject: mailSubjectCredit + o.Number}
		if kind == mailCreditNote {
			pdfBytes, d, err := m.invoicePDFBytes(ctx, invoiceID)
			if err != nil {
				return msg, o.Number, err
			}
			w("Im Anhang finden Sie die Rechnungskorrektur %s zur Rechnung %s.\n\n", d.Number, d.RefNumber)
			msg.Attachments = []core.Attachment{pdfAttachment("Rechnungskorrektur-"+d.Number+".pdf", pdfBytes)}
		}
	default:
		return msg, o.Number, errors.New("shop: unbekannte Mail-Art " + kind)
	}
	w("Mit freundlichen Grüßen\n%s\n\n%s", me.op.Name, core.OperatorFooter(me.op, me.gisa))
	msg.Text = b.String()
	return msg, o.Number, nil
}

func (m *module) refundItemsText(ctx context.Context, refundID int64, o orderDoc) (string, error) {
	names := map[int64]string{}
	for _, it := range o.Items {
		names[it.ID] = it.Name()
	}
	rows, err := m.d.DB.QueryContext(ctx, `SELECT order_item_id, qty FROM shop_refund_items WHERE refund_id = ? ORDER BY order_item_id`, refundID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var b strings.Builder
	b.WriteString("ERSTATTET\n")
	for rows.Next() {
		var id, qty int64
		if err := rows.Scan(&id, &qty); err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "%d × %s\n", qty, names[id])
	}
	var ship int64
	if err := m.d.DB.QueryRowContext(ctx, `SELECT shipping_cents FROM shop_refunds WHERE id = ?`, refundID).Scan(&ship); err != nil {
		return "", err
	}
	if ship > 0 {
		b.WriteString("Versandkosten\n")
	}
	return b.String(), rows.Err()
}

func pdfAttachment(name string, b []byte) core.Attachment {
	return core.Attachment{Name: name, ContentType: "application/pdf", Data: b}
}
