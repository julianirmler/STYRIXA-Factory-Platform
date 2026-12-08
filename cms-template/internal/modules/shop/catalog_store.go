package shop

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

// catalogStore: Produkte, Varianten, Kategorien und Download-Dateien in SQLite
// (Session 5.2). Geld in Cent, nie float.
type catalogStore struct{ db *sql.DB }

var errNotFound = errors.New("shop: nicht gefunden")

// uniqueErr übersetzt UNIQUE-Verletzungen in Eingabefehler.
func uniqueErr(err error, column, msg string) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: "+column) {
		return inputError(msg)
	}
	return err
}

// ---------- Produkte ----------

// productRow ist eine Zeile der Produktliste.
type productRow struct {
	ID           int64
	Title, Slug  string
	Status, Type string
	Variants     int
	MinPrice     Cents
	HasPrice     bool
	Stock        int
	TrackStock   bool
	UpdatedAt    string
}

// listProducts liefert Produkte nach Status ("" = alle außer archiviert,
// „all“ = alle) und Suchtext (Name, SKU).
func (s catalogStore) listProducts(ctx context.Context, status, q string) ([]productRow, error) {
	where, args := []string{"1=1"}, []any{}
	switch status {
	case "":
		where = append(where, "p.status != 'archived'")
	case "all":
	default:
		where, args = append(where, "p.status = ?"), append(args, status)
	}
	if q != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(q) + "%"
		where = append(where, `(p.title LIKE ? ESCAPE '\' OR EXISTS (SELECT 1 FROM shop_variants v2 WHERE v2.product_id = p.id AND v2.sku LIKE ? ESCAPE '\'))`)
		args = append(args, like, like)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.title, p.slug, p.status, p.product_type,
		COUNT(v.id), MIN(v.price_cents), COALESCE(SUM(v.stock), 0), COALESCE(MAX(v.track_stock), 0), p.updated_at
		FROM shop_products p LEFT JOIN shop_variants v ON v.product_id = p.id
		WHERE `+strings.Join(where, " AND ")+`
		GROUP BY p.id ORDER BY p.updated_at DESC, p.id DESC LIMIT 500`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []productRow
	for rows.Next() {
		var r productRow
		var minPrice sql.NullInt64
		if err := rows.Scan(&r.ID, &r.Title, &r.Slug, &r.Status, &r.Type, &r.Variants, &minPrice, &r.Stock, &r.TrackStock, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.MinPrice, r.HasPrice = Cents(minPrice.Int64), minPrice.Valid
		out = append(out, r)
	}
	return out, rows.Err()
}

// statusCounts zählt Produkte je Status.
func (s catalogStore) statusCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT status, COUNT(*) FROM shop_products GROUP BY status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			return nil, err
		}
		out[st] = n
	}
	return out, rows.Err()
}

const productCols = `id, slug, title, summary, body, brand, status, tax_class, product_type, delivery_days,
	min_age, warranty_months, warranty_brand, warranty_model, freight, return_cost_cents, withdrawal_exclusion, updated_at, electronic, label_jpeg, label_src`

func (s catalogStore) product(ctx context.Context, id int64) (Product, error) {
	var p Product
	var rc sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT `+productCols+` FROM shop_products WHERE id = ?`, id).Scan(
		&p.ID, &p.Slug, &p.Title, &p.Summary, &p.Body, &p.Brand, &p.Status, &p.TaxClass, &p.Type, &p.DeliveryDay,
		&p.MinAge, &p.Warranty, &p.WarrantyBr, &p.WarrantyMod, &p.Freight, &rc, &p.Exclusion, &p.UpdatedAt, &p.Electronic, &p.LabelJPEG, &p.LabelSrc)
	if errors.Is(err, sql.ErrNoRows) {
		return p, errNotFound
	}
	if err != nil {
		return p, err
	}
	if rc.Valid {
		c := Cents(rc.Int64)
		p.ReturnCost = &c
	}
	if p.Categories, err = s.ids(ctx, `SELECT category_id FROM shop_product_categories WHERE product_id = ? ORDER BY category_id`, id); err != nil {
		return p, err
	}
	p.Media, err = s.ids(ctx, `SELECT media_id FROM shop_product_media WHERE product_id = ? ORDER BY position, media_id`, id)
	return p, err
}

