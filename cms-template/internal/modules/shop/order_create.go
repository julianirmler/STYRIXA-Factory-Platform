package shop

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Bestellung anlegen und Lager bei Zahlung (Session 5.5).

// legalSnapshotKinds sind die Rechtstexte, deren Fassung jede Bestellung
// festhält (R-SYS-2).
var legalSnapshotKinds = []core.LegalKind{core.LegalTerms, core.LegalWithdrawal, core.LegalWithdrawalForm, core.LegalPrivacy}

// createdOrder ist das Ergebnis von createOrder.
type createdOrder struct {
	ID     int64
	Number string
	Token  string // Zugang zur Danke-Seite
}

func newToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// createOrder speichert die Bestellung in einer Transaktion: Positionen als
// Snapshot, Steuertöpfe (shop_order_taxes), Zustimmungen mit Zeitstempel und
// die Fassungen der Rechtstexte. Lager und Zahlung ändern sich hier nicht.
func (m *module) createOrder(ctx context.Context, q quote, given []consent, serviceEarly bool, now time.Time) (createdOrder, error) {
	var out createdOrder
	legal := map[core.LegalKind]int64{}
	if lp := core.FindLegalPages(m.d.Modules); lp != nil {
		for _, k := range legalSnapshotKinds {
			t, ok, err := lp.Current(ctx, k)
			if err != nil {
				return out, err
			}
			if ok && t.RevisionID != 0 {
				legal[k] = t.RevisionID
			}
		}
	}
	billing, err := json.Marshal(q.Input.Billing)
	if err != nil {
		return out, err
	}
	ship := q.Input.DeliveryAddress()
	shipCountry := ""
	shipping := []byte("{}")
	shipName := ""
	if q.HasPhysical {
		shipCountry = ship.Country
		if shipping, err = json.Marshal(ship); err != nil {
			return out, err
		}
		shipName = q.Ship.Name
		if q.Ship.Carrier != "" {
			shipName += " (" + q.Ship.Carrier + ")"
		}
	}
	main := q.Input.Billing.Country
	if q.HasPhysical {
		main = shipCountry
	}
	out.Token = newToken()

	tx, err := m.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	t := q.Totals
	res, err := tx.ExecContext(ctx, `INSERT INTO shop_orders (number, status, customer_email, billing_json, shipping_json,
		tax_country, currency, subtotal_cents, discount_cents, shipping_cents, tax_cents, total_cents, shipping_method,
		payment_provider, payment_status, public_token, min_age, billing_country, ship_country, service_early, created_at, updated_at)
		VALUES (?, 'pending', ?, ?, ?, ?, 'EUR', ?, ?, ?, ?, ?, ?, ?, 'open', ?, ?, ?, ?, ?, ?, ?)`,
		"NEU-"+out.Token, q.Input.Email, string(billing), string(shipping), q.Rule.TaxCountry(main),
		int64(t.Subtotal), int64(t.Discount), int64(t.Shipping), int64(t.Tax), int64(t.Total), nullIfEmpty(shipName),
		q.Payment.ID, out.Token, q.MinAge, q.Input.Billing.Country, shipCountry, serviceEarly,
		now.UTC().Format(historyLayout), now.UTC().Format(historyLayout))
	if err != nil {
		return out, err
	}
	if out.ID, err = res.LastInsertId(); err != nil {
		return out, err
	}
	out.Number = fmt.Sprintf("STX-%d-%06d", now.UTC().Year(), out.ID)
	if _, err = tx.ExecContext(ctx, `UPDATE shop_orders SET number = ? WHERE id = ?`, out.Number, out.ID); err != nil {
		return out, err
	}
	for _, l := range q.Lines {
		_, err = tx.ExecContext(ctx, `INSERT INTO shop_order_items (order_id, variant_id, sku, title, qty, unit_price_cents,
			tax_rate_bp, line_total_cents, line_tax_cents, product_id, product_type, variant_name, delivery_days,
			supply_country, tax_country, track_stock, warranty_months, warranty_brand, warranty_model, label_jpeg)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			out.ID, l.Variant.ID, l.Variant.SKU, l.Product.Title, l.Qty, int64(l.Variant.Price), l.Key.RateBP,
			int64(l.LineTotal), int64(TaxFromGross(l.LineTotal, l.Key.RateBP)), l.Product.ID, l.Product.Type, l.Variant.Name,
			deliveryDays(l.Product), l.Key.Supply, l.Key.Country, l.Product.Type == TypePhysical && l.Variant.TrackStock,
			l.Product.Warranty, l.Product.WarrantyBr, l.Product.WarrantyMod, l.Product.labelImage())
		if err != nil {
			return out, err
		}
	}
	for _, r := range t.Rates {
		if _, err = tx.ExecContext(ctx, `INSERT INTO shop_order_taxes (order_id, supply_country, tax_country, rate_bp, gross_cents, tax_cents)
			VALUES (?, ?, ?, ?, ?, ?)`, out.ID, r.Supply, r.Country, r.RateBP, int64(r.Gross), int64(r.Tax)); err != nil {
			return out, err
		}
	}
	at := now.UTC().Format(time.RFC3339)
	for _, c := range given {
		if _, err = tx.ExecContext(ctx, `INSERT INTO shop_order_consents (order_id, kind, text, given_at) VALUES (?, ?, ?, ?)`,
			out.ID, c.Kind, c.Text(), at); err != nil {
			return out, err
		}
	}
	for k, rev := range legal {
		if _, err = tx.ExecContext(ctx, `INSERT INTO shop_order_legal (order_id, kind, revision_id) VALUES (?, ?, ?)`,
			out.ID, string(k), rev); err != nil {
			return out, err
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO shop_order_events (order_id, kind, data) VALUES (?, 'created', ?)`,
		out.ID, "Bestellung über die Kasse ("+q.Payment.Label+")"); err != nil {
		return out, err
	}
	// Vorkasse: Bestätigung sofort; Stripe erst mit der Zahlung (Entscheidung 08.12.2026).
	if q.Payment.ID == "prepayment" {
		if err = enqueueMail(ctx, tx, out.ID, mailConfirmation, now); err != nil {
			return out, err
		}
	}
	return out, tx.Commit()
}

func deliveryDays(p Product) int {
	if p.Type == TypePhysical {
		return p.DeliveryDay
	}
	return 0
}

// applyStock reduziert den Bestand einer gerade bezahlten Bestellung (R-BST:
// Lager bei Zahlung, nicht beim Bestellen). Reicht der Bestand nicht, wird die
// Bestellung als Überverkauf markiert; der Bestand sinkt höchstens auf 0.
func applyStock(ctx context.Context, tx *sql.Tx, orderID int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT i.variant_id, i.qty, i.sku, COALESCE(v.stock, 0), v.id IS NOT NULL
		FROM shop_order_items i LEFT JOIN shop_variants v ON v.id = i.variant_id
		WHERE i.order_id = ? AND i.track_stock = 1`, orderID)
	if err != nil {
		return err
	}
	type item struct {
		id, qty, stock int64
		sku            string
		exists         bool
	}
	var items []item
	for rows.Next() {
		var it item
		var id sql.NullInt64
		if err := rows.Scan(&id, &it.qty, &it.sku, &it.stock, &it.exists); err != nil {
			rows.Close()
			return err
		}
		it.id = id.Int64
		items = append(items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var short []string
	for _, it := range items {
		if !it.exists {
			continue // Variante inzwischen gelöscht
		}
		if it.stock < it.qty {
			short = append(short, fmt.Sprintf("%s (bestellt %d, Bestand %d)", it.sku, it.qty, it.stock))
		}
		if _, err := tx.ExecContext(ctx, `UPDATE shop_variants SET stock = MAX(stock - ?, 0) WHERE id = ?`, it.qty, it.id); err != nil {
			return err
		}
	}
	if len(short) == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE shop_orders SET oversold = 1 WHERE id = ?`, orderID); err != nil {
		return err
	}
	note := "Überverkauf: "
	for i, s := range short {
		if i > 0 {
			note += ", "
		}
		note += s
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO shop_order_events (order_id, kind, data) VALUES (?, 'stock', ?)`, orderID, note)
	return err
}

// Download-Freigaben: 30 Tage, 10 Abrufe (Entscheidung 08.12.2026).
const (
	grantValidity = 30 * 24 * time.Hour
	grantMaxUses  = 10
)

// onPaid läuft in der Transaktion des Wechsels pending → paid (genau einmal):
// Lager, Download-Freigaben und Mail. Stripe: jetzt erst die Bestätigung (mit
// Links); Vorkasse: Bestätigung kam schon beim Bestellen, jetzt nur die Links.
func onPaid(ctx context.Context, tx *sql.Tx, orderID int64, provider string, now time.Time) error {
	if err := applyStock(ctx, tx, orderID); err != nil {
		return err
	}
	n, err := createGrants(ctx, tx, orderID, now)
	if err != nil {
		return err
	}
	switch {
	case provider != "prepayment":
		return enqueueMail(ctx, tx, orderID, mailConfirmation, now)
	case n > 0:
		return enqueueMail(ctx, tx, orderID, mailDownloads, now)
	}
	return nil
}

// createGrants legt je Download-Position und passender Datei eine Freigabe an
// (vorhandene bleiben unverändert) und liefert die Anzahl neuer Freigaben.
func createGrants(ctx context.Context, tx *sql.Tx, orderID int64, now time.Time) (int64, error) {
	res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO shop_download_grants (order_id, order_item_id, download_id, expires_at, max_uses)
		SELECT i.order_id, i.id, d.id, ?, ? FROM shop_order_items i
		JOIN shop_downloads d ON d.product_id = i.product_id AND (d.variant_id IS NULL OR d.variant_id = i.variant_id)
		WHERE i.order_id = ? AND i.product_type = ?`, now.Add(grantValidity).Unix(), grantMaxUses, orderID, TypeDigital)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
