package shop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Abnahme Session 5.5: Warenkorb und Kasse nach § 8 FAGG (R-BST-1…9, R-INF-8,
// R-DSG-1, R-PRE-5, R-SYS-2) und Lager bei Zahlung.

type coEnv struct {
	*storeEnv
	m    *module
	lp   *legalPages
	mail *fakeMailer
	// Produkte
	wine, bread, ebook, course int64 // Varianten-IDs
}

func newCheckoutEnv(t *testing.T, extra ...core.Module) *coEnv {
	t.Helper()
	db := newShopDB(t)
	st := core.SettingsStore{DB: db}
	m := &module{}
	lp := &legalPages{published: true}
	mods := append([]core.Module{lp, m, fakeMedia{fakeModule{"media"}}}, extra...)
	public, err := core.NewPublic(st, mods)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	public.Mount(mux)
	fm := &fakeMailer{}
	m.Mount(mux, core.Deps{DB: db, Settings: st, Site: public, Modules: mods, Mail: fm, DataDir: t.TempDir()})
	e := &coEnv{storeEnv: &storeEnv{t: t, db: db, st: st, mux: mux}, m: m, lp: lp, mail: fm}
	ctx := context.Background()
	_ = st.Set(ctx, core.KeySMTPHost, "smtp.example")
	_ = st.Set(ctx, core.KeyMailFrom, "shop@huber.example")
	_ = st.Set(ctx, core.KeySiteURL, "https://huber.example")
	op, _ := json.Marshal(core.Operator{Name: "Huber GmbH", LegalForm: "gmbh", Street: "Hauptplatz 1", Zip: "8010", City: "Graz",
		Country: "AT", Phone: "+43 316 1234", Email: "office@huber.example", RegisterNo: "FN 1a", RegisterCourt: "LG Graz",
		VATID: "ATU12345678", Chamber: "WKO", Authority: "Magistrat Graz", Purpose: "Handel", ADR: "no"})
	_ = st.Set(ctx, core.KeyLegalOperator, string(op))
	pp, _ := json.Marshal(Prepayment{Active: true, Holder: "Huber GmbH", IBAN: "AT611904300234573201", BIC: "BKAUATWW"})
	_ = st.Set(ctx, core.KeyShopPrepayment, string(pp))
	e.exec(`INSERT INTO shop_shipping_methods (name, countries, price_cents, free_from_cents) VALUES ('Post', 'AT,DE', 590, 5000)`)
	e.wine = e.variant(e.prod("wein", TypePhysical, map[string]any{"min_age": 18, "delivery_days": 3}), "W1", 1490, map[string]any{"stock": 5, "track_stock": 1, "name": "0,75 l"})
	e.bread = e.variant(e.prod("brot", TypePhysical, map[string]any{"tax_class": "food"}), "B1", 520, map[string]any{"track_stock": 0})
	e.ebook = e.variant(e.prod("ebook", TypeDigital, nil), "E1", 990, nil)
	e.course = e.variant(e.prod("kurs", TypeService, nil), "K1", 5000, nil)
	return e
}

// fakeMailer merkt sich gesendete Mails; fail > 0 lässt so viele Versuche scheitern.
type fakeMailer struct {
	sent  []core.Message
	fail  int
	block bool // wartet bis zum Ende des Zeitbudgets (langsamer Upload)
}

func (f *fakeMailer) Send(ctx context.Context, to, subject, body string) error {
	return f.SendMessage(ctx, core.Message{To: to, Subject: subject, Text: body})
}

func (f *fakeMailer) SendMessage(ctx context.Context, msg core.Message) error {
	if f.block {
		<-ctx.Done()
		return fmt.Errorf("mail: DATA: %w", ctx.Err())
	}
	if f.fail > 0 {
		f.fail--
		return errors.New("550 mailbox kunde@example.at unavailable")
	}
	f.sent = append(f.sent, msg)
	return nil
}

// shopper ist ein Browser mit Cookies.
type shopper struct {
	e       *coEnv
	cookies map[string]*http.Cookie
	set     []*http.Cookie // alle je gesetzten Cookies
}

func (e *coEnv) shopper() *shopper { return &shopper{e: e, cookies: map[string]*http.Cookie{}} }

func (s *shopper) do(method, path string, form url.Values) *httptest.ResponseRecorder {
	s.e.t.Helper()
	var r *http.Request
	if form != nil {
		r = httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		r = httptest.NewRequest(method, path, nil)
	}
	r.Host = "localhost"
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	for _, c := range s.cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	s.e.mux.ServeHTTP(w, r)
	body := strings.ReplaceAll(w.Body.String(), "\u00a0", " ") // Geldbeträge mit geschütztem Leerzeichen
	w.Body.Reset()
	w.Body.WriteString(body)
	for _, c := range w.Result().Cookies() {
		s.set = append(s.set, c)
		if c.MaxAge < 0 {
			delete(s.cookies, c.Name)
		} else {
			s.cookies[c.Name] = c
		}
	}
	return w
}

func (s *shopper) add(variant int64, qty string) {
	s.e.t.Helper()
	if w := s.do("POST", pathCart, url.Values{"variant": {itoa64(variant)}, "qty": {qty}}); w.Code != http.StatusSeeOther {
		s.e.t.Fatalf("in den Warenkorb: %d %s", w.Code, w.Body)
	}
}

func (s *shopper) csrf() string {
	if c := s.cookies[core.PublicCSRFCookie]; c != nil {
		return c.Value
	}
	return ""
}

func itoa64(n int64) string { return strconv.FormatInt(n, 10) }

// input sind gültige Eingaben für Schritt 1.
func input(extra map[string]string) url.Values {
	f := url.Values{"email": {"kunde@example.at"}, "b_name": {"Anna Muster"}, "b_street": {"Gasse 2"}, "b_zip": {"1010"},
		"b_city": {"Wien"}, "b_country": {"AT"}, "payment": {"prepayment"}}
	for k, v := range extra {
		f.Set(k, v)
	}
	return f
}

// review geht durch Schritt 1 und liefert die Übersicht.
func (s *shopper) review(f url.Values) string {
	s.e.t.Helper()
	if w := s.do("GET", pathCheckout, nil); w.Code != http.StatusOK {
		s.e.t.Fatalf("Kasse: %d %s", w.Code, w.Body)
	}
	f.Set("csrf", s.csrf())
	if f.Get("ship_method") == "" {
		var id int64
		_ = s.e.db.QueryRow(`SELECT id FROM shop_shipping_methods ORDER BY id LIMIT 1`).Scan(&id)
		f.Set("ship_method", itoa64(id))
	}
	w := s.do("POST", pathCheckout, f)
	if w.Code != http.StatusOK {
		s.e.t.Fatalf("Übersicht: %d %s", w.Code, w.Body)
	}
	return w.Body.String()
}

var hiddenRE = regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`)

// orderForm baut aus der Übersicht das Bestellformular mit den Zustimmungen.
func orderForm(review string, consents ...string) url.Values {
	f := url.Values{}
	for _, m := range hiddenRE.FindAllStringSubmatch(review, -1) {
		f.Set(m[1], html.UnescapeString(m[2]))
	}
	for _, c := range consents {
		f.Set("consent_"+c, "1")
	}
	return f
}

func (s *shopper) order(review string, consents ...string) *httptest.ResponseRecorder {
	return s.do("POST", "/shop/kasse/bestellen", orderForm(review, consents...))
}

func (e *coEnv) one(q string, args ...any) string {
	e.t.Helper()
	var v sql.NullString
	if err := e.db.QueryRow(q, args...).Scan(&v); err != nil {
		e.t.Fatalf("%s: %v", q, err)
	}
	return v.String
}

// ---------- R-BST-1: Liefergebiete und Zahlungsarten zu Beginn ----------

func TestR_BST_1_CartShowsAreasAndPayments(t *testing.T) {
	e := newCheckoutEnv(t)
	s := e.shopper()
	if b := s.do("GET", pathCart, nil).Body.String(); !strings.Contains(b, "Ihr Warenkorb ist leer") || strings.Contains(b, ">Zur Kasse<") {
		t.Error("leerer Warenkorb: Hinweis fehlt oder Kassen-Link da")
	}
	s.add(e.wine, "2")
	b := s.do("GET", pathCart, nil).Body.String()
	for _, want := range []string{"Wir liefern nach:</strong> Österreich, Deutschland", "Post: € 5,90, versandkostenfrei ab € 50,00",
		"Zahlungsarten:</strong> " + labelPrepayment, textNoPaymentFees, `href="/shop/kasse">Zur Kasse</a>`, "€ 29,80"} {
		if !strings.Contains(b, want) {
			t.Errorf("Warenkorb ohne %q", want)
		}
	}
	// Auch am Beginn der Kasse.
	if b := s.do("GET", pathCheckout, nil).Body.String(); !strings.Contains(b, "Wir liefern nach:") || !strings.Contains(b, textNoPaymentFees) {
		t.Error("Kasse ohne Liefergebiete/Zahlungsarten")
	}
}

// ---------- R-BST-2/3: Zusammenfassung unmittelbar über dem Button ----------

var summaryButtonRE = regexp.MustCompile(`(?s)<section class="stx-order-summary".*?</section>\s*<button type="submit" class="stx-button stx-order-button">([^<]*)</button>`)

func TestR_BST_2_SummaryDirectlyAboveButton(t *testing.T) {
	e := newCheckoutEnv(t)
	s := e.shopper()
	s.add(e.wine, "2")
	s.add(e.bread, "1")
	b := s.review(input(nil))
	m := summaryButtonRE.FindStringSubmatch(b)
	if m == nil {
		t.Fatalf("Zusammenfassung nicht unmittelbar über dem Button:\n%s", b)
	}
	sum := m[0]
	// 29,80 + 5,20 = 35,00 < 50 → Versand 5,90 → 40,90
	for _, want := range []string{"Produkt wein – 0,75 l", "Lieferzeit: 3 Tage", "€ 29,80", "Versand (Post)", "€ 5,90", "€ 40,90",
		"Im Gesamtbetrag enthalten:", "20 % USt.", "4,9 % USt.", "Zahlungsart: " + labelPrepayment} {
		if !strings.Contains(sum, html.EscapeString(want)) && !strings.Contains(sum, want) {
			t.Errorf("Zusammenfassung ohne %q", want)
		}
	}
}

func TestR_BST_3_ButtonText(t *testing.T) {
	e := newCheckoutEnv(t)
	s := e.shopper()
	s.add(e.ebook, "1")
	b := s.review(input(nil))
	if TextOrderButton != "zahlungspflichtig bestellen" {
		t.Fatal("Konstante geändert")
	}
	m := summaryButtonRE.FindStringSubmatch(b)
	if m == nil || m[1] != "zahlungspflichtig bestellen" {
		t.Fatalf("Button-Text: %v", m)
	}
	if strings.Count(b, "stx-order-button") != 1 {
		t.Error("mehr als ein Bestellbutton")
	}
}

// ---------- R-BST-4: keine vorausgewählten Checkboxen ----------

func TestR_BST_4_NoPreselectedCheckbox(t *testing.T) {
	e := newCheckoutEnv(t)
	s := e.shopper()
	for _, v := range []int64{e.wine, e.bread, e.ebook, e.course} {
		s.add(v, "1")
	}
	step1 := s.do("GET", pathCheckout, nil).Body.String()
	review := s.review(input(nil))
	for name, b := range map[string]string{"Schritt 1": step1, "Übersicht": review} {
		if strings.Contains(b, " checked") || strings.Contains(b, "selected>Österreich") {
			t.Errorf("%s: vorausgewählt", name)
		}
	}
	if n := strings.Count(review, `type="checkbox"`); n != 6 { // AGB, 2× Download, 2× Dienstleistung, Alter
		t.Errorf("%d Checkboxen, erwartet 6", n)
	}
}

// ---------- R-BST-5: Rechnungsadresse EU-weit, Lieferung nur ins Liefergebiet ----------

func TestR_BST_5_BillingAllEU(t *testing.T) {
	e := newCheckoutEnv(t)
	s := e.shopper()
	s.add(e.wine, "1")
	b := s.do("GET", pathCheckout, nil).Body.String()
	billing := b[strings.Index(b, `id="b_country"`):]
	billing = billing[:strings.Index(billing, "</select>")]
	shipping := b[strings.Index(b, `id="s_country"`):]
	shipping = shipping[:strings.Index(shipping, "</select>")]
	if n := strings.Count(billing, "<option value=\""); n != 28 { // „Bitte wählen“ + 27
		t.Errorf("Rechnungsländer: %d", n-1)
	}
	if n := strings.Count(shipping, "<option value=\""); n != 3 {
		t.Errorf("Lieferländer: %d", n-1)
	}
	for _, bad := range []string{"nur für Kunden aus", "nur Kunden aus"} {
		if strings.Contains(strings.ToLower(b), bad) {
			t.Errorf("Geoblocking-Text %q", bad)
		}
	}
	// Rechnung Italien, Lieferung Österreich: erlaubt.
	rv := s.review(input(map[string]string{"b_country": "IT", "own_shipping": "1", "s_name": "Anna Muster", "s_street": "Gasse 2",
		"s_zip": "1010", "s_city": "Wien", "s_country": "AT"}))
	if !strings.Contains(rv, "Italien") {
		t.Error("Rechnungsland Italien fehlt in der Übersicht")
	}
	// Lieferung nach Italien: abgelehnt mit Hinweis.
	f := input(map[string]string{"b_country": "IT", "csrf": s.csrf(), "ship_method": "1"})
	w := s.do("POST", pathCheckout, f)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Wir liefern leider nicht nach Italien") {
		t.Errorf("Lieferung IT: %d", w.Code)
	}
	// Download mit Rechnungsland Italien: ohne Liefergebiet möglich.
	s2 := e.shopper()
	s2.add(e.ebook, "1")
	if b := s2.review(input(map[string]string{"b_country": "IT"})); !strings.Contains(b, TextOrderButton) {
		t.Error("Download nach Italien nicht bestellbar")
	}
}

// ---------- Zustimmungen: R-INF-8, R-BST-6/7/8 ----------

func TestR_INF_8_TermsRequired(t *testing.T) {
	e := newCheckoutEnv(t)
	s := e.shopper()
	s.add(e.bread, "1")
	rv := s.review(input(nil))
	if !strings.Contains(rv, textConsentTermsBefore+`<a href="/agb">`+textConsentTermsLink+`</a>`+textConsentTermsAfter) {
		t.Errorf("AGB-Checkbox mit Link fehlt")
	}
	w := s.order(rv)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Allgemeinen Geschäftsbedingungen akzeptieren") {
		t.Fatalf("ohne AGB: %d", w.Code)
	}
	if n := e.one(`SELECT COUNT(*) FROM shop_orders`); n != "0" {
		t.Error("Bestellung trotz fehlender Zustimmung")
	}
	if w := s.order(rv, consentTerms); w.Code != http.StatusSeeOther {
		t.Fatalf("mit AGB: %d %s", w.Code, w.Body)
	}
	if txt := e.one(`SELECT text FROM shop_order_consents WHERE kind = 'terms'`); txt != textConsentTermsBefore+textConsentTermsLink+textConsentTermsAfter {
		t.Errorf("gespeicherter Wortlaut: %q", txt)
	}
	at := e.one(`SELECT given_at FROM shop_order_consents WHERE kind = 'terms'`)
	if _, err := time.Parse(time.RFC3339, at); err != nil {
		t.Errorf("Zeitstempel %q", at)
	}
}

func TestR_BST_6_DownloadConsents(t *testing.T) {
	e := newCheckoutEnv(t)
	s := e.shopper()
	s.add(e.ebook, "1")
	rv := s.review(input(nil))
	for _, want := range []string{textDigitalStart, textDigitalLossAck} {
		if !strings.Contains(rv, want) {
			t.Errorf("Download-Erklärung fehlt: %q", want)
		}
	}
	if w := s.order(rv, consentTerms, consentDigitalStart); w.Code != http.StatusBadRequest {
		t.Errorf("nur eine Download-Erklärung: %d", w.Code)
	}
	if w := s.order(rv, consentTerms, consentDigitalStart, consentDigitalLoss); w.Code != http.StatusSeeOther {
		t.Fatalf("Download: %d %s", w.Code, w.Body)
	}
	if n := e.one(`SELECT COUNT(*) FROM shop_order_consents WHERE kind IN ('digital_start','digital_loss')`); n != "2" {
		t.Errorf("Download-Zustimmungen gespeichert: %s", n)
	}
	// Ware ohne Download: keine Download-Checkboxen.
	s2 := e.shopper()
	s2.add(e.bread, "1")
	if strings.Contains(s2.review(input(nil)), textDigitalStart) {
		t.Error("Download-Erklärung bei Ware")
	}
}

func TestR_BST_7_ServiceConsents(t *testing.T) {
	e := newCheckoutEnv(t)
	s := e.shopper()
	s.add(e.course, "1")
	rv := s.review(input(nil))
	for _, want := range []string{textServiceStart, textServiceAck, textServiceLater} {
		if !strings.Contains(rv, want) {
			t.Errorf("Dienstleistung ohne %q", want)
		}
	}
	if strings.Contains(rv, `name="consent_service_start" value="1" required`) {
		t.Error("Dienstleistungs-Verlangen ist Pflicht – soll freiwillig sein")
	}
	if w := s.order(rv, consentTerms, consentServiceStart); w.Code != http.StatusBadRequest {
		t.Errorf("nur eine Erklärung: %d", w.Code)
	}
	if w := s.order(rv, consentTerms); w.Code != http.StatusSeeOther {
		t.Fatalf("ohne Erklärungen: %d", w.Code)
	}
	if v := e.one(`SELECT service_early FROM shop_orders ORDER BY id DESC LIMIT 1`); v != "0" {
		t.Error("Beginn vor Fristende ohne Erklärung")
	}
	s.add(e.course, "1")
	rv = s.review(input(nil))
	if w := s.order(rv, consentTerms, consentServiceStart, consentServiceAck); w.Code != http.StatusSeeOther {
		t.Fatalf("mit Erklärungen: %d", w.Code)
	}
	if v := e.one(`SELECT service_early FROM shop_orders ORDER BY id DESC LIMIT 1`); v != "1" {
		t.Error("Beginn vor Fristende nicht gespeichert")
	}
}

func TestR_BST_8_AgeConfirmation(t *testing.T) {
	e := newCheckoutEnv(t)
	s := e.shopper()
	s.add(e.wine, "1")
	rv := s.review(input(nil))
	if !strings.Contains(rv, "Ich bestätige, dass ich mindestens 18 Jahre alt bin.") {
		t.Fatal("Altersbestätigung 18 fehlt")
	}
	if w := s.order(rv, consentTerms); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Alter bestätigen") {
		t.Errorf("ohne Alter: %d", w.Code)
	}
	if w := s.order(rv, consentTerms, consentAge); w.Code != http.StatusSeeOther {
		t.Fatalf("mit Alter: %d", w.Code)
	}
	if v := e.one(`SELECT min_age FROM shop_orders`); v != "18" {
		t.Errorf("min_age %s", v)
	}
	s2 := e.shopper()
	s2.add(e.bread, "1")
	if strings.Contains(s2.review(input(nil)), "Jahre alt") {
		t.Error("Altersbestätigung ohne Altersgrenze")
	}
}

// ---------- R-PRE-5: keine Zahlungsgebühren ----------

func TestR_PRE_5_NoPaymentSurcharge(t *testing.T) {
	e := newCheckoutEnv(t)
	ctx := context.Background()
	_ = e.st.Set(ctx, core.KeyStripeSecretKey, "sk_test_x")
	_ = e.st.Set(ctx, core.KeyStripeWebhookSecret, "whsec_x")
	items := []cartItem{{e.wine, 1}, {e.ebook, 1}}
	in := parseCheckoutInput(input(map[string]string{"ship_method": "1"}))
	var totals []Cents
	for _, p := range []string{"stripe", "prepayment"} {
		in.Payment = p
		q, err := e.m.buildQuote(ctx, items, in, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		totals = append(totals, q.Totals.Total)
	}
	if totals[0] != totals[1] || totals[0] != 1490+990+590 {
		t.Errorf("Gesamtbeträge je Zahlungsart: %v", totals)
	}
}

// ---------- R-DSG-1: nur technisch notwendige Cookies ----------

func TestR_DSG_1_OnlyNecessaryCookies(t *testing.T) {
	e := newCheckoutEnv(t)
	s := e.shopper()
	for _, p := range []string{"/shop", "/shop/wein", pathCart} {
		s.do("GET", p, nil)
	}
	if len(s.set) != 0 {
		t.Fatalf("Cookies beim Ansehen: %v", s.set)
	}
	s.add(e.wine, "1")
	s.do("GET", pathCart, nil)
	names := map[string]bool{}
	for _, c := range s.set {
		names[c.Name] = true
		if !c.HttpOnly || c.SameSite == http.SameSiteNoneMode || c.SameSite == http.SameSiteDefaultMode {
			t.Errorf("Cookie %s: HttpOnly/SameSite fehlt", c.Name)
		}
	}
	if len(names) != 2 || !names[cartCookie] || !names[core.PublicCSRFCookie] {
		t.Errorf("Cookies: %v", names)
	}
	if c := s.cookies[cartCookie]; c.Value != itoa64(e.wine)+":1" || c.Path != "/shop" {
		t.Errorf("Warenkorb-Cookie: %+v", c)
	}
}

// ---------- R-SYS-2: Snapshot der Bestellung ----------

func TestR_SYS_2_OrderSnapshot(t *testing.T) {
	e := newCheckoutEnv(t)
	s := e.shopper()
	s.add(e.wine, "2")
	s.add(e.ebook, "1")
	rv := s.review(input(map[string]string{"b_country": "DE", "own_shipping": "1", "s_name": "A", "s_street": "S 1",
		"s_zip": "10115", "s_city": "Berlin", "s_country": "DE"}))
	w := s.order(rv, consentTerms, consentDigitalStart, consentDigitalLoss, consentAge)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), pathThanks) {
		t.Fatalf("Bestellung: %d %s", w.Code, w.Header().Get("Location"))
	}
	if _, ok := s.cookies[cartCookie]; ok {
		t.Error("Warenkorb nach der Bestellung nicht geleert")
	}
	// Später ändern sich Preis, Titel und Rechtstext.
	e.exec(`UPDATE shop_variants SET price_cents = 9999 WHERE id = ?`, e.wine)
	e.exec(`UPDATE shop_products SET title = 'Neu' WHERE slug = 'wein'`)
	e.lp.published = true
	var title string
	var price, qty int64
	_ = e.db.QueryRow(`SELECT title, unit_price_cents, qty FROM shop_order_items WHERE sku = 'W1'`).Scan(&title, &price, &qty)
	if title != "Produkt wein" || price != 1490 || qty != 2 {
		t.Errorf("Position verändert: %s %d %d", title, price, qty)
	}
	if n := e.one(`SELECT COUNT(*) FROM shop_order_legal WHERE revision_id = 1`); n != "4" {
		t.Errorf("Rechtstext-Fassungen: %s", n)
	}
	// Steuertöpfe: ohne OSS AT-Satz, Leistungsort DE; Summe = Gesamt.
	if sum, total := e.one(`SELECT SUM(gross_cents) FROM shop_order_taxes`), e.one(`SELECT total_cents FROM shop_orders`); sum != total || total != "4560" {
		t.Errorf("Töpfe %s, Gesamt %s – erwartet 29,80 + 9,90 + 5,90 Versand = 45,60", sum, total)
	}
	if n := e.one(`SELECT number FROM shop_orders`); !regexp.MustCompile(`^STX-\d{4}-\d{6}$`).MatchString(n) {
		t.Errorf("Bestellnummer %s", n)
	}
	// Danke-Seite: Vorkasse mit Bankdaten, ohne Adressdaten.
	b := s.do("GET", w.Header().Get("Location"), nil).Body.String()
	for _, want := range []string{"AT61 1904 3002 3457 3201", "Verwendungszweck", e.one(`SELECT number FROM shop_orders`)} {
		if !strings.Contains(b, want) {
			t.Errorf("Danke-Seite ohne %q", want)
		}
	}
	if strings.Contains(b, "Berlin") || strings.Contains(b, "kunde@example.at") {
		t.Error("Danke-Seite zeigt Personendaten")
	}
	if w := s.do("GET", pathThanks+strings.Repeat("0", 32), nil); w.Code != http.StatusNotFound {
		t.Errorf("fremdes Token: %d", w.Code)
	}
}

// ---------- Preisänderung zwischen Übersicht und Button ----------

func TestCheckoutPriceChanged(t *testing.T) {
	e := newCheckoutEnv(t)
	s := e.shopper()
	s.add(e.bread, "1")
	rv := s.review(input(nil))
	e.exec(`UPDATE shop_variants SET price_cents = 600 WHERE id = ?`, e.bread)
	w := s.order(rv, consentTerms)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "haben sich geändert") || !strings.Contains(w.Body.String(), "€ 11,90") {
		t.Fatalf("Preisänderung: %d", w.Code)
	}
	if n := e.one(`SELECT COUNT(*) FROM shop_orders`); n != "0" {
		t.Error("Bestellung zu altem Preis")
	}
}

// ---------- Sicherheit ----------

func TestCheckoutCSRFAndOrigin(t *testing.T) {
	e := newCheckoutEnv(t)
	s := e.shopper()
	s.add(e.bread, "1")
	s.do("GET", pathCheckout, nil)
	f := input(map[string]string{"csrf": "falsch" + strings.Repeat("0", 26)})
	if w := s.do("POST", pathCheckout, f); w.Code != http.StatusForbidden {
		t.Errorf("falsches Token: %d", w.Code)
	}
	r := httptest.NewRequest("POST", pathCart, strings.NewReader("variant=1"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("fremde Seite: %d", w.Code)
	}
}

func TestCheckoutLockedEverywhere(t *testing.T) {
	e := newCheckoutEnv(t)
	e.lp.published = false
	s := e.shopper()
	s.add(e.bread, "1")
	for _, p := range []string{pathCheckout, "/shop/kasse/bestellen", "/shop/kasse/aendern"} {
		method := "POST"
		if p == pathCheckout {
			if w := s.do("GET", p, nil); w.Code != http.StatusServiceUnavailable {
				t.Errorf("GET %s: %d", p, w.Code)
			}
		}
		if w := s.do(method, p, url.Values{"csrf": {s.csrf()}}); w.Code != http.StatusServiceUnavailable {
			t.Errorf("POST %s: %d", p, w.Code)
		}
	}
}

// ---------- Lager bei Zahlung ----------

func TestStockAtPayment(t *testing.T) {
	e := newCheckoutEnv(t)
	ctx := context.Background()
	place := func(qty string) string {
		s := e.shopper()
		s.add(e.wine, qty)
		rv := s.review(input(nil))
		if w := s.order(rv, consentTerms, consentAge); w.Code != http.StatusSeeOther {
			t.Fatalf("Bestellung: %d %s", w.Code, w.Body)
		}
		return e.one(`SELECT number FROM shop_orders ORDER BY id DESC LIMIT 1`)
	}
	stock := func() string { return e.one(`SELECT stock FROM shop_variants WHERE id = ?`, e.wine) }
	a := place("4")
	b := place("3")
	if stock() != "5" {
		t.Fatalf("Lager beim Bestellen verändert: %s", stock())
	}
	store := SQLPaymentStore{DB: e.db}
	pay := func(num, evt string) {
		var c int64
		_ = e.db.QueryRow(`SELECT total_cents FROM shop_orders WHERE number = ?`, num).Scan(&c)
		if _, err := store.ApplyPayment(ctx, PaymentUpdate{Provider: "stripe", EventID: evt, EventType: "checkout.session.completed",
			OrderNumber: num, Status: PayPaid, Amount: Cents(c), Currency: "eur"}); err != nil {
			t.Fatal(err)
		}
	}
	pay(a, "evt_a")
	pay(a, "evt_a") // doppelt zugestellt
	if stock() != "1" {
		t.Errorf("Lager nach Zahlung: %s", stock())
	}
	pay(b, "evt_b") // 3 bestellt, nur 1 da → Überverkauf
	if stock() != "0" || e.one(`SELECT oversold FROM shop_orders WHERE number = ?`, b) != "1" ||
		e.one(`SELECT oversold FROM shop_orders WHERE number = ?`, a) != "0" {
		t.Errorf("Überverkauf: Lager %s", stock())
	}
	if !strings.Contains(e.one(`SELECT data FROM shop_order_events WHERE kind = 'stock'`), "W1 (bestellt 3, Bestand 1)") {
		t.Error("Überverkauf ohne Ereignis")
	}
}

// ---------- Stripe: Weiterleitung, Fehler ----------

func TestCheckoutStripe(t *testing.T) {
	e := newCheckoutEnv(t)
	ctx := context.Background()
	_ = e.st.Set(ctx, core.KeyStripeSecretKey, "sk_test_x")
	_ = e.st.Set(ctx, core.KeyStripeWebhookSecret, "whsec_x")
	_ = e.st.Set(ctx, core.KeySiteURL, "https://shop.example")
	fail := false
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error","message":"x"}}`))
			return
		}
		_ = r.ParseForm()
		got = r.PostForm
		_, _ = w.Write([]byte(`{"id":"cs_test_1","url":"https://checkout.stripe.com/c/pay/cs_test_1"}`))
	}))
	defer srv.Close()
	e.m.stripeBase = srv.URL

	s := e.shopper()
	s.add(e.bread, "1")
	rv := s.review(input(map[string]string{"payment": "stripe"}))
	w := s.order(rv, consentTerms)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "https://checkout.stripe.com/c/pay/cs_test_1" {
		t.Fatalf("Stripe: %d %s", w.Code, w.Header().Get("Location"))
	}
	tok := e.one(`SELECT public_token FROM shop_orders`)
	if got.Get("success_url") != "https://shop.example/shop/danke/"+tok || got.Get("line_items[0][price_data][unit_amount]") != "1110" {
		t.Errorf("Stripe-Anfrage: %v", got)
	}
	if e.one(`SELECT payment_ref FROM shop_orders`) != "cs_test_1" || e.one(`SELECT status FROM shop_orders`) != "pending" {
		t.Error("Zahlungsreferenz/Status")
	}
	if b := s.do("GET", pathThanks+tok, nil).Body.String(); !strings.Contains(b, "Ihre Zahlung wird geprüft") {
		t.Error("Danke-Seite ohne „Zahlung wird geprüft“")
	}
	if csp := s.do("GET", pathCart, nil).Header().Get("Content-Security-Policy"); !strings.Contains(csp, "form-action 'self' https://checkout.stripe.com") {
		t.Errorf("CSP: %s", csp)
	}

	// Stripe nicht erreichbar: Bestellung storniert, Warenkorb bleibt.
	fail = true
	s.add(e.bread, "1")
	rv = s.review(input(map[string]string{"payment": "stripe"}))
	w = s.order(rv, consentTerms)
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "nicht ausgeführt") {
		t.Errorf("Stripe-Fehler: %d", w.Code)
	}
	if e.one(`SELECT status FROM shop_orders ORDER BY id DESC LIMIT 1`) != "cancelled" || s.cookies[cartCookie] == nil {
		t.Error("nach Stripe-Fehler nicht storniert oder Warenkorb weg")
	}
}

