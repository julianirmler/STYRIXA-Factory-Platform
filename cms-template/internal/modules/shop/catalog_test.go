package shop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// ---------- Prüfung der Eingaben (tabellengetrieben) ----------

func validProduct() Product {
	return Product{Title: "Grüner Veltliner", Type: TypePhysical, Status: StatusDraft, TaxClass: "standard", DeliveryDay: 3}
}

func TestProductValidate(t *testing.T) {
	cost := Cents(8900)
	tests := []struct {
		name string
		edit func(*Product)
		want string // Teil der Meldung, "" = gültig
	}{
		{"gültig", func(*Product) {}, ""},
		{"ohne Namen", func(p *Product) { p.Title = "  " }, "Produktnamen"},
		{"unbekannter Typ", func(p *Product) { p.Type = "abo" }, "Produkttyp"},
		{"unbekannte Steuerklasse", func(p *Product) { p.TaxClass = "luxus" }, "Steuerklasse"},
		{"Adresse ungültig", func(p *Product) { p.Slug = "Grüner Wein" }, "Adresse"},
		// R-LIE-1: Lieferzeit 1–30 Tage (§ 7a KSchG)
		{"R-LIE-1 Lieferzeit 0", func(p *Product) { p.DeliveryDay = 0 }, "§ 7a KSchG"},
		{"R-LIE-1 Lieferzeit 31", func(p *Product) { p.DeliveryDay = 31 }, "§ 7a KSchG"},
		{"R-LIE-1 Lieferzeit 30", func(p *Product) { p.DeliveryDay = 30 }, ""},
		{"Lieferzeit bei Download egal", func(p *Product) { p.Type, p.DeliveryDay = TypeDigital, 0 }, ""},
		// Altersgrenze 0/16/18
		{"Alter 18", func(p *Product) { p.MinAge = 18 }, ""},
		{"Alter 21", func(p *Product) { p.MinAge = 21 }, "Altersgrenze"},
		// R-LBL-2: Garantielabel nur > 24 Monate, Halbjahresschritte, Marke + Modell
		{"R-LBL-2 24 Monate ohne Marke", func(p *Product) { p.Warranty = 24 }, ""},
		{"R-LBL-2 36 Monate ohne Modell", func(p *Product) { p.Warranty, p.WarrantyBr = 36, "Miele" }, "Marke und Modell"},
		{"R-LBL-2 25 Monate", func(p *Product) { p.Warranty, p.WarrantyBr, p.WarrantyMod = 25, "M", "X" }, "Halbjahresschritten"},
		{"R-LBL-2 60 Monate vollständig", func(p *Product) { p.Warranty, p.WarrantyBr, p.WarrantyMod = 60, "Miele", "W1" }, ""},
		{"Garantie bei Dienstleistung", func(p *Product) { p.Type, p.Warranty = TypeService, 12 }, "nur für Waren"},
		{"Garantie negativ", func(p *Product) { p.Warranty = -1 }, "zwischen 0"},
		// R-INF-5: Speditionsware mit Rücksendekosten
		{"R-INF-5 Spedition ohne Kosten", func(p *Product) { p.Freight = true }, "Rücksendekosten"},
		{"R-INF-5 Spedition mit Kosten", func(p *Product) { p.Freight, p.ReturnCost = true, &cost }, ""},
		{"Spedition bei Download", func(p *Product) { p.Type, p.Freight, p.ReturnCost = TypeDigital, true, &cost }, "nur bei Waren"},
		// § 18 FAGG: Ausschlussgrund passend zum Typ
		{"Ausschluss verderblich bei Ware", func(p *Product) { p.Exclusion = "perishable" }, ""},
		{"Ausschluss verderblich bei Dienstleistung", func(p *Product) { p.Type, p.Exclusion = TypeService, "perishable" }, "passt nicht"},
		{"Ausschluss Termin bei Dienstleistung", func(p *Product) { p.Type, p.Exclusion = TypeService, "leisure_date" }, ""},
		{"Ausschluss bei Download", func(p *Product) { p.Type, p.Exclusion = TypeDigital, "custom" }, "passt nicht"},
		{"Ausschluss unbekannt", func(p *Product) { p.Exclusion = "laune" }, "Unbekannter Grund"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := validProduct()
			tc.edit(&p)
			err := p.validate()
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("unerwarteter Fehler: %v", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Fatalf("Fehler = %v, erwartet %q", err, tc.want)
			}
		})
	}
}