func (s catalogStore) ids(ctx context.Context, query string, args ...any) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// freeSlug liefert base oder base-2, base-3 … – die erste freie Adresse.
func freeSlug(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, table, base string, self int64) (string, error) {
	for i := 1; i < 1000; i++ {
		slug := base
		if i > 1 {
			slug = base + "-" + strconv.Itoa(i)
		}
		if table == "shop_products" && reservedProductSlug(slug) { // eigene Routen unter /shop/
			continue
		}
		var n int
		if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE slug = ? AND id != ?`, slug, self).Scan(&n); err != nil {
			return "", err
		}
		if n == 0 {
			return slug, nil
		}
	}
	return "", badf("Keine freie Adresse gefunden – bitte eine eigene angeben.")
}

// createProduct legt ein Produkt als Entwurf an.
func (s catalogStore) createProduct(ctx context.Context, title, typ string) (int64, error) {
	p := Product{Title: title, Type: typ, Status: StatusDraft, TaxClass: "standard", DeliveryDay: 3}
	if err := p.validate(); err != nil {
		return 0, err
	}
	slug, err := freeSlug(ctx, s.db, "shop_products", slugify(p.Title), 0)
	if err != nil {
		return 0, err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO shop_products (slug, title, status, tax_class, product_type, delivery_days)
		VALUES (?, ?, 'draft', 'standard', ?, ?)`, slug, p.Title, p.Type, p.DeliveryDay)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// saveProduct speichert alle Felder, Kategorien und Bilder. Die Steuerklasse
// ändern nur Admins; sonst bleibt die gespeicherte.
func (s catalogStore) saveProduct(ctx context.Context, p Product, admin bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var oldTax string
	var oldElectronic bool
	if err := tx.QueryRowContext(ctx, `SELECT tax_class, electronic FROM shop_products WHERE id = ?`, p.ID).Scan(&oldTax, &oldElectronic); errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	} else if err != nil {
		return err
	}
	if !admin { // steuerlich relevant: nur Admins
		p.TaxClass, p.Electronic = oldTax, oldElectronic
	}
	if err := p.validate(); err != nil {
		return err
	}
	if p.Slug == "" {
		if p.Slug, err = freeSlug(ctx, tx, "shop_products", slugify(p.Title), p.ID); err != nil {
			return err
		}
	}
	if p.Status == StatusActive {
		if err := activeReady(ctx, tx, p); err != nil {
			return err
		}
	}
	var rc any
	if p.ReturnCost != nil {
		rc = int64(*p.ReturnCost)
	}
	_, err = tx.ExecContext(ctx, `UPDATE shop_products SET slug = ?, title = ?, summary = ?, body = ?, brand = ?, status = ?,
		tax_class = ?, product_type = ?, delivery_days = ?, min_age = ?, warranty_months = ?, warranty_brand = ?,
		warranty_model = ?, freight = ?, return_cost_cents = ?, withdrawal_exclusion = ?, electronic = ?, updated_at = datetime('now')
		WHERE id = ?`, p.Slug, p.Title, p.Summary, p.Body, p.Brand, p.Status, p.TaxClass, p.Type, p.DeliveryDay, p.MinAge,
		p.Warranty, p.WarrantyBr, p.WarrantyMod, p.Freight, rc, p.Exclusion, p.Electronic, p.ID)
	if err = uniqueErr(err, "shop_products.slug", "Diese Adresse hat schon ein anderes Produkt."); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM shop_product_categories WHERE product_id = ?`, p.ID); err != nil {
		return err
	}
	for _, c := range p.Categories {
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO shop_product_categories (product_id, category_id)
			SELECT ?, id FROM shop_categories WHERE id = ?`, p.ID, c)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return badf("Eine gewählte Kategorie gibt es nicht mehr – bitte die Seite neu laden.")
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM shop_product_media WHERE product_id = ?`, p.ID); err != nil {
		return err
	}
	for i, m := range p.Media {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO shop_product_media (product_id, media_id, position) VALUES (?, ?, ?)`, p.ID, m, i); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// activeReady: Ein aktives Produkt braucht eine Variante (Preis) und als
