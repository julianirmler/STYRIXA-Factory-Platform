package shop

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Rechnungen und Rechnungskorrekturen (Session 5.8, R-RE-1/2).
//
// Eine Bestellung bekommt genau eine Rechnung, sobald geliefert ist: Waren mit
// „Als versendet markieren“, reine Download-/Dienstleistungsbestellungen bei
// Zahlung (Entscheidung 09.12.2026). Die Rechnung enthält nur, was geliefert
// wird – vorher erstattete Positionen fehlen. Erstattungen nach der Rechnung
// erzeugen eine Rechnungskorrektur mit Verweis auf die Rechnung.
//
// Belege sind unveränderlich: data_json hält den vollständigen Snapshot, das
// PDF liegt unter <data>/shop-invoices/<Nummer>.pdf und lässt sich daraus
// identisch neu erzeugen. Es gibt keinen Lösch-Pfad (R-RE-2).

const (
	kindInvoice    = "invoice"
	kindCreditNote = "credit_note"

	invoiceDir = "shop-invoices"

	textInvoiceTitle = "Rechnung"
	textCreditTitle  = "Rechnungskorrektur"
)

// invoiceDoc ist der Snapshot eines Belegs (data_json).
type invoiceDoc struct {
	Kind          string        `json:"kind"`
	Number        string        `json:"number"`
	Issued        time.Time     `json:"issued"`
	OrderNumber   string        `json:"order_number"`
	OrderDate     time.Time     `json:"order_date"`
	RefNumber     string        `json:"ref_number,omitempty"` // Korrektur: Rechnung
	RefDate       time.Time     `json:"ref_date,omitzero"`
	Seller        string        `json:"seller"` // Betreiberblock (Name, Anschrift, UID …)
	SellerName    string        `json:"seller_name"`
	ShopCountry   string        `json:"shop_country"`
	SmallBusiness bool          `json:"small_business"`
	Customer      address       `json:"customer"`
	Email         string        `json:"email"`
	Lines         []invoiceLine `json:"lines"`
	ShipMethod    string        `json:"ship_method,omitempty"`
	Shipping      Cents         `json:"shipping"`
	Discount      Cents         `json:"discount"`
	Taxes         []invoiceTax  `json:"taxes"`
	Total         Cents         `json:"total"`
	Tax           Cents         `json:"tax"`
	Payment       string        `json:"payment"`
	Reason        string        `json:"reason,omitempty"`
	Region        string        `json:"region"`
}

type invoiceLine struct {
	Qty    int64  `json:"qty"`
	Name   string `json:"name"`
	SKU    string `json:"sku,omitempty"`
	Date   string `json:"date"` // „Lieferung am 09.12.2026“
	Unit   Cents  `json:"unit"`
	Gross  Cents  `json:"gross"`
	RateBP int64  `json:"rate_bp"`
}

type invoiceTax struct {
	Supply  string `json:"supply"`
	Country string `json:"country"`
	RateBP  int64  `json:"rate_bp"`
	Gross   Cents  `json:"gross"`
	Tax     Cents  `json:"tax"`
}

func (t invoiceTax) Net() Cents { return t.Gross - t.Tax }

func (d invoiceDoc) money(c Cents) string { return core.FormatMoney(d.Region, int64(c)) }

func (d invoiceDoc) title() string {
	if d.Kind == kindCreditNote {
		return textCreditTitle
	}
	return textInvoiceTitle
}

// ---------- Nummern ----------