func TestR_LBL_2_WarrantyLabelOnlyAbove24Months(t *testing.T) {
	for months, want := range map[int]bool{0: false, 24: false, 30: true, 60: true} {
		if got := (Product{Warranty: months}).WarrantyLabel(); got != want {
			t.Errorf("WarrantyLabel bei %d Monaten = %v, erwartet %v", months, got, want)
		}
	}
}

func TestVariantValidate(t *testing.T) {
	cheaper, higher := Cents(900), Cents(1500)
	tests := []struct {
		name string
		edit func(*Variant)
		want string
	}{
		{"gültig", func(*Variant) {}, ""},
		{"ohne SKU", func(v *Variant) { v.SKU = "" }, "Artikelnummer"},
		{"SKU mit Leerzeichen", func(v *Variant) { v.SKU = "WEIN 1" }, "Artikelnummer"},
		{"EAN-13 gültig", func(v *Variant) { v.GTIN = "4006381333931" }, ""},
		{"EAN-13 mit Leerzeichen", func(v *Variant) { v.GTIN = "4006381 333931" }, ""},
		{"EAN-13 falsche Prüfziffer", func(v *Variant) { v.GTIN = "4006381333932" }, "GTIN"},
		{"EAN-8 gültig", func(v *Variant) { v.GTIN = "73513537" }, ""},
		{"GTIN 11 Ziffern", func(v *Variant) { v.GTIN = "12345678901" }, "GTIN"},
		{"Streichpreis niedriger", func(v *Variant) { v.CompareAt = &cheaper }, "Streichpreis"},
		{"Streichpreis höher", func(v *Variant) { v.CompareAt = &higher }, ""},
		{"Lager negativ", func(v *Variant) { v.Stock = -1 }, "Lagerbestand"},
		{"Grundpreis nur Inhalt", func(v *Variant) { v.ContentAmount = "0,75" }, "Inhalt und Einheit"},
		{"Grundpreis vollständig", func(v *Variant) { v.ContentAmount, v.ContentUnit = "0,75", "l" }, ""},
		{"Grundpreis Einheit unbekannt", func(v *Variant) { v.ContentAmount, v.ContentUnit = "1", "fass" }, "Einheit"},
		{"Grundpreis Inhalt 0", func(v *Variant) { v.ContentAmount, v.ContentUnit = "0", "kg" }, "größer als 0"},
		{"Grundpreis Inhalt Text", func(v *Variant) { v.ContentAmount, v.ContentUnit = "viel", "kg" }, "gültige Zahl"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := Variant{SKU: "WEIN-075", Price: 1290, TrackStock: true}
			tc.edit(&v)
			err := v.validate()
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("unerwarteter Fehler: %v", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Fatalf("Fehler = %v, erwartet %q", err, tc.want)
			}
		})
	}
}