// Download mindestens eine Datei.
func activeReady(ctx context.Context, tx *sql.Tx, p Product) error {
	var variants, downloads int
	if err := tx.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM shop_variants WHERE product_id = ?),
		(SELECT COUNT(*) FROM shop_downloads WHERE product_id = ?)`, p.ID, p.ID).Scan(&variants, &downloads); err != nil {
		return err
	}
	if variants == 0 {
		return badf("Aktiv schalten geht erst mit mindestens einer Variante (Artikelnummer und Preis).")
	}
	if p.Type == TypeDigital && downloads == 0 {
		return badf("Ein Download-Produkt braucht vor dem Aktivieren mindestens eine Datei.")
	}
	return nil
}

// ordered meldet, ob eine Bestellung Varianten des Produkts (bzw. die
// Variante) enthält. Solche Produkte werden archiviert statt gelöscht –
// gekaufte Downloads müssen abrufbar bleiben (5.6).
func (s catalogStore) ordered(ctx context.Context, productID, variantID int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM shop_order_items i
		WHERE i.variant_id IN (SELECT id FROM shop_variants WHERE (? = 0 OR product_id = ?) AND (? = 0 OR id = ?))`,
		productID, productID, variantID, variantID).Scan(&n)
	return n > 0, err
}

// deleteProduct löscht ein nie bestelltes Produkt samt Varianten und liefert
// die Schlüssel seiner Download-Dateien (der Aufrufer löscht die Dateien).
func (s catalogStore) deleteProduct(ctx context.Context, id int64) ([]string, error) {
	if ord, err := s.ordered(ctx, id, 0); err != nil {
		return nil, err
	} else if ord {
		return nil, badf("Das Produkt wurde schon bestellt und kann nicht gelöscht werden – bitte stattdessen archivieren.")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT file_key FROM shop_downloads WHERE product_id = ?`, id)
	if err != nil {
		return nil, err
	}
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return nil, err
		}
		keys = append(keys, k)
	}
	rows.Close()
	res, err := tx.ExecContext(ctx, `DELETE FROM shop_products WHERE id = ?`, id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errNotFound
	}
	// Explizit, falls foreign_keys aus ist (CASCADE)
	for _, q := range []string{`DELETE FROM shop_downloads WHERE product_id = ?`, `DELETE FROM shop_variants WHERE product_id = ?`,
		`DELETE FROM shop_product_categories WHERE product_id = ?`, `DELETE FROM shop_product_media WHERE product_id = ?`} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return nil, err
		}
	}
	return keys, tx.Commit()
}

// ---------- Varianten ----------

const variantCols = `id, product_id, sku, gtin, name, price_cents, compare_at_cents, stock, track_stock, weight_g,
	content_amount, content_unit, position`

func scanVariant(sc interface{ Scan(...any) error }) (Variant, error) {
	var v Variant
	var cmp sql.NullInt64
	var amount sql.NullFloat64
	var unit sql.NullString
	err := sc.Scan(&v.ID, &v.ProductID, &v.SKU, &v.GTIN, &v.Name, &v.Price, &cmp, &v.Stock, &v.TrackStock, &v.WeightG,
		&amount, &unit, &v.Position)
	if cmp.Valid {
		c := Cents(cmp.Int64)
		v.CompareAt = &c
	}
	if amount.Valid {
		v.ContentAmount = strings.Replace(strconv.FormatFloat(amount.Float64, 'f', -1, 64), ".", ",", 1)
	}
	v.ContentUnit = unit.String
	return v, err
}

func (s catalogStore) variants(ctx context.Context, productID int64) ([]Variant, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+variantCols+` FROM shop_variants WHERE product_id = ? ORDER BY position, id`, productID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Variant
	for rows.Next() {
		v, err := scanVariant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s catalogStore) variant(ctx context.Context, id int64) (Variant, error) {
	v, err := scanVariant(s.db.QueryRowContext(ctx, `SELECT `+variantCols+` FROM shop_variants WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return v, errNotFound
	}
	return v, err
}

