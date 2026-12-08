package shop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// orderDoc ist der Snapshot einer Bestellung für Bestätigung und PDF
// (Session 5.6): nur gespeicherte Werte, nichts aus dem aktuellen Katalog –
// spätere Änderungen ändern alte Unterlagen nie (R-SYS-2).
type orderDoc struct {
	ID                        int64
	Number, Email, Token      string
	Created                   time.Time
	PaidAt                    string
	Status, PayStatus         string
	Provider, ShipMethod      string
	Billing, Shipping         address // Ländercodes
	HasShipping               bool
	Subtotal, Discount        Cents
	ShippingCost, Tax, Total  Cents
	ServiceEarly              bool
	MinAge                    int
	Items                     []docItem
	Taxes                     []docTax
	Consents                  []docConsent
	Legal                     map[string]int64 // Art → Revisions-ID
	HasPhysical, HasDigital   bool
	HasService, HasGuaranteed bool
}

type docItem struct {
	ID                     int64
	Title, Variant, SKU    string
	Type                   string
	Qty                    int64
	Unit, Line             Cents
	RateBP                 int64
	DeliveryDays           int
	Warranty               int
	Brand, Model, LabelJPG string
}

// Name ist Titel und Merkmal der Position.
func (i docItem) Name() string {
	if i.Variant != "" {
		return i.Title + " – " + i.Variant
	}
	return i.Title
}

// HasLabel: Herstellergarantie > 2 Jahre → Garantielabel (R-LBL-2/3).
func (i docItem) HasLabel() bool {
	_, ok := labelYears(i.Warranty)
	return ok && i.Type == TypePhysical
}

type docTax struct {
	Supply, Country string
	RateBP          int64
	Gross, Tax      Cents
}

type docConsent struct{ Kind, Text, At string }

// paid: Zahlung eingegangen und nicht storniert/erstattet.
func (o orderDoc) paid() bool {
	return o.PayStatus == PayPaid && o.Status != "cancelled" && o.Status != "refunded"
}

func (m *module) loadOrderDoc(ctx context.Context, id int64) (orderDoc, error) {
	var o orderDoc
	db := m.d.DB
	var created string
	var paid, ship sql.NullString
	var billing, shipping string
	var sub, disc, shipC, tax, total int64
	err := db.QueryRowContext(ctx, `SELECT id, number, customer_email, COALESCE(public_token, ''), created_at, paid_at, status,
		payment_status, payment_provider, shipping_method, billing_json, shipping_json, subtotal_cents, discount_cents,
		shipping_cents, tax_cents, total_cents, service_early, min_age FROM shop_orders WHERE id = ?`, id).
		Scan(&o.ID, &o.Number, &o.Email, &o.Token, &created, &paid, &o.Status, &o.PayStatus, &o.Provider, &ship,
			&billing, &shipping, &sub, &disc, &shipC, &tax, &total, &o.ServiceEarly, &o.MinAge)
	if errors.Is(err, sql.ErrNoRows) {
		return o, errNotFound
	}
	if err != nil {
		return o, err
	}
	o.Created, _ = time.ParseInLocation(historyLayout, created, time.UTC)
	o.PaidAt, o.ShipMethod = paid.String, ship.String
	o.Subtotal, o.Discount, o.ShippingCost, o.Tax, o.Total = Cents(sub), Cents(disc), Cents(shipC), Cents(tax), Cents(total)
	if err := json.Unmarshal([]byte(billing), &o.Billing); err != nil {
		return o, err
	}
	if json.Unmarshal([]byte(shipping), &o.Shipping) == nil && o.Shipping.Name != "" {
		o.HasShipping = true
	}

	rows, err := db.QueryContext(ctx, `SELECT id, title, variant_name, sku, product_type, qty, unit_price_cents, line_total_cents,
		tax_rate_bp, delivery_days, warranty_months, warranty_brand, warranty_model, label_jpeg
		FROM shop_order_items WHERE order_id = ? ORDER BY id`, id)
	if err != nil {
		return o, err
	}
	for rows.Next() {
		var it docItem
		var unit, line int64
		if err := rows.Scan(&it.ID, &it.Title, &it.Variant, &it.SKU, &it.Type, &it.Qty, &unit, &line, &it.RateBP,
			&it.DeliveryDays, &it.Warranty, &it.Brand, &it.Model, &it.LabelJPG); err != nil {
			rows.Close()
			return o, err
		}
		it.Unit, it.Line = Cents(unit), Cents(line)
		switch it.Type {
		case TypePhysical:
			o.HasPhysical = true
		case TypeDigital:
			o.HasDigital = true
		case TypeService:
			o.HasService = true
		}
		o.HasGuaranteed = o.HasGuaranteed || it.HasLabel()
		o.Items = append(o.Items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return o, err
	}

	trows, err := db.QueryContext(ctx, `SELECT supply_country, tax_country, rate_bp, gross_cents, tax_cents FROM shop_order_taxes
		WHERE order_id = ? ORDER BY tax_country, rate_bp DESC`, id)
	if err != nil {
		return o, err
	}
	for trows.Next() {
		var t docTax
		var g, tx int64
		if err := trows.Scan(&t.Supply, &t.Country, &t.RateBP, &g, &tx); err != nil {
			trows.Close()
			return o, err
		}
		t.Gross, t.Tax = Cents(g), Cents(tx)
		o.Taxes = append(o.Taxes, t)
	}
	trows.Close()
	if err := trows.Err(); err != nil {
		return o, err
	}

	crows, err := db.QueryContext(ctx, `SELECT kind, text, given_at FROM shop_order_consents WHERE order_id = ? ORDER BY rowid`, id)
	if err != nil {
		return o, err
	}
	for crows.Next() {
		var c docConsent
		if err := crows.Scan(&c.Kind, &c.Text, &c.At); err != nil {
			crows.Close()
			return o, err
		}
		o.Consents = append(o.Consents, c)
	}
	crows.Close()
	if err := crows.Err(); err != nil {
		return o, err
	}

	o.Legal = map[string]int64{}
	lrows, err := db.QueryContext(ctx, `SELECT kind, revision_id FROM shop_order_legal WHERE order_id = ?`, id)
	if err != nil {
		return o, err
	}
	defer lrows.Close()
	for lrows.Next() {
		var k string
		var rev int64
		if err := lrows.Scan(&k, &rev); err != nil {
			return o, err
		}
		o.Legal[k] = rev
	}
	return o, lrows.Err()
}

// consentTime formatiert einen Zeitstempel (RFC 3339, UTC) für Kunden:
// „08.12.2026, 10:15:03 Uhr (UTC)“.
func consentTime(s string) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return s
	}
	return t.UTC().Format("02.01.2006, 15:04:05") + " Uhr (UTC)"
}