// nextNumber vergibt die nächste Nummer der Reihe in der laufenden
// Transaktion – lückenlos, weil ein Rollback auch den Zähler zurücknimmt.
// Rechnung „2026-000001“, Korrektur „RK-2026-000001“; Jahr nach Wiener Zeit.
func nextNumber(ctx context.Context, tx *sql.Tx, kind string, now time.Time) (string, error) {
	local, _ := viennaTime(now)
	year := local.Year()
	var n int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO shop_invoice_counter (kind, year, last) VALUES (?, ?, 1)
		ON CONFLICT (kind, year) DO UPDATE SET last = last + 1 RETURNING last`, kind, year).Scan(&n); err != nil {
		return "", err
	}
	if kind == kindCreditNote {
		return fmt.Sprintf("RK-%d-%06d", year, n), nil
	}
	return fmt.Sprintf("%d-%06d", year, n), nil
}

// ---------- Snapshot ----------

// sellerEnv sind die Angaben des Ausstellers zum Zeitpunkt des Belegs.
type sellerEnv struct {
	text, name, shopCountry string
	smallBusiness           bool
	region                  string
}

func (m *module) seller(ctx context.Context) (sellerEnv, error) {
	me, err := m.mailEnv(ctx)
	if err != nil {
		return sellerEnv{}, err
	}
	rule, err := m.taxRule(ctx)
	if err != nil {
		return sellerEnv{}, err
	}
	return sellerEnv{text: strings.TrimPrefix(core.OperatorFooter(me.op, me.gisa), "-- \n"), name: me.op.Name,
		shopCountry: rule.ShopCountry, smallBusiness: me.smallBusiness, region: me.region}, nil
}

func (s sellerEnv) apply(d *invoiceDoc) {
	d.Seller, d.SellerName, d.ShopCountry, d.SmallBusiness, d.Region = s.text, s.name, s.shopCountry, s.smallBusiness, s.region
}

// refundedState: was zu einer Bestellung schon erstattet ist (Status done;
// withRequested = auch laufende und fehlgeschlagene, die erneut versucht werden).
type refundedState struct {
	qty      map[int64]int64 // order_item_id → Menge
	shipping Cents
	taxes    map[TaxKey]invoiceTax
	amount   Cents
}

func loadRefunded(ctx context.Context, q dbQuery, orderID int64, withRequested bool) (refundedState, error) {
	st := refundedState{qty: map[int64]int64{}, taxes: map[TaxKey]invoiceTax{}}
	cond := `r.status = 'done'`
	if withRequested {
		cond = `r.status IN ('done', 'requested', 'failed')`
	}
	rows, err := q.QueryContext(ctx, `SELECT i.order_item_id, SUM(i.qty) FROM shop_refund_items i JOIN shop_refunds r ON r.id = i.refund_id
		WHERE r.order_id = ? AND `+cond+` GROUP BY i.order_item_id`, orderID)
	if err != nil {
		return st, err
	}
	for rows.Next() {
		var id, n int64
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return st, err
		}
		st.qty[id] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return st, err
	}
	var ship, amount int64
	if err := q.QueryRowContext(ctx, `SELECT COALESCE(SUM(r.shipping_cents), 0), COALESCE(SUM(r.amount_cents), 0) FROM shop_refunds r
		WHERE r.order_id = ? AND `+cond, orderID).Scan(&ship, &amount); err != nil {
		return st, err
	}
	st.shipping, st.amount = Cents(ship), Cents(amount)
	trows, err := q.QueryContext(ctx, `SELECT t.supply_country, t.tax_country, t.rate_bp, SUM(t.gross_cents), SUM(t.tax_cents)
		FROM shop_refund_taxes t JOIN shop_refunds r ON r.id = t.refund_id WHERE r.order_id = ? AND `+cond+`
		GROUP BY t.supply_country, t.tax_country, t.rate_bp`, orderID)
	if err != nil {
		return st, err
	}
	defer trows.Close()
	for trows.Next() {
		var t invoiceTax
		if err := trows.Scan(&t.Supply, &t.Country, &t.RateBP, &t.Gross, &t.Tax); err != nil {
			return st, err
		}
		st.taxes[TaxKey{Supply: t.Supply, Country: t.Country, RateBP: t.RateBP}] = t
	}
	return st, trows.Err()
}

type dbQuery interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// orderDates: Zahlung und Versand einer Bestellung (UTC).
func orderDates(ctx context.Context, q dbQuery, orderID int64) (paid, shipped time.Time, tracking string, err error) {
	var p, s, tr sql.NullString
	if err = q.QueryRowContext(ctx, `SELECT paid_at, shipped_at, tracking_number FROM shop_orders WHERE id = ?`, orderID).Scan(&p, &s, &tr); err != nil {
		return
	}
	if p.Valid {
		paid, _ = time.ParseInLocation(historyLayout, p.String, time.UTC)
	}
	if s.Valid {
		shipped, _ = time.ParseInLocation(historyLayout, s.String, time.UTC)
	}
	return paid, shipped, tr.String, nil
}

func localDate(t time.Time) string {
	l, _ := viennaTime(t)
	return l.Format("02.01.2006")
}

// lineDate: Leistungsdatum je Position (§ 11 Abs. 1 Z 4 UStG).
func lineDate(typ string, paid, shipped time.Time) string {
	switch typ {
	case TypePhysical:
		return "Lieferung am " + localDate(shipped)
	case TypeDigital:
		return "Bereitstellung am " + localDate(paid)
	default:
		return "Leistungsbeginn am " + localDate(paid)
	}
}

func paymentText(o orderDoc, paid time.Time) string {
	if paid.IsZero() {
		return providerLabels[o.Provider]
	}
	return "Bezahlt am " + localDate(paid) + " (" + providerLabels[o.Provider] + ")"
}

func baseDoc(o orderDoc, s sellerEnv) invoiceDoc {
	d := invoiceDoc{OrderNumber: o.Number, OrderDate: o.Created, Customer: o.Billing, Email: o.Email, ShipMethod: o.ShipMethod}
	s.apply(&d)
	return d
}

// ---------- Rechnung ----------

var errNoInvoice = errors.New("shop: keine Rechnung fällig")

// invoiceDue: Bestellungen, deren Rechnung fällig ist – bezahlt, nicht
// storniert, noch ohne Rechnung, und entweder ohne Waren oder versendet.
const invoiceDue = `SELECT o.id FROM shop_orders o
	WHERE o.payment_status IN ('paid', 'partially_refunded') AND o.status NOT IN ('cancelled', 'refunded') AND o.invoice_skip = 0
	AND NOT EXISTS (SELECT 1 FROM shop_invoices v WHERE v.order_id = o.id AND v.kind = 'invoice')
	AND (o.shipped_at IS NOT NULL OR NOT EXISTS (SELECT 1 FROM shop_order_items i WHERE i.order_id = o.id AND i.product_type = 'physical'))`

// issueDue stellt alle fälligen Rechnungen aus (nach Zahlung, Versand und im
// Job shop.mail – CGI-tauglich ohne Hintergrundprozess).
func (m *module) issueDue(ctx context.Context, now time.Time) (int, error) {
	if m.d.DB == nil {
		return 0, nil
	}
	rows, err := m.d.DB.QueryContext(ctx, invoiceDue+` ORDER BY o.id LIMIT 50`)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		_, err := m.issueInvoice(ctx, id, now)
		switch {
		case errors.Is(err, errNoInvoice):
		case err != nil:
			return n, err
		default:
			n++
		}
	}
	return n, nil
}

// issueInvoice stellt die Rechnung einer Bestellung aus und reiht die Mail ein.
func (m *module) issueInvoice(ctx context.Context, orderID int64, now time.Time) (int64, error) {
	o, err := m.loadOrderDoc(ctx, orderID)
	if err != nil {
		return 0, err
	}
	s, err := m.seller(ctx)
	if err != nil {
		return 0, err
	}
	tx, err := m.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var due int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM (`+invoiceDue+`) WHERE id = ?`, orderID).Scan(&due); err != nil {
		return 0, err
	}
	if due == 0 {
		return 0, errNoInvoice
	}
	paid, shipped, _, err := orderDates(ctx, tx, orderID)
	if err != nil {
		return 0, err
	}
	ref, err := loadRefunded(ctx, tx, orderID, false)
	if err != nil {
		return 0, err
	}
	d := baseDoc(o, s)
	d.Kind, d.Issued, d.Payment = kindInvoice, now.UTC().Truncate(time.Second), paymentText(o, paid)
	var lines Cents
	for _, it := range o.Items {
		qty := it.Qty - ref.qty[it.ID]
		if qty <= 0 {
			continue
		}
		gross := it.Unit * Cents(qty)
		lines += gross
		d.Lines = append(d.Lines, invoiceLine{Qty: qty, Name: it.Name(), SKU: it.SKU, Date: lineDate(it.Type, paid, shipped),
			Unit: it.Unit, Gross: gross, RateBP: it.RateBP})
	}
	d.Shipping = o.ShippingCost - ref.shipping
	for _, t := range o.Taxes {
		k := TaxKey{Supply: t.Supply, Country: t.Country, RateBP: t.RateBP}
		r := ref.taxes[k]
		it := invoiceTax{Supply: t.Supply, Country: t.Country, RateBP: t.RateBP, Gross: t.Gross - r.Gross, Tax: t.Tax - r.Tax}
		if it.Gross == 0 {
			continue
		}
		d.Taxes = append(d.Taxes, it)
		d.Total += it.Gross
		d.Tax += it.Tax
	}
	if d.Total <= 0 || len(d.Lines) == 0 {
		return 0, errNoInvoice // alles erstattet – keine Lieferung, keine Rechnung
	}
	d.Discount = lines + d.Shipping - d.Total
	if d.Number, err = nextNumber(ctx, tx, kindInvoice, now); err != nil {
		return 0, err
	}
	id, err := insertInvoice(ctx, tx, orderID, d, 0, 0)
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO shop_order_events (order_id, kind, data) VALUES (?, 'invoice', ?)`,
		orderID, "Rechnung "+d.Number+" ausgestellt"); err != nil {
		return 0, err
	}
	if err := enqueueDocMail(ctx, tx, orderID, id, 0, mailInvoice, now); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	m.archivePDF(ctx, id)
	return id, nil
}

func insertInvoice(ctx context.Context, tx *sql.Tx, orderID int64, d invoiceDoc, refInvoice, refundID int64) (int64, error) {
	data, err := json.Marshal(d)
	if err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO shop_invoices (order_id, kind, number, issued_at, ref_invoice_id, refund_id, total_cents, tax_cents, data_json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, orderID, d.Kind, d.Number, d.Issued.Format(historyLayout),
		nullID(refInvoice), nullID(refundID), d.Total, d.Tax, string(data))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func nullID(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}

// ---------- Korrektur ----------

// issueCreditNote stellt in der laufenden Transaktion die Rechnungskorrektur
// zu einer abgeschlossenen Erstattung aus – nur wenn es eine Rechnung gibt.
// Liefert 0, wenn keine Rechnung vorliegt.
func issueCreditNote(ctx context.Context, tx *sql.Tx, o orderDoc, s sellerEnv, refundID int64, now time.Time) (int64, error) {
	var invID int64
	var invNumber, invIssued string
	err := tx.QueryRowContext(ctx, `SELECT id, number, issued_at FROM shop_invoices WHERE order_id = ? AND kind = 'invoice'`, o.ID).
		Scan(&invID, &invNumber, &invIssued)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	d := baseDoc(o, s)
	d.Kind, d.Issued, d.RefNumber = kindCreditNote, now.UTC().Truncate(time.Second), invNumber
	d.RefDate, _ = time.ParseInLocation(historyLayout, invIssued, time.UTC)
	var ship, amount int64
	var mode, reason string
	if err := tx.QueryRowContext(ctx, `SELECT shipping_cents, amount_cents, mode, reason FROM shop_refunds WHERE id = ?`, refundID).
		Scan(&ship, &amount, &mode, &reason); err != nil {
		return 0, err
	}
	d.Shipping, d.Reason = Cents(ship), reason
	d.Payment = "Erstattung " + refundWay(o.Provider)
	items := map[int64]docItem{}
	for _, it := range o.Items {
		items[it.ID] = it
	}
	rows, err := tx.QueryContext(ctx, `SELECT order_item_id, qty, gross_cents FROM shop_refund_items WHERE refund_id = ? ORDER BY order_item_id`, refundID)
	if err != nil {
		return 0, err
	}
	var lines Cents
	for rows.Next() {
		var id, qty, gross int64
		if err := rows.Scan(&id, &qty, &gross); err != nil {
			rows.Close()
			return 0, err
		}
		it := items[id]
		lines += Cents(gross)
		d.Lines = append(d.Lines, invoiceLine{Qty: qty, Name: it.Name(), SKU: it.SKU, Unit: it.Unit, Gross: Cents(gross), RateBP: it.RateBP,
			Date: "Rücknahme zu Rechnung " + invNumber})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	trows, err := tx.QueryContext(ctx, `SELECT supply_country, tax_country, rate_bp, gross_cents, tax_cents FROM shop_refund_taxes
		WHERE refund_id = ? ORDER BY tax_country, rate_bp DESC`, refundID)
	if err != nil {
		return 0, err
	}
	for trows.Next() {
		var t invoiceTax
		if err := trows.Scan(&t.Supply, &t.Country, &t.RateBP, &t.Gross, &t.Tax); err != nil {
			trows.Close()
			return 0, err
		}
		d.Taxes = append(d.Taxes, t)
		d.Total += t.Gross
		d.Tax += t.Tax
	}
	trows.Close()
	if err := trows.Err(); err != nil {
		return 0, err
	}
	d.Discount = lines + d.Shipping - d.Total
	if d.Number, err = nextNumber(ctx, tx, kindCreditNote, now); err != nil {
		return 0, err
	}
	id, err := insertInvoice(ctx, tx, o.ID, d, invID, refundID)
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO shop_order_events (order_id, kind, data) VALUES (?, 'invoice', ?)`,
		o.ID, "Rechnungskorrektur "+d.Number+" zu Rechnung "+invNumber+" ausgestellt")
	return id, err
}