func variantArgs(v Variant) (cmp, amount, unit any) {
	if v.CompareAt != nil {
		cmp = int64(*v.CompareAt)
	}
	if v.ContentAmount != "" {
		f, _ := strconv.ParseFloat(strings.Replace(v.ContentAmount, ",", ".", 1), 64)
		amount, unit = f, v.ContentUnit
	}
	return
}

// addVariant legt eine Variante an und schreibt den ersten Preis in den
// Preisverlauf (Grundlage für den 30-Tage-Tiefstpreis, R-PRE-3).
func (s catalogStore) addVariant(ctx context.Context, v Variant) (int64, error) {
	if err := v.validate(); err != nil {
		return 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM shop_products WHERE id = ?`, v.ProductID).Scan(&exists); err != nil {
		return 0, err
	}
	if exists == 0 {
		return 0, errNotFound
	}
	cmp, amount, unit := variantArgs(v)
	res, err := tx.ExecContext(ctx, `INSERT INTO shop_variants (product_id, sku, gtin, name, price_cents, compare_at_cents,
		stock, track_stock, weight_g, content_amount, content_unit, position)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, (SELECT COALESCE(MAX(position), 0) + 1 FROM shop_variants WHERE product_id = ?))`,
		v.ProductID, v.SKU, v.GTIN, v.Name, int64(v.Price), cmp, v.Stock, v.TrackStock, v.WeightG, amount, unit, v.ProductID)
	if err = uniqueErr(err, "shop_variants.sku", "Diese Artikelnummer (SKU) gibt es schon."); err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO shop_price_history (variant_id, price_cents) VALUES (?, ?)`, id, int64(v.Price)); err != nil {
		return 0, err
	}
	if err := touch(ctx, tx, v.ProductID); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// saveVariant speichert eine Variante. Preis und Streichpreis ändern nur