// ---------- Warenkorb ----------

func TestCartCookie(t *testing.T) {
	got := parseCart("3:2,x:1,4:0,3:200,5:1")
	if formatCart(got) != "3:99,5:1" {
		t.Errorf("parseCart: %s", formatCart(got))
	}
	e := newCheckoutEnv(t)
	s := e.shopper()
	s.add(e.wine, "2")
	s.add(e.bread, "1")
	s.do("GET", pathCart, nil)
	w := s.do("POST", pathCartUpdate, url.Values{"csrf": {s.csrf()}, "qty_" + itoa64(e.wine): {"0"}, "qty_" + itoa64(e.bread): {"3"}})
	if w.Code != http.StatusSeeOther || s.cookies[cartCookie].Value != itoa64(e.bread)+":3" {
		t.Errorf("ändern: %d %v", w.Code, s.cookies[cartCookie])
	}
	// Inaktiver Artikel fällt heraus.
	e.exec(`UPDATE shop_products SET status = 'archived' WHERE slug = 'brot'`)
	if b := s.do("GET", pathCart, nil).Body.String(); !strings.Contains(b, "nicht mehr erhältlich") {
		t.Error("Hinweis auf entfernten Artikel fehlt")
	}
	if _, ok := s.cookies[cartCookie]; ok {
		t.Error("leerer Warenkorb behält Cookie")
	}
	if w := s.do("POST", pathCart, url.Values{"variant": {itoa64(e.bread)}}); w.Code != http.StatusNotFound {
		t.Errorf("inaktiver Artikel hinzugefügt: %d", w.Code)
	}
	// Produktseite: Formular „In den Warenkorb“.
	if b := s.do("GET", "/shop/wein", nil).Body.String(); !strings.Contains(b, `action="/shop/warenkorb"`) || !strings.Contains(b, "In den Warenkorb") {
		t.Error("Produktseite ohne Warenkorb-Formular")
	}
}