func TestSlugifyAndFileName(t *testing.T) {
	for in, want := range map[string]string{
		"Grüner Veltliner 0,75 l": "gruener-veltliner-0-75-l",
		"  Straße & Café ":        "strasse-cafe",
		"!!!":                     "produkt",
	} {
		if got := slugify(in); got != want {
			t.Errorf("slugify(%q) = %q, erwartet %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		`C:\Users\x\Rezept "neu".pdf`: "Rezept _neu_.pdf",
		"../../etc/passwd":            "passwd",
		"..":                          "download",
		"a\r\nb.zip":                  "a__b.zip",
	} {
		if got := cleanFileName(in); got != want {
			t.Errorf("cleanFileName(%q) = %q, erwartet %q", in, got, want)
		}
	}
}

// ---------- Handler mit echter SQLite ----------

// fakeBlocks steht für das Content-Modul (core.BlockContent): Raw-HTML nur für Admins.
type fakeBlocks struct{ fakeModule }

func (fakeBlocks) ValidateBlocks(body string, admin bool) error {
	if strings.Contains(body, `"raw"`) && !admin {
		return inputError("Raw-HTML dürfen nur Administratoren verwenden.")
	}
	if !json.Valid([]byte(body)) {
		return inputError("Ungültiger Inhalt.")
	}
	return nil
}
func (fakeBlocks) RenderBlocks(string) (template.HTML, error) { return "", nil }

// fakeMedia steht für das Media-Modul (core.MediaSource).
type fakeMedia struct{ fakeModule }

func (fakeMedia) MediaImages(_ context.Context, ids []int64) (map[int64]core.MediaImage, error) {
	out := map[int64]core.MediaImage{}
	for _, id := range ids {
		if id < 100 {
			out[id] = core.MediaImage{ID: id, URL: "/media/k" + strconv.FormatInt(id, 10) + "-960.webp", Thumb: "/media/k" + strconv.FormatInt(id, 10) + "-480.webp", Alt: "Bild"}
		}
	}
	return out, nil
}

type fakeModule struct{ id string }

func (f fakeModule) ID() string                    { return f.id }
func (fakeModule) Requires() []string              { return nil }
func (fakeModule) Migrations() fs.FS               { return nil }
func (fakeModule) Mount(*http.ServeMux, core.Deps) {}
func (fakeModule) AdminNav() []core.NavItem        { return nil }

type shopEnv struct {
	t       *testing.T
	db      *sql.DB
	mux     *http.ServeMux
	dataDir string
}

func newShopEnv(t *testing.T) *shopEnv {
	t.Helper()
	db := newShopDB(t)
	m := &module{}
	mods := []core.Module{m, fakeBlocks{fakeModule{"content"}}, fakeMedia{fakeModule{"media"}}}
	admin, err := core.NewAdmin(nil, nil, []core.Module{m})
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.CheckTemplates(); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	dir := t.TempDir()
	m.Mount(mux, core.Deps{DB: db, Admin: admin, DataDir: dir, Modules: mods})
	return &shopEnv{t: t, db: db, mux: mux, dataDir: dir}
}

// do schickt eine Anfrage als angemeldeter Benutzer mit role. Die
// Mindestrolle prüft hier RequireRole; Routen ohne RequireRole schützt im
// Betrieb Auth.Require (Abnahme über cmd/styrixa TestRolesPerRoute).
func (e *shopEnv) do(method, path, role string, form url.Values) *httptest.ResponseRecorder {
	e.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	r := httptest.NewRequest(method, path, body)
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	r = r.WithContext(core.WithUser(r.Context(), 1, role))
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, r)
	return w
}

func (e *shopEnv) mustStatus(w *httptest.ResponseRecorder, want int) {
	e.t.Helper()
	if w.Code != want {
		e.t.Fatalf("Status %d, erwartet %d\n%s", w.Code, want, w.Body.String())
	}
}

func (e *shopEnv) createProduct(title, typ string) int64 {
	e.t.Helper()
	w := e.do("POST", "/admin/shop/products", core.RoleEditor, url.Values{"title": {title}, "product_type": {typ}})
	e.mustStatus(w, http.StatusSeeOther)
	id, err := strconv.ParseInt(strings.TrimPrefix(w.Header().Get("Location"), "/admin/shop/products/"), 10, 64)
	if err != nil {
		e.t.Fatalf("Location %q", w.Header().Get("Location"))
	}
	return id
}

func productForm(p Product) url.Values {
	f := url.Values{
		"title": {p.Title}, "slug": {p.Slug}, "summary": {p.Summary}, "body": {p.Body}, "brand": {p.Brand},
		"status": {p.Status}, "tax_class": {p.TaxClass}, "product_type": {p.Type},
		"delivery_days": {strconv.Itoa(p.DeliveryDay)}, "min_age": {strconv.Itoa(p.MinAge)},
		"warranty_months": {strconv.Itoa(p.Warranty)}, "warranty_brand": {p.WarrantyBr}, "warranty_model": {p.WarrantyMod},
		"withdrawal_exclusion": {p.Exclusion},
	}
	if p.Freight {
		f.Set("freight", "1")
	}
	if p.ReturnCost != nil {
		f.Set("return_cost", p.ReturnCost.Input())
	}
	for _, c := range p.Categories {
		f.Add("category", strconv.FormatInt(c, 10))
	}
	for _, m := range p.Media {
		f.Add("media", strconv.FormatInt(m, 10))
	}
	return f
}

func (e *shopEnv) product(id int64) Product {
	e.t.Helper()
	p, err := catalogStore{e.db}.product(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func TestProductAdminFlow(t *testing.T) {
	e := newShopEnv(t)
	id := e.createProduct("Grüner Veltliner Reserve", TypePhysical)

	w := e.do("GET", "/admin/shop/products/"+strconv.FormatInt(id, 10), core.RoleEditor, nil)
	e.mustStatus(w, http.StatusOK)
	for _, want := range []string{`data-styrixa-template="shop-product"`, "Grüner Veltliner Reserve", "gruener-veltliner-reserve",
		core.LegalDisclaimer, `name="delivery_days"`, `data-styrixa-blocks`, "§ 18 Abs. 1 Z 4 FAGG"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("Bearbeiten-Seite ohne %q", want)
		}
	}
	// Redakteure: Steuerklasse gesperrt, keine neue Variante, kein Löschen
	for _, unwanted := range []string{"Variante anlegen", "Produkt löschen"} {
		if strings.Contains(w.Body.String(), unwanted) {
			t.Errorf("Redakteur sieht %q", unwanted)
		}
	}

	// Speichern mit allen Feldern
	p := e.product(id)
	cost := Cents(8900)
	p.Summary, p.Brand, p.DeliveryDay, p.MinAge = "Kräftig, würzig.", "Weingut X", 5, 18
	p.Warranty, p.WarrantyBr, p.WarrantyMod = 36, "Weingut X", "Reserve 2024"
	p.Freight, p.ReturnCost, p.Exclusion = true, &cost, "perishable"
	p.Body = `{"blocks":[{"type":"paragraph","data":{"text":"Hallo"}}]}`
	p.Media = []int64{3, 1, 3}
	p.Slug = ""
	e.mustStatus(e.do("POST", "/admin/shop/products/"+strconv.FormatInt(id, 10), core.RoleEditor, productForm(p)), http.StatusSeeOther)
	got := e.product(id)
	if got.DeliveryDay != 5 || got.MinAge != 18 || got.Warranty != 36 || !got.Freight || got.ReturnCost == nil || *got.ReturnCost != 8900 ||
		got.Exclusion != "perishable" || got.Body != p.Body || got.Slug != "gruener-veltliner-reserve" {
		t.Fatalf("gespeichert: %+v", got)
	}
	if len(got.Media) != 2 || got.Media[0] != 3 || got.Media[1] != 1 {
		t.Fatalf("Bilder in Reihenfolge ohne Doppel erwartet, bekommen %v", got.Media)
	}
	w = e.do("GET", "/admin/shop/products/"+strconv.FormatInt(id, 10), core.RoleEditor, nil)
	if !strings.Contains(w.Body.String(), `src="/media/k3-480.webp"`) {
		t.Error("Produktbild fehlt auf der Bearbeiten-Seite")
	}

	// Eingabefehler: 400, Meldung, Eingaben bleiben stehen
	p.DeliveryDay = 45
	w = e.do("POST", "/admin/shop/products/"+strconv.FormatInt(id, 10), core.RoleEditor, productForm(p))
	e.mustStatus(w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "§ 7a KSchG") || !strings.Contains(w.Body.String(), `value="45"`) {
		t.Errorf("Fehlerseite ohne Meldung oder Eingabe:\n%s", w.Body.String())
	}

	// Raw-HTML im Produkttext nur für Admins (Prüfung über core.BlockContent)
	p.DeliveryDay = 5
	p.Body = `{"blocks":[{"type":"raw","data":{"html":"<b>x</b>"}}]}`
	e.mustStatus(e.do("POST", "/admin/shop/products/"+strconv.FormatInt(id, 10), core.RoleEditor, productForm(p)), http.StatusBadRequest)
	e.mustStatus(e.do("POST", "/admin/shop/products/"+strconv.FormatInt(id, 10), core.RoleAdmin, productForm(p)), http.StatusSeeOther)
}

func TestProductListAndSearch(t *testing.T) {
	e := newShopEnv(t)
	e.createProduct("Rotwein", TypePhysical)
	e.createProduct("Kochkurs", TypeService)
	w := e.do("GET", "/admin/shop/products?q=koch", core.RoleEditor, nil)
	e.mustStatus(w, http.StatusOK)
	b := w.Body.String()
	if !strings.Contains(b, "Kochkurs") || strings.Contains(b, ">Rotwein<") || !strings.Contains(b, "Alle · 2") {
		t.Errorf("Suche:\n%s", b)
	}
	e.mustStatus(e.do("POST", "/admin/shop/products", core.RoleEditor, url.Values{"title": {""}, "product_type": {TypePhysical}}), http.StatusBadRequest)
}

func TestTaxClassAndPricesAdminOnly(t *testing.T) {
	e := newShopEnv(t)
	id := e.createProduct("Brot", TypePhysical)
	sid := strconv.FormatInt(id, 10)
	p := e.product(id)
	p.TaxClass = "food"
	e.mustStatus(e.do("POST", "/admin/shop/products/"+sid, core.RoleEditor, productForm(p)), http.StatusSeeOther)
	if got := e.product(id).TaxClass; got != "standard" {
		t.Fatalf("Redakteur hat Steuerklasse auf %q geändert", got)
	}
	e.mustStatus(e.do("POST", "/admin/shop/products/"+sid, core.RoleAdmin, productForm(p)), http.StatusSeeOther)
	if got := e.product(id).TaxClass; got != "food" {
		t.Fatalf("Admin: Steuerklasse %q", got)
	}

	// Variante anlegen: Preis im Preisverlauf
	vf := url.Values{"sku": {"BROT-1"}, "price": {"4,90"}, "stock": {"10"}, "track_stock": {"1"}, "content_amount": {"0,5"}, "content_unit": {"kg"}}
	e.mustStatus(e.do("POST", "/admin/shop/products/"+sid+"/variants", core.RoleAdmin, vf), http.StatusSeeOther)
	var vid int64
	if err := e.db.QueryRow(`SELECT id FROM shop_variants WHERE sku = 'BROT-1'`).Scan(&vid); err != nil {
		t.Fatal(err)
	}
	vpath := "/admin/shop/variants/" + strconv.FormatInt(vid, 10)
	history := func() []Cents {
		rows, err := e.db.Query(`SELECT price_cents FROM shop_price_history WHERE variant_id = ? ORDER BY rowid`, vid)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []Cents
		for rows.Next() {
			var c Cents
			rows.Scan(&c)
			out = append(out, c)
		}
		return out
	}
	if h := history(); len(h) != 1 || h[0] != 490 {
		t.Fatalf("Preisverlauf nach Anlegen: %v", h)
	}

	// Redakteur: Lager ja, Preis nein
	vf.Set("price", "9,90")
	vf.Set("compare_at", "19,90")
	vf.Set("stock", "7")
	e.mustStatus(e.do("POST", vpath, core.RoleEditor, vf), http.StatusSeeOther)
	v, err := catalogStore{e.db}.variant(context.Background(), vid)
	if err != nil {
		t.Fatal(err)
	}
	if v.Price != 490 || v.CompareAt != nil || v.Stock != 7 || v.ContentAmount != "0,5" || v.ContentUnit != "kg" {
		t.Fatalf("nach Redakteur: %+v", v)
	}
	if h := history(); len(h) != 1 {
		t.Fatalf("Preisverlauf ohne Preisänderung: %v", h)
	}

	// Admin: Preis ändert sich, Verlauf wächst; gleicher Preis → kein neuer Eintrag
	vf.Set("compare_at", "")
	e.mustStatus(e.do("POST", vpath, core.RoleAdmin, vf), http.StatusSeeOther)
	e.mustStatus(e.do("POST", vpath, core.RoleAdmin, vf), http.StatusSeeOther)
	if h := history(); len(h) != 2 || h[1] != 990 {
		t.Fatalf("Preisverlauf nach Preisänderung: %v", h)
	}

	// Doppelte SKU
	w := e.do("POST", "/admin/shop/products/"+sid+"/variants", core.RoleAdmin, url.Values{"sku": {"BROT-1"}, "price": {"1"}})
	e.mustStatus(w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "gibt es schon") {
		t.Error("Meldung zur doppelten SKU fehlt")
	}
	// Ungültiger Preis
	e.mustStatus(e.do("POST", "/admin/shop/products/"+sid+"/variants", core.RoleAdmin, url.Values{"sku": {"B2"}, "price": {"zwölf"}}), http.StatusBadRequest)
}

func TestActivateNeedsVariantAndFile(t *testing.T) {
	e := newShopEnv(t)
	id := e.createProduct("E-Book", TypeDigital)
	sid := strconv.FormatInt(id, 10)
	p := e.product(id)
	p.Status = StatusActive
	w := e.do("POST", "/admin/shop/products/"+sid, core.RoleEditor, productForm(p))
	e.mustStatus(w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "mindestens einer Variante") {
		t.Error("Meldung „Variante fehlt“ fehlt")
	}
	e.mustStatus(e.do("POST", "/admin/shop/products/"+sid+"/variants", core.RoleAdmin, url.Values{"sku": {"EB-1"}, "price": {"9,90"}}), http.StatusSeeOther)
	w = e.do("POST", "/admin/shop/products/"+sid, core.RoleEditor, productForm(p))
	e.mustStatus(w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "mindestens eine Datei") {
		t.Error("Meldung „Datei fehlt“ fehlt")
	}
	e.upload(id, "buch.pdf", []byte("%PDF-1.4 Inhalt"), http.StatusCreated)
	e.mustStatus(e.do("POST", "/admin/shop/products/"+sid, core.RoleEditor, productForm(p)), http.StatusSeeOther)
	if e.product(id).Status != StatusActive {
		t.Fatal("Produkt nicht aktiv")
	}
}

func TestDeleteOrderedProductBlocked(t *testing.T) {
	e := newShopEnv(t)
	id := e.createProduct("Tasche", TypePhysical)
	sid := strconv.FormatInt(id, 10)
	e.mustStatus(e.do("POST", "/admin/shop/products/"+sid+"/variants", core.RoleAdmin, url.Values{"sku": {"T-1"}, "price": {"20"}}), http.StatusSeeOther)
	insertOrder(t, e.db, "STX-9", "paid", 2000, "cs")
	if _, err := e.db.Exec(`INSERT INTO shop_order_items (order_id, variant_id, sku, title, qty, unit_price_cents, tax_rate_bp, line_total_cents, line_tax_cents)
		SELECT o.id, v.id, 'T-1', 'Tasche', 1, 2000, 2000, 2000, 333 FROM shop_orders o, shop_variants v WHERE o.number = 'STX-9'`); err != nil {
		t.Fatal(err)
	}
	w := e.do("POST", "/admin/shop/products/"+sid+"/delete", core.RoleAdmin, url.Values{})
	e.mustStatus(w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "archivieren") {
		t.Error("Hinweis auf Archivieren fehlt")
	}
	id2 := e.createProduct("Neu", TypePhysical)
	e.mustStatus(e.do("POST", "/admin/shop/products/"+strconv.FormatInt(id2, 10)+"/delete", core.RoleAdmin, url.Values{}), http.StatusSeeOther)
	if _, err := (catalogStore{e.db}).product(context.Background(), id2); !errors.Is(err, errNotFound) {
		t.Fatalf("Produkt nicht gelöscht: %v", err)
	}
}

func TestCategoryTree(t *testing.T) {
	e := newShopEnv(t)
	add := func(title string, parent int64) int64 {
		w := e.do("POST", "/admin/shop/categories", core.RoleEditor, url.Values{"title": {title}, "parent_id": {strconv.FormatInt(parent, 10)}})
		e.mustStatus(w, http.StatusSeeOther)
		var id int64
		if err := e.db.QueryRow(`SELECT id FROM shop_categories WHERE title = ?`, title).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	wein := add("Wein", 0)
	weiss := add("Weißwein", wein)
	gv := add("Grüner Veltliner", weiss)

	// Zyklus: Wein unter Grüner Veltliner
	w := e.do("POST", "/admin/shop/categories/"+strconv.FormatInt(wein, 10), core.RoleEditor,
		url.Values{"title": {"Wein"}, "slug": {"wein"}, "parent_id": {strconv.FormatInt(gv, 10)}})
	e.mustStatus(w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "eigenen Unterkategorie") {
		t.Error("Zyklus nicht erkannt")
	}
	cats, err := catalogStore{e.db}.categories(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(cats) != 3 || cats[0].ID != wein || cats[1].Depth != 1 || cats[2].Depth != 2 {
		t.Fatalf("Baum: %+v", cats)
	}
	// Seite: Unterkategorien eingerückt; Auswahl der Elternkategorie ohne eigene Unterkategorien
	w = e.do("GET", "/admin/shop/categories", core.RoleEditor, nil)
	e.mustStatus(w, http.StatusOK)
	if !strings.Contains(w.Body.String(), "shop-depth-2") || strings.Contains(w.Body.String(), "Kategorie löschen") {
		t.Error("Kategorie-Seite: Einrückung fehlt oder Löschen für Redakteur sichtbar")
	}
	// Produkt einer Kategorie zuordnen
	pid := e.createProduct("Ried Steinbühel", TypePhysical)
	p := e.product(pid)
	p.Categories = []int64{gv}
	e.mustStatus(e.do("POST", "/admin/shop/products/"+strconv.FormatInt(pid, 10), core.RoleEditor, productForm(p)), http.StatusSeeOther)
	// Löschen: Unterkategorie rückt hinauf, Zuordnung fällt weg
	e.mustStatus(e.do("POST", "/admin/shop/categories/"+strconv.FormatInt(weiss, 10)+"/delete", core.RoleAdmin, url.Values{}), http.StatusSeeOther)
	var parent sql.NullInt64
	e.db.QueryRow(`SELECT parent_id FROM shop_categories WHERE id = ?`, gv).Scan(&parent)
	if parent.Int64 != wein {
		t.Fatalf("Unterkategorie hängt an %v statt %d", parent, wein)
	}
	if got := e.product(pid).Categories; len(got) != 1 || got[0] != gv {
		t.Fatalf("Zuordnung: %v", got)
	}
}

// ---------- Private Downloads ----------

func (e *shopEnv) upload(productID int64, name string, data []byte, want int) map[string]any {
	e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("variant_id", "0")
	fw, _ := mw.CreateFormFile("file", name)
	fw.Write(data)
	mw.Close()
	r := httptest.NewRequest("POST", "/admin/shop/products/"+strconv.FormatInt(productID, 10)+"/downloads", &buf)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r = r.WithContext(core.WithUser(r.Context(), 1, core.RoleEditor))
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, r)
	e.mustStatus(w, want)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func TestDownloadsArePrivate(t *testing.T) {
	e := newShopEnv(t)
	id := e.createProduct("Hörbuch", TypeDigital)
	secret := []byte("GEHEIMER-INHALT-" + strings.Repeat("x", 4096))
	res := e.upload(id, `..\..\Hörbuch "Teil 1".mp3`, secret, http.StatusCreated)
	if res["name"] != "Hörbuch _Teil 1_.mp3" {
		t.Errorf("Dateiname %v", res["name"])
	}
	sum := sha256.Sum256(secret)
	var key, dbSum string
	var size int64
	if err := e.db.QueryRow(`SELECT file_key, sha256, size_bytes FROM shop_downloads WHERE product_id = ?`, id).Scan(&key, &dbSum, &size); err != nil {
		t.Fatal(err)
	}
	if dbSum != hex.EncodeToString(sum[:]) || size != int64(len(secret)) || !validKey(key) {
		t.Fatalf("Eintrag: key=%q sha=%q size=%d", key, dbSum, size)
	}
	path := filepath.Join(e.dataDir, downloadDir, key)
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("Rechte %v, erwartet 0600", st.Mode().Perm())
	}
	if dir, _ := os.Stat(filepath.Dir(path)); dir.Mode().Perm() != 0o700 {
		t.Errorf("Ordnerrechte %v, erwartet 0700", dir.Mode().Perm())
	}
	if left, _ := filepath.Glob(filepath.Join(e.dataDir, downloadDir, ".upload-*")); len(left) != 0 {
		t.Errorf("temporäre Dateien liegen geblieben: %v", left)
	}

	// Keine Route liefert die Datei – weder unter ihrem Schlüssel noch über
	// den Datenordner, für keine Rolle und ohne Anmeldung.
	var dlID int64
	e.db.QueryRow(`SELECT id FROM shop_downloads WHERE file_key = ?`, key).Scan(&dlID)
	paths := []string{
		"/" + key, "/" + downloadDir + "/" + key, "/styrixa-data/" + downloadDir + "/" + key, "/media/" + key,
		"/shop/" + key, "/shop/download/" + key, "/admin/shop/downloads/" + strconv.FormatInt(dlID, 10),
		"/admin/shop/products/" + strconv.FormatInt(id, 10) + "/downloads",
	}
	for _, p := range paths {
		for _, role := range []string{"", core.RoleAdmin} {
			r := httptest.NewRequest("GET", p, nil)
			if role != "" {
				r = r.WithContext(core.WithUser(r.Context(), 1, role))
			}
			w := httptest.NewRecorder()
			e.mux.ServeHTTP(w, r)
			if bytes.Contains(w.Body.Bytes(), secret[:16]) {
				t.Errorf("GET %s (%q) liefert den Dateiinhalt", p, role)
			}
		}
	}
	// Die Bearbeiten-Seite nennt die Datei, aber keinen Link auf den Inhalt.
	w := e.do("GET", "/admin/shop/products/"+strconv.FormatInt(id, 10), core.RoleAdmin, nil)
	if !strings.Contains(w.Body.String(), "Hörbuch _Teil 1_.mp3") || strings.Contains(w.Body.String(), key) {
		t.Error("Bearbeiten-Seite: Datei fehlt oder Schlüssel sichtbar")
	}

	// Löschen (Admin) entfernt Eintrag und Datei
	e.mustStatus(e.do("POST", "/admin/shop/downloads/"+strconv.FormatInt(dlID, 10)+"/delete", core.RoleAdmin, url.Values{}), http.StatusSeeOther)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Datei nach dem Löschen noch da: %v", err)
	}
}

func TestDownloadUploadLimits(t *testing.T) {
	e := newShopEnv(t)
	old := maxDownloadBytes
	maxDownloadBytes = 1024
	t.Cleanup(func() { maxDownloadBytes = old })

	id := e.createProduct("Software", TypeDigital)
	res := e.upload(id, "gross.zip", bytes.Repeat([]byte("a"), 2048), http.StatusBadRequest)
	if !strings.Contains(res["error"].(string), "zu groß") {
		t.Errorf("Meldung %v", res["error"])
	}
	e.upload(id, "leer.zip", nil, http.StatusBadRequest)
	if left, _ := os.ReadDir(filepath.Join(e.dataDir, downloadDir)); len(left) != 0 {
		t.Errorf("abgelehnte Uploads liegen im Datenordner: %d Dateien", len(left))
	}
	// Nur Download-Produkte haben Dateien
	ware := e.createProduct("Becher", TypePhysical)
	e.upload(ware, "x.pdf", []byte("x"), http.StatusBadRequest)
}

// R-LIE-1: Lieferzeit je Ware höchstens 30 Tage (§ 7a KSchG).
func TestR_LIE_1_DeliveryDaysMax30(t *testing.T) {
	for days, ok := range map[int]bool{0: false, 1: true, 30: true, 31: false} {
		p := validProduct()
		p.DeliveryDay = days
		if err := p.validate(); (err == nil) != ok {
			t.Errorf("Lieferzeit %d Tage: Fehler = %v", days, err)
		}
	}
}

// R-INF-5: Speditionsware nur mit Angabe der Rücksendekosten.
func TestR_INF_5_FreightNeedsReturnCost(t *testing.T) {
	p := validProduct()
	p.Freight = true
	if err := p.validate(); err == nil {
		t.Fatal("Speditionsware ohne Rücksendekosten angenommen")
	}
	c := Cents(0) // auch „kostenlos“ ist eine Angabe
	p.ReturnCost = &c
	if err := p.validate(); err != nil {
		t.Fatal(err)
	}
}