// Admins; eine Preisänderung landet im Preisverlauf.
func (s catalogStore) saveVariant(ctx context.Context, v Variant, admin bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	old, err := scanVariant(tx.QueryRowContext(ctx, `SELECT `+variantCols+` FROM shop_variants WHERE id = ?`, v.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	v.ProductID, v.Position = old.ProductID, old.Position
	if !admin {
		v.Price, v.CompareAt = old.Price, old.CompareAt
	}
	if err := v.validate(); err != nil {
		return err
	}
	cmp, amount, unit := variantArgs(v)
	_, err = tx.ExecContext(ctx, `UPDATE shop_variants SET sku = ?, gtin = ?, name = ?, price_cents = ?, compare_at_cents = ?,
		stock = ?, track_stock = ?, weight_g = ?, content_amount = ?, content_unit = ? WHERE id = ?`,
		v.SKU, v.GTIN, v.Name, int64(v.Price), cmp, v.Stock, v.TrackStock, v.WeightG, amount, unit, v.ID)
	if err = uniqueErr(err, "shop_variants.sku", "Diese Artikelnummer (SKU) gibt es schon."); err != nil {
		return err
	}
	if v.Price != old.Price {
		if _, err := tx.ExecContext(ctx, `INSERT INTO shop_price_history (variant_id, price_cents) VALUES (?, ?)`, v.ID, int64(v.Price)); err != nil {
			return err
		}
	}
	if err := touch(ctx, tx, v.ProductID); err != nil {
		return err
	}
	return tx.Commit()
}

// deleteVariant löscht eine nie bestellte Variante; liefert Produkt-ID und die
// Schlüssel ihrer Download-Dateien.
func (s catalogStore) deleteVariant(ctx context.Context, id int64) (int64, []string, error) {
	v, err := s.variant(ctx, id)
	if err != nil {
		return 0, nil, err
	}
	if ord, err := s.ordered(ctx, 0, id); err != nil {
		return 0, nil, err
	} else if ord {
		return 0, nil, badf("Die Variante wurde schon bestellt und kann nicht gelöscht werden.")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback()
	var status string
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT p.status, (SELECT COUNT(*) FROM shop_variants WHERE product_id = p.id)
		FROM shop_products p WHERE p.id = ?`, v.ProductID).Scan(&status, &count); err != nil {
		return 0, nil, err
	}
	if status == StatusActive && count == 1 {
		return 0, nil, badf("Das ist die letzte Variante eines aktiven Produkts – bitte das Produkt zuerst auf Entwurf setzen.")
	}
	keys, err := scanKeys(ctx, tx, `SELECT file_key FROM shop_downloads WHERE variant_id = ?`, id)
	if err != nil {
		return 0, nil, err
	}
	for _, q := range []string{`DELETE FROM shop_downloads WHERE variant_id = ?`, `DELETE FROM shop_price_history WHERE variant_id = ?`,
		`DELETE FROM shop_variants WHERE id = ?`} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return 0, nil, err
		}
	}
	if err := touch(ctx, tx, v.ProductID); err != nil {
		return 0, nil, err
	}
	return v.ProductID, keys, tx.Commit()
}

func scanKeys(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func touch(ctx context.Context, tx *sql.Tx, productID int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE shop_products SET updated_at = datetime('now') WHERE id = ?`, productID)
	return err
}

// priceHistory: die letzten Preise einer Variante, neueste zuerst.
func (s catalogStore) priceHistory(ctx context.Context, variantID int64, limit int) ([]pricePoint, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT price_cents, changed_at FROM shop_price_history WHERE variant_id = ?
		ORDER BY changed_at DESC, rowid DESC LIMIT ?`, variantID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []pricePoint
	for rows.Next() {
		var p pricePoint
		if err := rows.Scan(&p.Price, &p.At); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ---------- Kategorien ----------

// categories liefert alle Kategorien als Baum in Anzeigereihenfolge (Depth gesetzt).
func (s catalogStore) categories(ctx context.Context) ([]Category, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, COALESCE(parent_id, 0), slug, title, position FROM shop_categories ORDER BY position, title, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []Category
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.ID, &c.ParentID, &c.Slug, &c.Title, &c.Position); err != nil {
			return nil, err
		}
		all = append(all, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return categoryTree(all), nil
}

// categoryTree ordnet Kategorien als Baum (Tiefensuche); verwaiste Einträge
// (Eltern fehlen) kommen auf die oberste Ebene.
func categoryTree(all []Category) []Category {
	ids := map[int64]bool{}
	for _, c := range all {
		ids[c.ID] = true
	}
	children := map[int64][]Category{}
	for _, c := range all {
		p := c.ParentID
		if !ids[p] {
			p = 0
		}
		children[p] = append(children[p], c)
	}
	var out []Category
	seen := map[int64]bool{}
	var walk func(parent int64, depth int)
	walk = func(parent int64, depth int) {
		for _, c := range children[parent] {
			if seen[c.ID] {
				continue
			}
			seen[c.ID] = true
			c.Depth = depth
			out = append(out, c)
			walk(c.ID, depth+1)
		}
	}
	walk(0, 0)
	for _, c := range all { // Zyklen (sollte es nicht geben): trotzdem anzeigen
		if !seen[c.ID] {
			c.ParentID = 0
			out = append(out, c)
		}
	}
	return out
}

func (s catalogStore) saveCategory(ctx context.Context, c Category) (int64, error) {
	if err := c.validate(); err != nil {
		return 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if c.ParentID != 0 {
		// Elternteil muss existieren und darf nicht unter c liegen (Zyklus).
		for p := c.ParentID; p != 0; {
			if p == c.ID {
				return 0, badf("Eine Kategorie kann nicht unter ihrer eigenen Unterkategorie liegen.")
			}
			var next sql.NullInt64
			err := tx.QueryRowContext(ctx, `SELECT parent_id FROM shop_categories WHERE id = ?`, p).Scan(&next)
			if errors.Is(err, sql.ErrNoRows) {
				return 0, badf("Die übergeordnete Kategorie gibt es nicht mehr.")
			}
			if err != nil {
				return 0, err
			}
			p = next.Int64
		}
	}
	if c.Slug == "" {
		if c.Slug, err = freeSlug(ctx, tx, "shop_categories", slugify(c.Title), c.ID); err != nil {
			return 0, err
		}
	}
	var parent any
	if c.ParentID != 0 {
		parent = c.ParentID
	}
	if c.ID == 0 {
		res, err := tx.ExecContext(ctx, `INSERT INTO shop_categories (parent_id, slug, title, position) VALUES (?, ?, ?, ?)`,
			parent, c.Slug, c.Title, c.Position)
		if err = uniqueErr(err, "shop_categories.slug", "Diese Adresse hat schon eine andere Kategorie."); err != nil {
			return 0, err
		}
		if c.ID, err = res.LastInsertId(); err != nil {
			return 0, err
		}
	} else {
		res, err := tx.ExecContext(ctx, `UPDATE shop_categories SET parent_id = ?, slug = ?, title = ?, position = ? WHERE id = ?`,
			parent, c.Slug, c.Title, c.Position, c.ID)
		if err = uniqueErr(err, "shop_categories.slug", "Diese Adresse hat schon eine andere Kategorie."); err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return 0, errNotFound
		}
	}
	return c.ID, tx.Commit()
}

// deleteCategory löscht eine Kategorie; Unterkategorien rücken eine Ebene
// hinauf, Produkte bleiben (nur die Zuordnung fällt weg).
func (s catalogStore) deleteCategory(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var parent sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT parent_id FROM shop_categories WHERE id = ?`, id).Scan(&parent); errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	} else if err != nil {
		return err
	}
	var p any
	if parent.Valid {
		p = parent.Int64
	}
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`UPDATE shop_categories SET parent_id = ? WHERE parent_id = ?`, []any{p, id}},
		{`DELETE FROM shop_product_categories WHERE category_id = ?`, []any{id}},
		{`DELETE FROM shop_categories WHERE id = ?`, []any{id}},
	} {
		if _, err := tx.ExecContext(ctx, q.sql, q.args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ---------- Download-Dateien ----------

// download ist eine private Datei eines Download-Produkts.
type download struct {
	ID        int64
	ProductID int64
	VariantID int64 // 0 = alle Varianten
	Key       string
	Name      string
	Size      int64
	SHA256    string
	CreatedAt string
}

func (s catalogStore) downloads(ctx context.Context, productID int64) ([]download, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, product_id, COALESCE(variant_id, 0), file_key, name, size_bytes, sha256, created_at
		FROM shop_downloads WHERE product_id = ? ORDER BY id`, productID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []download
	for rows.Next() {
		var d download
		if err := rows.Scan(&d.ID, &d.ProductID, &d.VariantID, &d.Key, &d.Name, &d.Size, &d.SHA256, &d.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s catalogStore) addDownload(ctx context.Context, d download) (int64, error) {
	var variant any
	if d.VariantID != 0 {
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM shop_variants WHERE id = ? AND product_id = ?`, d.VariantID, d.ProductID).Scan(&n); err != nil {
			return 0, err
		}
		if n == 0 {
			return 0, badf("Die gewählte Variante gehört nicht zu diesem Produkt.")
		}
		variant = d.VariantID
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO shop_downloads (product_id, variant_id, file_key, name, size_bytes, sha256)
		SELECT id, ?, ?, ?, ?, ? FROM shop_products WHERE id = ?`, variant, d.Key, d.Name, d.Size, d.SHA256, d.ProductID)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, errNotFound
	}
	return res.LastInsertId()
}

// deleteDownload löscht den Eintrag und liefert ihn (der Aufrufer löscht die Datei).
func (s catalogStore) deleteDownload(ctx context.Context, id int64) (download, error) {
	var d download
	err := s.db.QueryRowContext(ctx, `SELECT id, product_id, file_key FROM shop_downloads WHERE id = ?`, id).Scan(&d.ID, &d.ProductID, &d.Key)
	if errors.Is(err, sql.ErrNoRows) {
		return d, errNotFound
	}
	if err != nil {
		return d, err
	}
	if ord, err := s.ordered(ctx, d.ProductID, 0); err != nil {
		return d, err
	} else if ord {
		return d, badf("Das Produkt wurde schon bestellt – Dateien bleiben für die Käufer erhalten. Neue Dateien können ergänzt werden.")
	}
	var status string
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT p.status, (SELECT COUNT(*) FROM shop_downloads WHERE product_id = p.id)
		FROM shop_products p WHERE p.id = ?`, d.ProductID).Scan(&status, &count); err != nil {
		return d, err
	}
	if status == StatusActive && count == 1 {
		return d, badf("Das ist die letzte Datei eines aktiven Download-Produkts – bitte zuerst eine neue hochladen oder das Produkt auf Entwurf setzen.")
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM shop_downloads WHERE id = ?`, id)
	return d, err
}

// ---------- Öffentlicher Katalog (Session 5.3) ----------

func scanProduct(sc interface{ Scan(...any) error }) (Product, error) {
	var p Product
	var rc sql.NullInt64
	err := sc.Scan(&p.ID, &p.Slug, &p.Title, &p.Summary, &p.Body, &p.Brand, &p.Status, &p.TaxClass, &p.Type, &p.DeliveryDay,
		&p.MinAge, &p.Warranty, &p.WarrantyBr, &p.WarrantyMod, &p.Freight, &rc, &p.Exclusion, &p.UpdatedAt, &p.Electronic, &p.LabelJPEG, &p.LabelSrc)
	if rc.Valid {
		c := Cents(rc.Int64)
		p.ReturnCost = &c
	}
	return p, err
}

// activeProducts liefert eine Seite aktiver Produkte (mit mindestens einer
// Variante), optional nur aus den Kategorien cats, nach Titel sortiert.
func (s catalogStore) activeProducts(ctx context.Context, cats []int64, limit, offset int) ([]Product, int, error) {
	where, args := `status = 'active' AND EXISTS (SELECT 1 FROM shop_variants v WHERE v.product_id = shop_products.id)`, []any{}
	if len(cats) > 0 {
		where += ` AND id IN (SELECT product_id FROM shop_product_categories WHERE category_id IN (?` + strings.Repeat(",?", len(cats)-1) + `))`
		for _, c := range cats {
			args = append(args, c)
		}
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM shop_products WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+productCols+` FROM shop_products WHERE `+where+
		` ORDER BY title COLLATE NOCASE, id LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Product
	for rows.Next() {
		p, err := scanProduct(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	for i := range out { // nur das erste Bild für die Liste
		if out[i].Media, err = s.ids(ctx, `SELECT media_id FROM shop_product_media WHERE product_id = ? ORDER BY position, media_id LIMIT 1`, out[i].ID); err != nil {
			return nil, 0, err
		}
	}
	return out, total, nil
}

// activeProduct liefert ein aktives Produkt mit Variante nach Adresse.
func (s catalogStore) activeProduct(ctx context.Context, slug string) (Product, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM shop_products WHERE slug = ? AND status = 'active'
		AND EXISTS (SELECT 1 FROM shop_variants v WHERE v.product_id = shop_products.id)`, slug).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Product{}, errNotFound
	}
	if err != nil {
		return Product{}, err
	}
	return s.product(ctx, id)
}

// priceWindow liefert die Preise einer Variante seit since und den letzten
// davor (er galt zu Beginn des Zeitraums) – für lowest30.
func (s catalogStore) priceWindow(ctx context.Context, variantID int64, since time.Time) ([]pricePoint, error) {
	from := since.UTC().Format(historyLayout)
	rows, err := s.db.QueryContext(ctx, `SELECT price_cents, changed_at, rowid FROM shop_price_history WHERE variant_id = ? AND changed_at >= ?
		UNION ALL SELECT * FROM (SELECT price_cents, changed_at, rowid FROM shop_price_history WHERE variant_id = ? AND changed_at < ?
		ORDER BY changed_at DESC, rowid DESC LIMIT 1)`, variantID, from, variantID, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []pricePoint
	for rows.Next() {
		var p pricePoint
		if err := rows.Scan(&p.Price, &p.At, &p.seq); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
