package shop

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Abnahme Session 5.3: Preisangaben, Grundpreis, 30-Tage-Tiefstpreis, Labels,
// Hinweise je Produkttyp, JSON-LD (R-PRE-1…4, R-LBL-1/2/4, R-INF-1/5/6).

type storeEnv struct {
	t   *testing.T
	db  *sql.DB
	st  core.SettingsStore
	mux *http.ServeMux
}

func newStoreEnv(t *testing.T) *storeEnv {
	t.Helper()
	db := newShopDB(t)
	st := core.SettingsStore{DB: db}
	m := &module{}
	mods := []core.Module{&legalPages{published: true}, m, fakeMedia{fakeModule{"media"}}}
	public, err := core.NewPublic(st, mods)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	public.Mount(mux)
	m.Mount(mux, core.Deps{DB: db, Settings: st, Site: public, Modules: mods})
	return &storeEnv{t: t, db: db, st: st, mux: mux}
}

func (e *storeEnv) get(path string) *httptest.ResponseRecorder {
	e.t.Helper()
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

func (e *storeEnv) page(path string) string {
	e.t.Helper()
	w := e.get(path)
	if w.Code != http.StatusOK {
		e.t.Fatalf("GET %s: %d\n%s", path, w.Code, w.Body.String())
	}
	return w.Body.String()
}

func (e *storeEnv) exec(q string, args ...any) int64 {
	e.t.Helper()
	res, err := e.db.Exec(q, args...)
	if err != nil {
		e.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

// prod legt ein aktives Produkt an; extra setzt weitere Spalten.
func (e *storeEnv) prod(slug, typ string, extra map[string]any) int64 {
	cols, vals, args := []string{"slug", "title", "status", "product_type"}, []string{"?", "?", "'active'", "?"}, []any{slug, "Produkt " + slug, typ}
	for k, v := range extra {
		cols, vals, args = append(cols, k), append(vals, "?"), append(args, v)
	}
	return e.exec(`INSERT INTO shop_products (`+strings.Join(cols, ",")+`) VALUES (`+strings.Join(vals, ",")+`)`, args...)
}

func (e *storeEnv) variant(pid int64, sku string, price int64, extra map[string]any) int64 {
	cols, vals, args := []string{"product_id", "sku", "price_cents"}, []string{"?", "?", "?"}, []any{pid, sku, price}
	for k, v := range extra {
		cols, vals, args = append(cols, k), append(vals, "?"), append(args, v)
	}
	return e.exec(`INSERT INTO shop_variants (`+strings.Join(cols, ",")+`) VALUES (`+strings.Join(vals, ",")+`)`, args...)
}

func (e *storeEnv) history(vid int64, price int64, ago time.Duration) {
	e.exec(`INSERT INTO shop_price_history (variant_id, price_cents, changed_at) VALUES (?, ?, ?)`,
		vid, price, time.Now().UTC().Add(-ago).Format(historyLayout))
}

const day = 24 * time.Hour

func TestR_PRE_1_PriceNote(t *testing.T) {
	e := newStoreEnv(t)
	e.variant(e.prod("wein", TypePhysical, nil), "W1", 1290, map[string]any{"track_stock": 0})
	e.variant(e.prod("ebook", TypeDigital, nil), "E1", 990, nil)

	for _, path := range []string{"/shop", "/shop/wein"} {
		body := e.page(path)
		if !strings.Contains(body, TextInclVAT+`, zzgl. <a href="/versand-zahlung">Versand</a>`) {
			t.Errorf("%s: Preisangabe mit Versand-Link fehlt", path)
		}
		if !strings.Contains(body, "€ 12,90") {
			t.Errorf("%s: Preis € 12,90 fehlt", path)
		}
	}
	body := e.page("/shop/ebook")
	if !strings.Contains(body, `<span class="stx-price-note">`+TextInclVAT+`</span>`) {
		t.Errorf("Download: „%s“ ohne Versand erwartet", TextInclVAT)
	}
	if strings.Contains(body, "zzgl. ") {
		t.Error("Download: kein Versandhinweis erwartet")
	}
}

func TestR_PRE_2_BasePrice(t *testing.T) {
	cases := []struct {
		price        Cents
		amount, unit string
		want         Cents
		label        string
		ok           bool
	}{
		{1290, "0,75", "l", 1720, "1 l", true},
		{399, "500", "g", 798, "1 kg", true},
		{249, "250", "ml", 996, "1 l", true},
		{1000, "3", "stk", 333, "1 Stück", true},
		{1001, "1,5", "kg", 667, "1 kg", true}, // 667,33 → 667
		{1, "0,003", "kg", 333, "1 kg", true},
		{1290, "", "", 0, "", false},
		{1290, "0", "l", 0, "", false},
		{1290, "1", "fass", 0, "", false},
		{1290, "1,2345", "l", 0, "", false},
	}
	for _, c := range cases {
		got, label, ok := basePrice(c.price, c.amount, c.unit)
		if ok != c.ok || got != c.want || label != c.label {
			t.Errorf("basePrice(%d, %q, %q) = %d %q %v, erwartet %d %q %v", c.price, c.amount, c.unit, got, label, ok, c.want, c.label, c.ok)
		}
	}
	e := newStoreEnv(t)
	e.variant(e.prod("wein", TypePhysical, nil), "W1", 1290, map[string]any{"content_amount": 0.75, "content_unit": "l", "track_stock": 0})
	if body := e.page("/shop/wein"); !strings.Contains(body, TextBasePrice+": € 17,20 / 1 l") {
		t.Error("Grundpreis „€ 17,20 / 1 l“ fehlt auf der Produktseite")
	}
}

func TestR_PRE_3_Lowest30(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) string { return now.Add(-d).Format(historyLayout) }
	pp := func(price Cents, ago time.Duration, seq int64) pricePoint { return pricePoint{price, at(ago), seq} }
	cases := []struct {
		name    string
		hist    []pricePoint
		current Cents
		want    Cents
	}{
		{"kein Verlauf", nil, 800, 800},
		{"neues Produkt, nur aktueller Preis", []pricePoint{pp(800, 2*day, 1)}, 800, 800},
		{"Senkung heute, vorher 100", []pricePoint{pp(1000, 90*day, 1), pp(800, 0, 2)}, 800, 1000},
		{"Zwischenpreis im Zeitraum zählt", []pricePoint{pp(1000, 90*day, 1), pp(900, 20*day, 2), pp(1000, 10*day, 3), pp(800, day, 4)}, 800, 900},
		{"Preis vor dem Zeitraum endet davor", []pricePoint{pp(500, 90*day, 1), pp(1000, 40*day, 2), pp(800, day, 3)}, 800, 1000},
		{"Preis galt zu Beginn des Zeitraums", []pricePoint{pp(700, 50*day, 1), pp(800, 5*day, 2)}, 800, 700},
		{"aktueller Preis seit über 30 Tagen", []pricePoint{pp(1000, 90*day, 1), pp(800, 31*day, 2)}, 800, 800},
		{"Erhöhung nach Senkung", []pricePoint{pp(700, 20*day, 1), pp(900, day, 2)}, 900, 700},
		{"gleiche Sekunde zählt nicht", []pricePoint{pp(1000, 60*day, 1), pp(100, day, 2), pp(800, day, 3)}, 800, 1000},
		{"unsortiert", []pricePoint{pp(800, 0, 2), pp(1000, 90*day, 1)}, 800, 1000},
	}
	for _, c := range cases {
		if got := lowest30(c.hist, c.current, now); got != c.want {
			t.Errorf("%s: %d, erwartet %d", c.name, got, c.want)
		}
	}

	e := newStoreEnv(t)
	v := e.variant(e.prod("aktion", TypePhysical, nil), "A1", 800, map[string]any{"compare_at_cents": 1200, "track_stock": 0})
	e.history(v, 1000, 60*day)
	e.history(v, 950, 20*day)
	e.history(v, 800, time.Hour)
	w := e.variant(e.prod("normal", TypePhysical, nil), "N1", 800, map[string]any{"track_stock": 0})
	e.history(w, 1000, 20*day)
	e.history(w, 800, time.Hour)
	for _, path := range []string{"/shop", "/shop/aktion"} {
		body := e.page(path)
		if !strings.Contains(body, "statt <s>€ 12,00</s>") || !strings.Contains(body, TextLowest30+": € 9,50") {
			t.Errorf("%s: Streichpreis mit Tiefstpreis € 9,50 erwartet", path)
		}
	}
	if body := e.page("/shop/normal"); strings.Contains(body, TextLowest30) {
		t.Error("ohne Streichpreis kein Tiefstpreis")
	}
}

func TestR_PRE_4_SmallBusiness(t *testing.T) {
	e := newStoreEnv(t)
	if err := e.st.Set(context.Background(), core.KeyLegalOperator, `{"name":"Kleinbetrieb","small_business":true}`); err != nil {
		t.Fatal(err)
	}
	e.variant(e.prod("wein", TypePhysical, nil), "W1", 1290, map[string]any{"track_stock": 0})
	body := e.page("/shop/wein")
	if !strings.Contains(body, "Umsatzsteuerbefreit – Kleinunternehmer gemäß § 6 Abs. 1 Z 27 UStG.") {
		t.Error("Kleinunternehmer-Hinweis (exakter Wortlaut) fehlt")
	}
	if strings.Contains(body, TextInclVAT) {
		t.Errorf("Kleinunternehmer: kein „%s“", TextInclVAT)
	}
	if !strings.Contains(body, `zzgl. <a href="/versand-zahlung">Versand</a>`) {
		t.Error("Kleinunternehmer: Versandhinweis fehlt")
	}
}

func TestR_LBL_1_GuaranteeNotice(t *testing.T) {
	e := newStoreEnv(t)
	body := e.page("/") // jede Seite: zentraler Link im Pflicht-Hook stx:foot
	if !strings.Contains(body, `<a class="stx-guarantee" href="/shop/gewaehrleistung">Ihre gesetzlichen Gewährleistungsrechte</a>`) {
		t.Error("Link auf den Gewährleistungshinweis fehlt im Footer")
	}
	body = e.page(core.PathGuarantee)
	for _, want := range []string{`src="/shop/static/eu-label/gewaehrleistung-de.svg"`, `href="https://europa.eu/youreurope/garantien"`} {
		if !strings.Contains(body, want) {
			t.Errorf("Gewährleistungsseite: %s fehlt", want)
		}
	}
	w := e.get(pathGuaranteeSVG)
	sum := sha256.Sum256(w.Body.Bytes())
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/svg+xml" ||
		hex.EncodeToString(sum[:]) != "fd39364dbe42fa775ff55fb9b7aa80c377a5d04219929fef86a8522eed486b1a" {
		t.Errorf("Hinweis nicht unverändert ausgeliefert: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	if e.get("/shop/static/eu-label/garantielabel.svg").Code != 404 || e.get("/shop/static/VENDOR.md").Code != 404 {
		t.Error("nur freigegebene Dateien unter /shop/static/")
	}
}

func TestR_LBL_2_WarrantyLabel(t *testing.T) {
	e := newStoreEnv(t)
	id := e.prod("bohrer", TypePhysical, map[string]any{"warranty_months": 30, "warranty_brand": "Bosch & Söhne", "warranty_model": `<X-200>`})
	e.variant(id, "B1", 9900, map[string]any{"track_stock": 0})
	e.variant(e.prod("kurz", TypePhysical, map[string]any{"warranty_months": 24}), "K1", 100, map[string]any{"track_stock": 0})

	body := e.page("/shop/bohrer")
	for _, want := range []string{`/shop/garantielabel/1-kurz.svg`, `/shop/garantielabel/1.svg`, urlCommercialGuara,
		`alt="EU-Garantielabel: Herstellergarantie 2,5 Jahre`} {
		if !strings.Contains(body, want) {
			t.Errorf("Produktseite: %s fehlt", want)
		}
	}
	if strings.Contains(e.page("/shop/kurz"), "garantielabel") {
		t.Error("Garantie von 24 Monaten: kein Label")
	}

	w := e.get("/shop/garantielabel/1.svg")
	svg := w.Body.String()
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("Label: %d", w.Code)
	}
	for _, want := range []string{">2,5</tspan>", ">Bosch &amp; Söhne</text>", ">&lt;X-200&gt;</text>", "font/woff2;base64,"} {
		if !strings.Contains(svg, want) {
			t.Errorf("Label: %s fehlt", want)
		}
	}
	for _, bad := range []string{">XX<", "Brand/", "Model identifier", "<X-200>"} {
		if strings.Contains(svg, bad) {
			t.Errorf("Label enthält %q", bad)
		}
	}
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Error("Label ohne sandbox-CSP")
	}
	if n := e.get("/shop/garantielabel/1-kurz.svg"); n.Code != 200 || !strings.Contains(n.Body.String(), ">2,5</tspan>") {
		t.Errorf("verschachteltes Label: %d", n.Code)
	}
	for _, path := range []string{"/shop/garantielabel/2.svg", "/shop/garantielabel/99.svg", "/shop/garantielabel/1.png", "/shop/garantielabel/x.svg"} {
		if c := e.get(path).Code; c != 404 {
			t.Errorf("%s: %d, erwartet 404", path, c)
		}
	}
	e.exec(`UPDATE shop_products SET status = 'draft' WHERE id = ?`, id)
	if c := e.get("/shop/garantielabel/1.svg").Code; c != 404 {
		t.Errorf("Entwurf: Label %d, erwartet 404", c)
	}
}

// Die offiziellen Vorlagen müssen die Platzhalter genau einmal enthalten
// (Schutz beim Aktualisieren der Dateien, siehe VENDOR.md).
func TestLabelTemplates(t *testing.T) {
	full, _ := publicAssets.ReadFile("assets/eu-label/garantielabel.svg")
	nested, _ := publicAssets.ReadFile("assets/eu-label/garantielabel-kurz.svg")
	if _, err := fillLabel(full, "3", "Marke", "Modell", nil); err != nil {
		t.Error(err)
	}
	if _, err := fillNested(nested, "3", nil); err != nil {
		t.Error(err)
	}
	if _, err := fillLabel([]byte("<svg/>"), "3", "M", "M", nil); err == nil {
		t.Error("Vorlage ohne Platzhalter angenommen")
	}
	years := map[int]string{25: "", 30: "2,5", 36: "3", 60: "5", 24: "", 31: "", 150: "12,5"}
	for months, want := range years {
		got, ok := labelYears(months)
		if got != want || ok != (want != "") {
			t.Errorf("labelYears(%d) = %q %v, erwartet %q", months, got, ok, want)
		}
	}
	long, _ := fillLabel(full, "12,5", strings.Repeat("Marke", 10), strings.Repeat("Modell", 10), nil)
	if !regexp.MustCompile(`style="font-size:[0-9.]+px"><tspan x="0" y="0">12,5<`).Match(long) || !strings.Contains(string(long), `style="font-size:4.50px">`) {
		t.Error("lange Werte: Schriftgröße nicht angepasst")
	}
}

func TestR_LBL_4_DigitalServiceNoLabel(t *testing.T) {
	e := newStoreEnv(t)
	e.variant(e.prod("ebook", TypeDigital, nil), "E1", 990, nil)
	e.variant(e.prod("kurs", TypeService, nil), "S1", 9900, nil)
	for path, want := range map[string]string{"/shop/ebook": textDigitalWarr, "/shop/kurs": textServiceWarr} {
		body := e.page(path)
		if !strings.Contains(body, want) {
			t.Errorf("%s: Gewährleistungstext fehlt", path)
		}
		if strings.Contains(body, "garantielabel") || strings.Contains(body, `class="stx-note-warranty">Es gilt`) {
			t.Errorf("%s: kein Label erwartet", path)
		}
	}
}

func TestR_INF_1_ProductCharacteristics(t *testing.T) {
	e := newStoreEnv(t)
	if err := e.st.Set(context.Background(), core.KeyLegalOperator, `{"name":"Weingut Muster"}`); err != nil {
		t.Fatal(err)
	}
	id := e.prod("wein", TypePhysical, map[string]any{"summary": "Trocken, fruchtig.", "brand": "Weingut Muster", "delivery_days": 3})
	e.exec(`INSERT INTO shop_product_media (product_id, media_id, position) VALUES (?, 7, 0)`, id)
	e.variant(id, "W1", 1290, map[string]any{"name": "0,75 l", "gtin": "4006381333931", "track_stock": 0})
	e.variant(id, "W2", 2490, map[string]any{"name": "1,5 l", "track_stock": 0})
	body := e.page("/shop/wein")
	for _, want := range []string{"<h1>Produkt wein</h1>", "Trocken, fruchtig.", "Weingut Muster", "0,75 l", "1,5 l",
		"Lieferzeit: 3 Tage", `src="/media/k7-960.webp"`, `href="/impressum"`} {
		if !strings.Contains(body, want) {
			t.Errorf("Produktseite: %q fehlt", want)
		}
	}
	if catalog := e.page("/shop"); !strings.Contains(catalog, `<span class="stx-price-from">ab</span>`) {
		t.Error("Katalog: „ab“-Preis bei Varianten mit unterschiedlichen Preisen fehlt")
	}
}

func TestR_INF_5_FreightNotice(t *testing.T) {
	e := newStoreEnv(t)
	e.variant(e.prod("sofa", TypePhysical, map[string]any{"freight": 1, "return_cost_cents": 8900}), "S1", 99900, map[string]any{"track_stock": 0})
	body := e.page("/shop/sofa")
	if !strings.Contains(body, "Speditionsware") || !strings.Contains(body, "höchstens € 89,00") ||
		!strings.Contains(body, `<a href="/widerrufsbelehrung">Widerrufsbelehrung</a>`) {
		t.Error("Speditionshinweis mit Rücksendekosten und Link fehlt")
	}
}

func TestR_INF_6_WithdrawalNotes(t *testing.T) {
	e := newStoreEnv(t)
	cases := []struct {
		slug, typ, exclusion, want string
	}{
		{"ware", TypePhysical, "", ""},
		{"ebook", TypeDigital, "", "§ 18 Abs. 1 Z 11 FAGG"},
		{"kurs", TypeService, "", "§ 18 Abs. 1 Z 1 FAGG"},
		{"kaese", TypePhysical, "perishable", "§ 18 Abs. 1 Z 4 FAGG"},
		{"zahnbuerste", TypePhysical, "hygiene", "Versiegelung nach der Lieferung entfernen"},
		{"konzert", TypeService, "leisure_date", "§ 18 Abs. 1 Z 10 FAGG"},
	}
	for _, c := range cases {
		e.variant(e.prod(c.slug, c.typ, map[string]any{"withdrawal_exclusion": c.exclusion}), "V-"+c.slug, 100, map[string]any{"track_stock": 0})
		body := e.page("/shop/" + c.slug)
		has := strings.Contains(body, `class="stx-note-withdrawal"`)
		if c.want == "" && has {
			t.Errorf("%s: kein Widerrufshinweis erwartet", c.slug)
		}
		if c.want != "" && (!has || !strings.Contains(body, c.want)) {
			t.Errorf("%s: Hinweis mit %q fehlt", c.slug, c.want)
		}
	}
	for code := range exclusionTexts {
		if _, ok := exclusionFor(code); !ok {
			t.Errorf("Text für unbekannten Grund %q", code)
		}
	}
	for _, ex := range withdrawalExclusions {
		if exclusionTexts[ex.Code] == "" {
			t.Errorf("Grund %q ohne Kundentext", ex.Code)
		}
	}
}

func TestProductNotesPerType(t *testing.T) {
	e := newStoreEnv(t)
	e.variant(e.prod("wein", TypePhysical, map[string]any{"min_age": 18, "delivery_days": 1}), "W1", 100, map[string]any{"stock": 0, "track_stock": 1})
	body := e.page("/shop/wein")
	for _, want := range []string{"Abgabe nur an Personen ab 18 Jahren.", "Derzeit nicht lieferbar."} {
		if !strings.Contains(body, want) {
			t.Errorf("%q fehlt", want)
		}
	}
	e.exec(`UPDATE shop_variants SET stock = 5`)
	if body := e.page("/shop/wein"); !strings.Contains(body, "Lieferzeit: 1 Tag<") {
		t.Error("Lieferzeit „1 Tag“ fehlt")
	}
}

func TestProductJSONLD(t *testing.T) {
	e := newStoreEnv(t)
	if err := e.st.Set(context.Background(), core.KeySiteURL, "https://wein.example.at"); err != nil {
		t.Fatal(err)
	}
	id := e.prod("wein", TypePhysical, map[string]any{"brand": "Muster", "summary": "Trocken </script> & gut"})
	e.exec(`INSERT INTO shop_product_media (product_id, media_id, position) VALUES (?, 7, 0)`, id)
	e.variant(id, "W1", 1290, map[string]any{"gtin": "4006381333931", "stock": 0, "track_stock": 1})
	body := e.page("/shop/wein")
	m := regexp.MustCompile(`(?s)<script type="application/ld\+json">(.*?)</script>`).FindStringSubmatch(body)
	if m == nil {
		t.Fatal("JSON-LD fehlt")
	}
	var ld map[string]any
	if err := json.Unmarshal([]byte(m[1]), &ld); err != nil {
		t.Fatalf("JSON-LD ungültig: %v\n%s", err, m[1])
	}
	offer, _ := ld["offers"].(map[string]any)
	if ld["@type"] != "Product" || ld["gtin"] != "4006381333931" || offer["price"] != "12.90" || offer["priceCurrency"] != "EUR" ||
		offer["availability"] != "https://schema.org/OutOfStock" || ld["url"] != "https://wein.example.at/shop/wein" ||
		ld["description"] != "Trocken </script> & gut" {
		t.Errorf("JSON-LD: %v", ld)
	}
	if imgs, _ := ld["image"].([]any); len(imgs) != 1 || imgs[0] != "https://wein.example.at/media/k7-960.webp" {
		t.Errorf("JSON-LD Bild: %v", ld["image"])
	}
}

func TestStorefrontRoutes(t *testing.T) {
	e := newStoreEnv(t)
	cat := e.exec(`INSERT INTO shop_categories (slug, title) VALUES ('rotwein', 'Rotwein')`)
	sub := e.exec(`INSERT INTO shop_categories (slug, title, parent_id) VALUES ('reserve', 'Reserve', ?)`, cat)
	e.exec(`INSERT INTO shop_categories (slug, title) VALUES ('weiss', 'Weißwein')`)
	in := e.prod("zweigelt", TypePhysical, nil)
	e.variant(in, "Z1", 100, map[string]any{"track_stock": 0})
	e.exec(`INSERT INTO shop_product_categories (product_id, category_id) VALUES (?, ?)`, in, sub)
	e.variant(e.prod("veltliner", TypePhysical, nil), "V1", 100, map[string]any{"track_stock": 0})
	e.prod("ohne-variante", TypePhysical, nil)
	d := e.prod("entwurf", TypePhysical, nil)
	e.variant(d, "D1", 100, nil)
	e.exec(`UPDATE shop_products SET status = 'draft' WHERE id = ?`, d)

	body := e.page("/shop/kategorie/rotwein")
	if !strings.Contains(body, "Produkt zweigelt") || strings.Contains(body, "Produkt veltliner") || !strings.Contains(body, "<h1>Rotwein</h1>") {
		t.Error("Kategorie zeigt nicht genau die Produkte der Kategorie samt Unterkategorien")
	}
	body = e.page("/shop")
	if !strings.Contains(body, "Produkt zweigelt") || !strings.Contains(body, "Produkt veltliner") || strings.Contains(body, "ohne-variante") || strings.Contains(body, "entwurf") {
		t.Error("Katalog: nur aktive Produkte mit Variante")
	}
	if !strings.Contains(body, `href="/shop/kategorie/weiss"`) {
		t.Error("Kategorie-Navigation fehlt")
	}
	if !strings.Contains(e.page("/shop/kategorie/weiss"), msgNoProducts) {
		t.Error("leere Kategorie ohne Hinweis")
	}
	for _, path := range []string{"/shop/entwurf", "/shop/ohne-variante", "/shop/gibts-nicht", "/shop/kategorie/gibts-nicht", "/shop?seite=2", "/shop?seite=x"} {
		if c := e.get(path).Code; c != 404 {
			t.Errorf("%s: %d, erwartet 404", path, c)
		}
	}
	if w := e.get("/shop/"); w.Code != http.StatusMovedPermanently {
		t.Errorf("/shop/: %d, erwartet 301", w.Code)
	}
	for i := 0; i < pageSize; i++ {
		e.variant(e.prod("p"+strings.Repeat("x", i+1), TypePhysical, nil), "P"+strings.Repeat("x", i+1), 100, nil)
	}
	if body := e.page("/shop?seite=2"); !strings.Contains(body, `rel="prev"`) || !strings.Contains(body, "Seite 2 von 2") {
		t.Error("Blättern fehlt")
	}
}

func TestReservedProductSlugs(t *testing.T) {
	for _, s := range reservedProductSlugs {
		p := Product{Title: "X", Slug: s, Type: TypeDigital, Status: StatusDraft, TaxClass: "standard"}
		if err := p.validate(); err == nil {
			t.Errorf("Adresse %q angenommen", s)
		}
	}
	e := newShopEnv(t)
	id := e.createProduct("Warenkorb", TypeDigital)
	if p := e.product(id); p.Slug == "warenkorb" {
		t.Error("createProduct vergibt reservierte Adresse")
	}
}
