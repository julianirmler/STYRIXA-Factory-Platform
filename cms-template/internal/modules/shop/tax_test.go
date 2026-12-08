package shop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Abnahme Session 5.4: R-STE-1 (Satz nach Leistungsort mit OSS, Sätze aller
// EU-Länder mit Gültigkeit, Kleinunternehmer) und R-STE-2 (OSS-Export).

var taxDay = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

// TestR_STE_1_TaxMatrix: AT/DE/IT × Waren/Lebensmittel × OSS an/aus × Kleinunternehmer.
func TestR_STE_1_TaxMatrix(t *testing.T) {
	db := newShopDB(t)
	ctx := context.Background()
	cases := []struct {
		dest, class string
		oss, ku     bool
		country     string
		bp          int64
	}{
		{"AT", "standard", false, false, "AT", 2000},
		{"AT", "standard", true, false, "AT", 2000},
		{"AT", "food", false, false, "AT", 490},
		{"AT", "food", true, false, "AT", 490},
		{"DE", "standard", false, false, "AT", 2000},
		{"DE", "standard", true, false, "DE", 1900},
		{"DE", "food", false, false, "AT", 490},
		{"DE", "food", true, false, "DE", 700},
		{"IT", "standard", false, false, "AT", 2000},
		{"IT", "standard", true, false, "IT", 2200},
		{"IT", "food", false, false, "AT", 490},
		{"IT", "food", true, false, "IT", 400},
		{"IT", "zero", true, false, "IT", 0},
		// Kleinunternehmer: 0 %, Steuerland immer der Sitz.
		{"AT", "standard", false, true, "AT", 0},
		{"DE", "standard", false, true, "AT", 0},
		{"IT", "food", false, true, "AT", 0},
	}
	for _, c := range cases {
		rule := TaxRule{ShopCountry: "AT", OSS: c.oss, SmallBusiness: c.ku}
		k, err := rule.Key(ctx, db, c.dest, c.class, taxDay)
		want := TaxKey{Supply: c.dest, Country: c.country, RateBP: c.bp}
		if err != nil || k != want {
			t.Errorf("%s %s OSS=%v KU=%v: %+v %v, want %+v", c.dest, c.class, c.oss, c.ku, k, err, want)
		}
	}
	// Kleinunternehmer + OSS ist ausgeschlossen (entschieden 08.12.2026).
	if _, err := (TaxRule{ShopCountry: "AT", OSS: true, SmallBusiness: true}).Key(ctx, db, "DE", "standard", taxDay); !errors.Is(err, ErrSmallBusinessOSS) {
		t.Errorf("KU+OSS: %v", err)
	}
	// v1 nur EU: Schweiz/Liechtenstein werden nicht beliefert, ein Sitz außerhalb nicht unterstützt.
	for _, rule := range []TaxRule{{ShopCountry: "AT"}, {ShopCountry: "AT", OSS: true}} {
		if _, err := rule.Key(ctx, db, "CH", "standard", taxDay); !errors.Is(err, ErrCountryNotEU) {
			t.Errorf("CH: %v", err)
		}
	}
	if _, err := (TaxRule{ShopCountry: "LI"}).Key(ctx, db, "AT", "standard", taxDay); !errors.Is(err, ErrCountryNotEU) {
		t.Errorf("Sitz LI: %v", err)
	}
	// Fehlender Satz wird nie durch einen anderen ersetzt.
	if _, err := (TaxRule{ShopCountry: "AT", OSS: true}).Key(ctx, db, "DE", "reduced13", taxDay); !errors.Is(err, ErrNoTaxRate) {
		t.Errorf("DE 13 %%: %v", err)
	}
}

// TestR_STE_1_SupplyCountry: Ort der Leistung je Produkttyp.
func TestR_STE_1_SupplyCountry(t *testing.T) {
	cases := []struct {
		typ        string
		electronic bool
		want       string
	}{
		{TypePhysical, false, "DE"}, // Lieferland
		{TypeDigital, false, "IT"},  // Rechnungsland (Wohnsitz)
		{TypeService, true, "IT"},   // elektronisch erbracht
		{TypeService, false, "AT"},  // Sitz des Shops
	}
	for _, c := range cases {
		if got := SupplyCountry("AT", c.typ, c.electronic, "DE", "IT"); got != c.want {
			t.Errorf("%s electronic=%v: %s, want %s", c.typ, c.electronic, got, c.want)
		}
	}
}

// TestR_STE_1_UniformGross: gleicher Bruttopreis, USt je Zielland herausgerechnet.
func TestR_STE_1_UniformGross(t *testing.T) {
	for _, c := range []struct {
		key  TaxKey
		want Cents
	}{
		{TaxKey{"AT", "AT", 2000}, 1983}, // 119,00 / 1,20 → 99,17
		{TaxKey{"DE", "DE", 1900}, 1900}, // 119,00 / 1,19 → 100,00
		{TaxKey{"IT", "IT", 2200}, 2146}, // 119,00 / 1,22 → 97,54
	} {
		tot := Calculate([]Line{{SKU: "A", Qty: 1, UnitGross: 11900, Tax: c.key}}, 0, nil)
		if tot.Total != 11900 || tot.Tax != c.want || len(tot.Rates) != 1 || tot.Rates[0].TaxKey != c.key {
			t.Errorf("%+v: %+v", c.key, tot)
		}
	}
	// Gemischte Bestellung: Ware nach DE (OSS), Dienstleistung am Sitz (AT).
	de, at := TaxKey{"DE", "DE", 1900}, TaxKey{"AT", "AT", 2000}
	tot := Calculate([]Line{{SKU: "W", Qty: 1, UnitGross: 11900, Tax: de, Physical: true}, {SKU: "S", Qty: 1, UnitGross: 6000, Tax: at}}, 490, nil)
	want := []TaxLine{{at, 6000, 1000}, {de, 12390, 1978}}
	if len(tot.Rates) != 2 || tot.Rates[0] != want[0] || tot.Rates[1] != want[1] || tot.Tax != 2978 {
		t.Errorf("gemischt: %+v", tot.Rates)
	}
}

// TestR_STE_1_RatesAllEU: Startwerte aller 27 Länder, Gültigkeit und Verlauf.
func TestR_STE_1_RatesAllEU(t *testing.T) {
	db := newShopDB(t)
	ctx := context.Background()
	if len(euCountries) != 27 {
		t.Fatalf("%d EU-Länder", len(euCountries))
	}
	for _, c := range euCountries {
		for _, cl := range []string{"standard", "reduced", "food"} {
			if _, err := TaxRate(ctx, db, c, cl, taxDay); err != nil {
				t.Errorf("%s %s: %v", c, cl, err)
			}
		}
	}
	at := func(s string) time.Time { d, _ := time.Parse("2006-01-02", s); return d }
	for _, c := range []struct {
		country, class, day string
		want                int64
	}{
		{"AT", "food", "2026-06-30", 1000},
		{"AT", "food", "2026-07-01", 490},
		{"EE", "standard", "2025-06-30", 2200},
		{"EE", "standard", "2025-07-01", 2400},
		{"FI", "food", "2025-12-31", 1400},
		{"FI", "food", "2026-01-01", 1350},
		{"RO", "standard", "2025-07-31", 1900},
		{"RO", "standard", "2025-08-01", 2100},
		{"SE", "food", "2026-04-01", 600},
		{"DE", "standard", "2026-12-08", 1900},
	} {
		if got, err := TaxRate(ctx, db, c.country, c.class, at(c.day)); err != nil || got != c.want {
			t.Errorf("%s %s %s: %d %v, want %d", c.country, c.class, c.day, got, err, c.want)
		}
	}
	// Abgelöste Sätze sind geschlossen (Nachvollziehbarkeit im Admin).
	var to string
	if err := db.QueryRow(`SELECT valid_to FROM shop_tax_rates WHERE country='EE' AND tax_class='standard' AND valid_from='2025-01-01'`).Scan(&to); err != nil || to != "2025-06-30" {
		t.Errorf("EE valid_to %q %v", to, err)
	}
}

// TestR_STE_1_RateMaintenance: neue Zeile statt Überschreiben; nur geplante Sätze löschbar.
func TestR_STE_1_RateMaintenance(t *testing.T) {
	db := newShopDB(t)
	ctx := context.Background()
	if err := addRate(ctx, db, "DE", "standard", 1600, "2021-01-01"); userMsg(err) == "" {
		t.Errorf("rückwirkend vor bestehendem Satz: %v", err)
	}
	if err := addRate(ctx, db, "DE", "standard", 2000, "2027-01-01"); err != nil {
		t.Fatal(err)
	}
	jan := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	if bp, _ := TaxRate(ctx, db, "DE", "standard", taxDay); bp != 1900 {
		t.Errorf("heute %d", bp)
	}
	if bp, _ := TaxRate(ctx, db, "DE", "standard", jan); bp != 2000 {
		t.Errorf("ab 2027 %d", bp)
	}
	var to sql.NullString
	_ = db.QueryRow(`SELECT valid_to FROM shop_tax_rates WHERE country='DE' AND tax_class='standard' AND valid_from='2021-01-01'`).Scan(&to)
	if to.String != "2026-12-31" {
		t.Errorf("Vorgänger endet %q", to.String)
	}
	if err := deleteRate(ctx, db, "DE", "standard", "2021-01-01", "2026-12-08"); userMsg(err) == "" {
		t.Errorf("geltenden Satz gelöscht: %v", err)
	}
	if err := deleteRate(ctx, db, "DE", "standard", "2027-01-01", "2026-12-08"); err != nil {
		t.Fatal(err)
	}
	_ = db.QueryRow(`SELECT valid_to FROM shop_tax_rates WHERE country='DE' AND tax_class='standard' AND valid_from='2021-01-01'`).Scan(&to)
	if to.Valid {
		t.Errorf("Vorgänger nicht wieder offen: %q", to.String)
	}
	if bp, _ := TaxRate(ctx, db, "DE", "standard", jan); bp != 1900 {
		t.Errorf("nach Löschen %d", bp)
	}
	for in, want := range map[string]int64{"20": 2000, "5,5": 550, "8.1": 810, "4,9 %": 490, "0": 0, "100": 10000} {
		if got, ok := parseRate(in); !ok || got != want {
			t.Errorf("parseRate(%q) = %d %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "-5", "100,01", "5,555", "abc", "1.000"} {
		if _, ok := parseRate(in); ok {
			t.Errorf("parseRate(%q) gültig", in)
		}
	}
}

func TestQuarterBounds(t *testing.T) {
	for _, c := range []struct {
		y, q     int
		from, to string
	}{
		{2026, 1, "2025-12-31 23:00:00", "2026-03-31 22:00:00"},
		{2026, 2, "2026-03-31 22:00:00", "2026-06-30 22:00:00"},
		{2026, 3, "2026-06-30 22:00:00", "2026-09-30 22:00:00"},
		{2026, 4, "2026-09-30 22:00:00", "2026-12-31 23:00:00"},
	} {
		if f, to := quarterBounds(c.y, c.q); f != c.from || to != c.to {
			t.Errorf("Q%d/%d: %s – %s", c.q, c.y, f, to)
		}
	}
}

// paidOrder legt eine bezahlte Bestellung mit Steuertöpfen an.
func paidOrder(t *testing.T, db *sql.DB, number, paidAt string, rates ...TaxLine) {
	t.Helper()
	insertOrder(t, db, number, "paid", 0, "")
	if paidAt != "" {
		if _, err := db.Exec(`UPDATE shop_orders SET paid_at = ? WHERE number = ?`, paidAt, number); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range rates {
		if _, err := db.Exec(`INSERT INTO shop_order_taxes (order_id, supply_country, tax_country, rate_bp, gross_cents, tax_cents)
			SELECT id, ?, ?, ?, ?, ? FROM shop_orders WHERE number = ?`, r.Supply, r.Country, r.RateBP, r.Gross, r.Tax, number); err != nil {
			t.Fatal(err)
		}
	}
}

// TestR_STE_2_OSSExport: Land × Satz × Netto × USt je Quartal, Dezimalkomma.
func TestR_STE_2_OSSExport(t *testing.T) {
	db := newShopDB(t)
	ctx := context.Background()
	de19, de7, gr24 := TaxKey{"DE", "DE", 1900}, TaxKey{"DE", "DE", 700}, TaxKey{"GR", "GR", 2400}
	paidOrder(t, db, "A", "2026-10-02 08:00:00", TaxLine{de19, 11900, 1900}, TaxLine{de7, 1070, 70})
	paidOrder(t, db, "B", "2026-11-15 10:00:00", TaxLine{de19, 123456, 19711}, TaxLine{TaxKey{"AT", "AT", 2000}, 1200, 200})
	paidOrder(t, db, "C", "2026-12-31 22:30:00", TaxLine{gr24, 12400, 2400}) // 31.12. 23:30 in Wien → Q4
	paidOrder(t, db, "D", "2026-12-31 23:00:00", TaxLine{de19, 11900, 1900}) // 1.1.2027 0:00 in Wien → Q1/2027
	paidOrder(t, db, "E", "2026-09-30 21:59:59", TaxLine{de19, 11900, 1900}) // Q3
	paidOrder(t, db, "F", "", TaxLine{de19, 11900, 1900})                    // unbezahlt
	// Ohne OSS (Steuerland AT) gehört eine Lieferung nach DE nicht in die Meldung.
	paidOrder(t, db, "G", "2026-10-05 10:00:00", TaxLine{TaxKey{"DE", "AT", 2000}, 1200, 200})

	rows, err := ossRows(ctx, db, "AT", 2026, 4)
	if err != nil {
		t.Fatal(err)
	}
	want := "Mitgliedstaat;Steuersatz;Netto;USt\r\n" +
		"DE;19,00;1137,45;216,11\r\n" + // 100,00 + 1037,45 netto
		"DE;7,00;10,00;0,70\r\n" +
		"EL;24,00;100,00;24,00\r\n"
	if got := ossCSV(rows); got != want {
		t.Errorf("CSV:\n%q\nwant\n%q", got, want)
	}

	// Schwelle: Leistungsort im EU-Ausland, netto, nach Zahlungseingang.
	net, err := crossBorderNet(ctx, db, "AT", 2026)
	// A 110,00 + B 1037,45 + C 100,00 + E 100,00 + G 10,00 = 1357,45 (D zählt zu 2027)
	if err != nil || net != 135745 {
		t.Errorf("Schwelle 2026: %d %v", net, err)
	}

	// Handler: CSV als Anhang; ungültiger Zeitraum 400.
	e := newTaxEnv(t, db)
	w := e.do("GET", "/admin/shop/taxes/oss.csv?jahr=2026&quartal=4", nil)
	if w.Code != 200 || w.Body.String() != want || !strings.Contains(w.Header().Get("Content-Disposition"), `attachment; filename="oss-2026-Q4.csv"`) ||
		!strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") {
		t.Errorf("Export: %d %v\n%s", w.Code, w.Header(), w.Body)
	}
	if w := e.do("GET", "/admin/shop/taxes/oss.csv?jahr=2026&quartal=5", nil); w.Code != 400 {
		t.Errorf("Quartal 5: %d", w.Code)
	}
}

// TestPaidAtSetOnce: Zahlungseingang bestimmt Quartal und Schwelle.
func TestPaidAtSetOnce(t *testing.T) {
	db := newShopDB(t)
	insertOrder(t, db, "P-1", "pending", 1000, "cs_1")
	s := SQLPaymentStore{DB: db}
	u := PaymentUpdate{Provider: "stripe", EventID: "evt_1", EventType: "checkout.session.completed", OrderNumber: "P-1",
		PaymentRef: "cs_1", Status: PayPaid, Amount: 1000, Currency: "eur"}
	if _, err := s.ApplyPayment(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	var paid sql.NullString
	if err := db.QueryRow(`SELECT paid_at FROM shop_orders WHERE number = 'P-1'`).Scan(&paid); err != nil || !paid.Valid {
		t.Fatalf("paid_at %v %v", paid, err)
	}
	_, _ = db.Exec(`UPDATE shop_orders SET paid_at = '2026-01-01 00:00:00' WHERE number = 'P-1'`)
	u.EventID, u.Status, u.EventType = "evt_2", PayPartiallyRefunded, "charge.refunded"
	if _, err := s.ApplyPayment(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	_ = db.QueryRow(`SELECT paid_at FROM shop_orders WHERE number = 'P-1'`).Scan(&paid)
	if paid.String != "2026-01-01 00:00:00" {
		t.Errorf("paid_at überschrieben: %s", paid.String)
	}
}

type taxEnv struct {
	t   *testing.T
	db  *sql.DB
	st  core.SettingsStore
	mux *http.ServeMux
}

func newTaxEnv(t *testing.T, db *sql.DB) *taxEnv {
	t.Helper()
	st := core.SettingsStore{DB: db}
	m := &module{}
	mods := []core.Module{&legalPages{published: true}, m}
	admin, err := core.NewAdmin(nil, st, mods)
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.CheckTemplates(); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	m.Mount(mux, core.Deps{DB: db, Settings: st, Admin: admin, Modules: mods})
	return &taxEnv{t: t, db: db, st: st, mux: mux}
}

func (e *taxEnv) do(method, path string, form url.Values) *httptest.ResponseRecorder {
	e.t.Helper()
	var r *http.Request
	if form != nil {
		r = httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		r = httptest.NewRequest(method, path, nil)
	}
	r = r.WithContext(core.WithUser(r.Context(), 1, core.RoleAdmin))
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, r)
	return w
}

func (e *taxEnv) operator(smallBusiness bool) {
	e.t.Helper()
	op, _ := json.Marshal(core.Operator{Name: "Huber GmbH", LegalForm: "gmbh", Street: "Hauptplatz 1", Zip: "8010", City: "Graz",
		Country: "AT", Phone: "+43 316 1234", Email: "office@huber.example", RegisterNo: "FN 1a", RegisterCourt: "LG Graz",
		VATID: "ATU12345678", Chamber: "WKO", Authority: "Magistrat Graz", Purpose: "Handel", ADR: "no", SmallBusiness: smallBusiness})
	if err := e.st.Set(context.Background(), core.KeyLegalOperator, string(op)); err != nil {
		e.t.Fatal(err)
	}
}

func (e *taxEnv) issues() string {
	e.t.Helper()
	m := &module{d: core.Deps{DB: e.db, Settings: e.st}}
	is, err := m.taxReadiness(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	var b strings.Builder
	for _, i := range is {
		b.WriteString(i.Text + "\n")
	}
	return b.String()
}

// TestR_STE_1_AdminAndReadiness: Seite mit Rechtshinweis (R-SYS-3), OSS-Schalter,
// Ausschluss Kleinunternehmer, fehlende Sätze und Liefergebiete außerhalb der EU sperren die Kasse.
func TestR_STE_1_AdminAndReadiness(t *testing.T) {
	db := newShopDB(t)
	e := newTaxEnv(t, db)
	ctx := context.Background()
	e.operator(false)

	b := e.do("GET", "/admin/shop/taxes?land=IT", nil).Body.String()
	for _, want := range []string{core.LegalDisclaimer, "One-Stop-Shop", "Verlauf: Italien", "22 %", "Lieferschwelle € 10.000,00",
		`name="oss" value="1" aria-describedby`, "Griechenland"} {
		if !strings.Contains(b, want) {
			t.Errorf("Steuerseite ohne %q", want)
		}
	}
	if strings.Contains(b, " checked") {
		t.Error("OSS vorausgewählt")
	}
	if got := e.issues(); got != "" {
		t.Errorf("ohne OSS bereit erwartet: %s", got)
	}

	// Satz anlegen über das Formular; Fehler zeigt das Formular erneut.
	if w := e.do("POST", "/admin/shop/taxes/rates", url.Values{"country": {"IT"}, "tax_class": {"reduced13"}, "rate": {"13"}, "valid_from": {"2026-01-01"}}); w.Code != 303 {
		t.Errorf("Satz anlegen: %d %s", w.Code, w.Body)
	}
	if w := e.do("POST", "/admin/shop/taxes/rates", url.Values{"country": {"IT"}, "tax_class": {"reduced13"}, "rate": {"10"}, "valid_from": {"2025-06-01"}}); w.Code != 400 || !strings.Contains(w.Body.String(), "nicht überschrieben") {
		t.Errorf("Überschreiben: %d", w.Code)
	}
	if w := e.do("POST", "/admin/shop/taxes/rates", url.Values{"country": {"CH"}, "tax_class": {"standard"}, "rate": {"8,1"}, "valid_from": {"2027-01-01"}}); w.Code != 400 {
		t.Errorf("CH: %d", w.Code)
	}

	// OSS an: ein aktives Produkt mit 13 % braucht den Satz in allen EU-Ländern.
	if w := e.do("POST", "/admin/shop/taxes/oss", url.Values{"oss": {"1"}}); w.Code != 303 {
		t.Fatalf("OSS: %d", w.Code)
	}
	if _, err := db.Exec(`INSERT INTO shop_products (slug, title, status, tax_class) VALUES ('wein', 'Wein', 'active', 'reduced13')`); err != nil {
		t.Fatal(err)
	}
	got := e.issues()
	if !strings.Contains(got, "Steuersatz fehlt – BE Ermäßigt (AT 13 %)") || strings.Contains(got, "IT Ermäßigt (AT 13 %)") ||
		strings.Contains(got, "AT Ermäßigt") || !strings.Contains(got, "und 19 weitere") {
		t.Errorf("fehlende Sätze: %s", got)
	}
	_, _ = db.Exec(`UPDATE shop_products SET tax_class = 'standard'`)
	if got := e.issues(); got != "" {
		t.Errorf("mit OSS bereit erwartet: %s", got)
	}

	// Liefergebiete außerhalb der EU sperren.
	_, _ = db.Exec(`INSERT INTO shop_shipping_methods (name, countries) VALUES ('Post', 'AT,DE,CH')`)
	if got := e.issues(); !strings.Contains(got, "„Post“ liefert außerhalb der EU (CH)") {
		t.Errorf("CH-Versand: %s", got)
	}
	_, _ = db.Exec(`UPDATE shop_shipping_methods SET countries = 'AT,DE'`)

	// Kleinunternehmer + OSS: Bereitschaft meldet es, OSS lässt sich nicht einschalten.
	e.operator(true)
	if got := e.issues(); !strings.Contains(got, "schließen sich aus") {
		t.Errorf("KU+OSS: %s", got)
	}
	if w := e.do("POST", "/admin/shop/taxes/oss", url.Values{"oss": {"1"}}); w.Code != 400 || !strings.Contains(w.Body.String(), "Kleinunternehmerregelung") {
		t.Errorf("OSS trotz KU: %d", w.Code)
	}
	if w := e.do("POST", "/admin/shop/taxes/oss", url.Values{}); w.Code != 303 {
		t.Errorf("OSS aus: %d", w.Code)
	}
	if v, _ := e.st.Get(ctx, core.KeyShopOSS); v != "" {
		t.Errorf("OSS noch an: %q", v)
	}
	if got := e.issues(); got != "" {
		t.Errorf("KU ohne OSS bereit erwartet: %s", got)
	}

	// Ohne AT-Normalsatz gesperrt.
	e.operator(false)
	_, _ = db.Exec(`DELETE FROM shop_tax_rates WHERE country = 'AT' AND tax_class = 'standard'`)
	if got := e.issues(); !strings.Contains(got, "AT Normalsatz") {
		t.Errorf("ohne AT-Normalsatz: %s", got)
	}
}

// Produktfeld „elektronisch erbracht“ nur für Dienstleistungen.
func TestR_STE_1_ElectronicOnlyServices(t *testing.T) {
	p := Product{Title: "Kurs", Type: TypeDigital, Status: StatusDraft, TaxClass: "standard", Electronic: true}
	if err := p.validate(); userMsg(err) == "" {
		t.Error("Download mit „elektronisch erbracht“ angenommen")
	}
	p.Type = TypeService
	if err := p.validate(); err != nil {
		t.Errorf("Dienstleistung: %v", err)
	}
}