func refundWay(provider string) string {
	if provider == "prepayment" {
		return "per Überweisung"
	}
	return "auf das ursprüngliche Zahlungsmittel (" + providerLabels[provider] + ")"
}

// ---------- Ablage ----------

func (m *module) invoicesDir() string { return filepath.Join(m.d.DataDir, invoiceDir) }

// loadInvoice liest den Snapshot eines Belegs.
func (m *module) loadInvoice(ctx context.Context, id int64) (invoiceDoc, int64, string, error) {
	var d invoiceDoc
	var data, sum string
	var orderID int64
	err := m.d.DB.QueryRowContext(ctx, `SELECT order_id, data_json, pdf_sha256 FROM shop_invoices WHERE id = ?`, id).Scan(&orderID, &data, &sum)
	if errors.Is(err, sql.ErrNoRows) {
		return d, 0, "", errNotFound
	}
	if err != nil {
		return d, 0, "", err
	}
	return d, orderID, sum, json.Unmarshal([]byte(data), &d)
}

// invoicePDFBytes liefert das abgelegte PDF eines Belegs. Fehlt die Datei,
// wird sie aus dem Snapshot neu erzeugt und abgelegt; beim ersten Mal wird
// die Prüfsumme gespeichert.
func (m *module) invoicePDFBytes(ctx context.Context, id int64) ([]byte, invoiceDoc, error) {
	d, _, sum, err := m.loadInvoice(ctx, id)
	if err != nil {
		return nil, d, err
	}
	path := filepath.Join(m.invoicesDir(), d.Number+".pdf")
	if m.d.DataDir != "" {
		if b, err := os.ReadFile(path); err == nil {
			got := sha256.Sum256(b)
			if sum == "" || hex.EncodeToString(got[:]) == sum {
				return b, d, nil
			}
			slog.Error("shop: Beleg-PDF weicht von der Prüfsumme ab – wird aus dem Snapshot neu erzeugt", "number", d.Number)
		}
	}
	b, err := invoicePDF(d)
	if err != nil {
		return nil, d, err
	}
	got := sha256.Sum256(b)
	hexSum := hex.EncodeToString(got[:])
	if sum != "" && sum != hexSum {
		slog.Warn("shop: Beleg-PDF neu erzeugt, Darstellung weicht von der Erstfassung ab", "number", d.Number)
	}
	if m.d.DataDir != "" {
		if err := os.MkdirAll(m.invoicesDir(), 0o700); err != nil {
			return nil, d, err
		}
		if err := writeFileAtomic(path, b); err != nil {
			return nil, d, err
		}
	}
	if sum == "" {
		if _, err := m.d.DB.ExecContext(ctx, `UPDATE shop_invoices SET pdf_sha256 = ? WHERE id = ? AND pdf_sha256 = ''`, hexSum, id); err != nil {
			return nil, d, err
		}
	}
	return b, d, nil
}

// archivePDF legt das PDF direkt nach dem Ausstellen ab (Fehler nur ins Log –
// die Datei entsteht spätestens beim ersten Abruf).
func (m *module) archivePDF(ctx context.Context, id int64) {
	if _, _, err := m.invoicePDFBytes(ctx, id); err != nil {
		slog.Error("shop: Beleg-PDF ablegen", "id", id, "err", err)
	}
}

func writeFileAtomic(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}
