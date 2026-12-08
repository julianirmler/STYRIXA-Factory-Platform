package core

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// Abnahme Session 5.1: R-IMP-1…5, R-INF-4, R-SYS-1…3 (docs/shop/RECHTSRAHMEN-AT.md).

// plainModule ist ein Modul ohne Schnittstellen (themeModule liefert ein Theme).
type plainModule struct{ id string }

func (m plainModule) ID() string               { return m.id }
func (plainModule) Requires() []string         { return nil }
func (plainModule) Migrations() fs.FS          { return nil }
func (plainModule) Mount(*http.ServeMux, Deps) {}
func (plainModule) AdminNav() []NavItem        { return nil }

// legalModule ist ein Pflichtseiten-Modul im Speicher (wie Content).
type legalModule struct {
	plainModule
	pages   map[LegalKind]LegalText // RevisionID 0 = Entwurf
	created []string                // Blöcke aus CreateLegal
	own     map[string]bool         // HasPage
	err     error
}

func newLegalModule() *legalModule {
	return &legalModule{plainModule: plainModule{"content"}, pages: map[LegalKind]LegalText{}, own: map[string]bool{}}
}

func (m *legalModule) LegalPage(_ context.Context, k LegalKind) (LegalText, bool, error) {
	t, ok := m.pages[k]
	return t, ok, m.err
}
func (m *legalModule) Current(_ context.Context, k LegalKind) (LegalText, bool, error) {
	t, ok := m.pages[k]
	return t, ok && t.RevisionID != 0, m.err
}
func (m *legalModule) Revision(_ context.Context, id int64) (LegalText, bool, error) {
	for _, t := range m.pages {
		if t.RevisionID == id && id != 0 {
			return t, true, m.err
		}
	}
	return LegalText{}, false, m.err
}
func (m *legalModule) AssignLegal(_ context.Context, k LegalKind, id int64) error {
	if id == 0 {
		delete(m.pages, k)
		return nil
	}
	m.pages[k] = LegalText{Kind: k, PageID: id, Title: "Seite", Path: "/seite"}
	return nil
}
func (m *legalModule) CreateLegal(_ context.Context, k LegalKind, title, blocks string, _ int64) (int64, error) {
	m.created = append(m.created, blocks)
	m.pages[k] = LegalText{Kind: k, PageID: 77, Title: title, Path: "/" + string(k)}
	return 77, nil
}
func (m *legalModule) LegalLinks(context.Context) ([]LegalText, error) {
	var out []LegalText
	for _, t := range m.pages {
		if t.RevisionID != 0 {
			out = append(out, t)
		}
	}
	return out, m.err
}
func (m *legalModule) LegalCandidates(context.Context) ([]PageOption, error) {
	return []PageOption{{ID: 5, Title: "AGB", Path: "/agb", Published: true}}, nil
}
func (m *legalModule) HasPage(_ context.Context, p string) (bool, error) { return m.own[p], nil }

// publishAll ordnet jeder Art eine veröffentlichte Seite zu.
func (m *legalModule) publishAll() {
	for i, k := range LegalKinds {
		m.pages[k.Kind] = LegalText{Kind: k.Kind, PageID: int64(i + 1), RevisionID: int64(100 + i), Title: k.Title, Path: "/" + string(k.Kind)}
	}
}

// shopModule verkauft an Verbraucher (ShopReadiness).
type shopModule struct {
	plainModule
	issues []ReadinessIssue
}

func (m shopModule) ShopReadiness(context.Context) ([]ReadinessIssue, error) { return m.issues, nil }

func newShopModule(issues ...ReadinessIssue) shopModule {
	return shopModule{plainModule: plainModule{"shop"}, issues: issues}
}

// completeOperator erfüllt alle Pflichten eines Shops.
var completeOperator = Operator{Name: "Weingut <Huber> GmbH", LegalForm: "gmbh", Street: "Weinstraße 1", Zip: "8462", City: "Gamlitz",
	Country: "AT", Phone: "+43 3453 1234", Email: "office@weingut.example", RegisterNo: "FN 123456a",
	RegisterCourt: "Landesgericht Graz", VATID: "ATU12345678", Chamber: "WKO Steiermark", Authority: "BH Leibnitz",
	ProfessionLaw: "Gewerbeordnung: www.ris.bka.gv.at", Purpose: "Weinbau und Weinhandel", ADR: "no"}

func operatorSettings(t *testing.T, op Operator) fakeSettings {
	t.Helper()
	b, err := json.Marshal(op)
	if err != nil {
		t.Fatal(err)
	}
	return fakeSettings{KeySiteTitle: "Weingut", KeySiteRegion: "de-AT", KeyLegalOperator: string(b), KeySiteGISA: "33445566"}
}

func publicWith(t *testing.T, s Settings, mods ...Module) http.Handler {
	t.Helper()
	p, err := NewPublic(s, mods)
	if err != nil {
		t.Fatal(err)
	}
	return SecurityHeaders(muxFor(p))
}

func TestR_IMP_1_CheckOperator(t *testing.T) {
	ok := completeOperator
	for _, tc := range []struct {
		name  string
		edit  func(*Operator)
		field string // "" = gültig
	}{
		{"vollständig", func(*Operator) {}, ""},
		{"FN normalisiert", func(o *Operator) { o.RegisterNo = "fn123456A" }, ""},
		{"FN ungültig", func(o *Operator) { o.RegisterNo = "123" }, "register_no"},
		{"ZVR bei Verein frei", func(o *Operator) { o.LegalForm, o.RegisterNo = "verein", "ZVR 123456789" }, ""},
		{"Rechtsform unbekannt", func(o *Operator) { o.LegalForm = "ltd" }, "legal_form"},
		{"E-Mail ungültig", func(o *Operator) { o.Email = "Huber <h@x.at>" }, "email"},
		{"E-Mail ohne Domain", func(o *Operator) { o.Email = "h@localhost" }, "email"},
		{"UID AT kurz", func(o *Operator) { o.VATID = "ATU1234" }, "vat_id"},
		{"UID DE", func(o *Operator) { o.VATID = "DE 123456789" }, ""},
		{"Telefon Buchstaben", func(o *Operator) { o.Phone = "0316 ABC" }, "phone"},
		{"Mehrwertnummer 0900", func(o *Operator) { o.Phone = "0900 123456" }, "phone"},
		{"Mehrwertnummer +43 930", func(o *Operator) { o.Phone = "+43 930 123456" }, "phone"},
		{"Mehrwertnummer 0043939", func(o *Operator) { o.Phone = "0043 939 123456" }, "phone"},
		{"Grazer Nummer mit 0900 innen", func(o *Operator) { o.Phone = "+43 316 0900 12" }, ""},
		{"PLZ ungültig", func(o *Operator) { o.Zip = "8<1" }, "zip"},
		{"Land unbekannt", func(o *Operator) { o.Country = "US" }, "country"},
		{"Name zu lang", func(o *Operator) { o.Name = strings.Repeat("x", 201) }, "name"},
		{"Steuerzeichen", func(o *Operator) { o.City = "Graz\x00" }, "city"},
		{"AStG unbekannt", func(o *Operator) { o.ADR = "vielleicht" }, "adr"},
	} {
		in := ok
		tc.edit(&in)
		out, err := CheckOperator(in)
		var oe *OperatorError
		switch {
		case tc.field == "" && err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.field != "" && (!errors.As(err, &oe) || oe.Field != tc.field):
			t.Errorf("%s: Fehler %v, erwartet Feld %s", tc.name, err, tc.field)
		}
		if tc.name == "FN normalisiert" && out.RegisterNo != "FN 123456a" {
			t.Errorf("FN: %q", out.RegisterNo)
		}
		if tc.name == "UID DE" && out.VATID != "DE123456789" {
			t.Errorf("UID: %q", out.VATID)
		}
	}
	if gaps := OperatorGaps(ok, true); len(gaps) != 0 {
		t.Errorf("vollständig, aber Lücken: %v", gaps)
	}
	gaps := OperatorGaps(Operator{LegalForm: "gmbh"}, true)
	joined := ""
	for _, g := range gaps {
		joined += g.Text + "\n"
		if !strings.HasPrefix(g.Link, PathLegal) {
			t.Errorf("Link %q", g.Link)
		}
	}
	for _, want := range []string{"Name", "Anschrift", "E-Mail", "Telefon", "UID", "Firmenbuchnummer", "Firmenbuchgericht", "Kammer", "Aufsichtsbehörde", "Unternehmensgegenstand", "Streitbeilegung"} {
		if !strings.Contains(joined, want) {
			t.Errorf("Lücke %q fehlt:\n%s", want, joined)
		}
	}
	small := ok
	small.VATID, small.SmallBusiness = "", true
	if len(OperatorGaps(small, true)) != 0 {
		t.Error("Kleinunternehmer ohne UID gilt als unvollständig")
	}
	if len(OperatorGaps(Operator{Name: "x", LegalForm: "einzel", Street: "a", Zip: "1010", City: "Wien", Email: "a@b.at", Purpose: "x"}, false)) != 0 {
		t.Error("ohne Shop: Telefon/UID/Gewerbe dürfen fehlen")
	}
}

func TestR_IMP_1_ImprintPage(t *testing.T) {
	h := publicWith(t, operatorSettings(t, completeOperator))
	w := serve(h, get("/impressum"))
	b := w.Body.String()
	if w.Code != 200 {
		t.Fatalf("/impressum: %d", w.Code)
	}
	for _, want := range []string{"<h1>Impressum</h1>", "Weingut &lt;Huber&gt; GmbH", "GmbH", "Weinstraße 1, 8462 Gamlitz, Österreich",
		"&#43;43 3453 1234", "office@weingut.example", "FN 123456a", "Landesgericht Graz", "ATU12345678", "GISA-Zahl", "33445566",
		"WKO Steiermark", "BH Leibnitz", "Gewerbeordnung", "Weinbau und Weinhandel", "Offenlegung nach § 25 Mediengesetz",
		"Medieninhaber: Weingut &lt;Huber&gt; GmbH, Gamlitz", "<title>Impressum – Weingut</title>"} {
		if !strings.Contains(b, want) {
			t.Errorf("Impressum ohne %q", want)
		}
	}
	// Ohne Betreiberangaben: 404 statt halbleerer Seite.
	if w := serve(publicWith(t, fakeSettings{}), get("/impressum")); w.Code != 404 {
		t.Errorf("ohne Angaben: %d", w.Code)
	}
	// Eine veröffentlichte eigene Seite hat Vorrang (Nutzerentscheidung 5.1).
	var asked []string
	own := pageModule{themeModule: themeModule{id: "content"}, asked: &asked, pages: map[string]PublicPage{
		"impressum": {View: PublicView{Title: "Eigenes Impressum", Body: "<p>eigen</p>", Path: "/impressum"}}}}
	if b := serve(publicWith(t, operatorSettings(t, completeOperator), own), get("/impressum")).Body.String(); !strings.Contains(b, "<p>eigen</p>") || strings.Contains(b, "FN 123456a") {
		t.Errorf("eigene Seite nicht bevorzugt:\n%s", b)
	}
	// Theme-überschreibbar: impressum.html eines Themes.
	theme := themeModule{id: "design", files: fstest.MapFS{"impressum.html": file(`<p class="mein">{{.Data.Name}} {{.Data.VATID}}</p>`)}}
	if b := serve(publicWith(t, operatorSettings(t, completeOperator), theme), get("/impressum")).Body.String(); !strings.Contains(b, `<p class="mein">Weingut &lt;Huber&gt; GmbH ATU12345678</p>`) {
		t.Errorf("Theme-Impressum:\n%s", b)
	}
}

func TestR_IMP_2_FooterHook(t *testing.T) {
	s := operatorSettings(t, completeOperator)
	layout := themeModule{id: "design", files: fstest.MapFS{
		"layout.html": file(`<!doctype html><html><head>{{template "stx:head" .}}</head><body>{{template "content" .}}{{template "stx:foot" .}}</body></html>`)}}
	const imprint = `<a href="/impressum">Impressum</a>`
	withdraw := `>` + TextWithdraw + `</a>`
	for _, tc := range []struct {
		name string
		mods []Module
		shop bool
	}{
		{"Kern ohne Shop", nil, false},
		{"Theme ohne Shop", []Module{layout}, false},
		{"Kern mit Shop", []Module{newShopModule()}, true},
		{"Theme mit Shop", []Module{layout, newShopModule()}, true},
	} {
		h := publicWith(t, s, tc.mods...)
		for _, path := range []string{"/", "/impressum", "/gibt-es-nicht"} {
			b := serve(h, get(path)).Body.String()
			if !strings.Contains(b, imprint) {
				t.Errorf("%s %s: Impressum-Link fehlt", tc.name, path)
			}
			if strings.Contains(b, withdraw) != tc.shop {
				t.Errorf("%s %s: „%s“ vorhanden = %v, erwartet %v", tc.name, path, TextWithdraw, !tc.shop, tc.shop)
			}
			if tc.shop && !strings.Contains(b, `class="stx-withdraw" href="/vertrag-widerrufen"`) {
				t.Errorf("%s %s: Widerrufs-Link nicht hervorgehoben", tc.name, path)
			}
			// R-LBL-1 (5.3): Gewährleistungshinweis zentral, nur mit Shop.
			if strings.Contains(b, `<a class="stx-guarantee" href="`+PathGuarantee+`">`+TextGuarantee+`</a>`) != tc.shop {
				t.Errorf("%s %s: Gewährleistungs-Link vorhanden = %v, erwartet %v", tc.name, path, !tc.shop, tc.shop)
			}
		}
	}
}

func TestR_IMP_2_SiteLegalLinks(t *testing.T) {
	lp := newLegalModule()
	lp.publishAll()
	brand := v1Theme{brand: Branding{Legal: []Link{{"Datenschutz (alt)", "/datenschutz/"}, {"Cookies", "/cookies"}}}}
	brand.themeModule = themeModule{id: "design", files: fstest.MapFS{"layout.html": file(
		`<!doctype html><html><head>{{template "stx:head" .}}</head><body>{{range .Site.Legal}}[{{.Title}}|{{.URL}}]{{end}}{{template "content" .}}{{template "stx:foot" .}}</body></html>`)}}
	for _, tc := range []struct {
		name string
		mods []Module
		want string
	}{
		{"ohne Shop", []Module{lp, brand}, "[Impressum|/impressum][Datenschutzerklärung|/datenschutz][Cookies|/cookies]"},
		{"mit Shop", []Module{lp, brand, newShopModule()}, "[Impressum|/impressum][Datenschutzerklärung|/datenschutz][AGB|/agb][Widerrufsbelehrung|/widerrufsbelehrung][Muster-Widerrufsformular|/widerrufsformular][Versand &amp; Zahlung|/versand-zahlung][Barrierefreiheitserklärung|/barrierefreiheit][Cookies|/cookies]"},
	} {
		b := serve(publicWith(t, fakeSettings{}, tc.mods...), get("/gibt-es-nicht")).Body.String()
		if !strings.Contains(b, tc.want) {
			t.Errorf("%s:\n%s", tc.name, b)
		}
	}
	// Entwürfe erscheinen nicht.
	lp.pages[LegalPrivacy] = LegalText{Kind: LegalPrivacy, PageID: 1, Title: "Datenschutz", Path: "/datenschutz"}
	if b := serve(publicWith(t, fakeSettings{}, lp), get("/x")).Body.String(); strings.Contains(b, "/datenschutz") {
		t.Error("Entwurf in .Site.Legal")
	}
}

func TestR_IMP_3_OperatorFooter(t *testing.T) {
	got := OperatorFooter(completeOperator, "33445566")
	for _, want := range []string{"-- \nWeingut <Huber> GmbH\n", "Weinstraße 1, 8462 Gamlitz, Österreich", "Telefon: +43 3453 1234",
		"E-Mail: office@weingut.example", "Firmenbuch: FN 123456a, Landesgericht Graz", "UID: ATU12345678", "GISA-Zahl: 33445566"} {
		if !strings.Contains(got, want) {
			t.Errorf("Mail-Footer ohne %q:\n%s", want, got)
		}
	}
	if OperatorFooter(Operator{}, "") != "" {
		t.Error("Footer ohne Angaben")
	}
	// Rechtsform wird ergänzt, wenn sie nicht schon im Namen steht.
	op := completeOperator
	op.Name = "Weingut Huber"
	if got := OperatorFooter(op, ""); !strings.Contains(got, "-- \nWeingut Huber (GmbH)\n") {
		t.Errorf("Rechtsform fehlt:\n%s", got)
	}
}

// odrNeedles: Verweise auf die abgeschaffte OS-Plattform. Zusammengesetzt,
// damit diese Datei selbst nicht fündig wird.
var odrNeedles = []string{"ec.europa.eu" + "/consumers/odr", "ec.europa.eu" + "/odr", "webgate.ec.europa.eu" + "/odr"}

func TestR_IMP_4_NoODRLink(t *testing.T) {
	root := filepath.Join("..", "..") // cms-template
	n := 0
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); name == ".git" || name == "node_modules" || name == "dist" {
				return filepath.SkipDir
			}
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		n++
		low := strings.ToLower(string(b))
		for _, needle := range odrNeedles {
			if strings.Contains(low, needle) {
				t.Errorf("%s: Verweis auf die OS-Plattform (%s) – abgeschafft seit 20.07.2025", p, needle)
			}
		}
		return nil
	})
	if err != nil || n < 100 {
		t.Fatalf("Suche: %v, %d Dateien", err, n)
	}
	// Erzeugte Texte: Impressum, Vorlagen, Mail-Footer.
	op := completeOperator
	op.ADR = "yes"
	op.ADRBody = "Internetombudsstelle"
	texts := []string{OperatorFooter(op, "1"), serve(publicWith(t, operatorSettings(t, op)), get("/impressum")).Body.String()}
	for _, k := range LegalKinds {
		texts = append(texts, LegalTemplate(k.Kind, op, TemplateOptions{Goods: true, Digital: true, Service: true, WithdrawURL: "https://x.at/vertrag-widerrufen"}))
	}
	for _, s := range texts {
		for _, needle := range odrNeedles {
			if strings.Contains(strings.ToLower(s), needle) {
				t.Errorf("erzeugter Text mit OS-Plattform:\n%s", s)
			}
		}
	}
}

func TestR_IMP_5_ADR(t *testing.T) {
	for _, tc := range []struct {
		adr, body, complaint string
		want                 []string
	}{
		{"yes", "Internetombudsstelle", "", []string{"Alternative Streitbeilegung", "vor folgender Stelle teil: Internetombudsstelle.", "mailto:office@weingut.example"}},
		{"no", "", "beschwerde@weingut.example", []string{"Alternative Streitbeilegung", "nicht an Verfahren der alternativen Streitbeilegung", "mailto:beschwerde@weingut.example"}},
		{"", "", "", nil},
	} {
		op := completeOperator
		op.ADR, op.ADRBody, op.ComplaintEmail = tc.adr, tc.body, tc.complaint
		b := serve(publicWith(t, operatorSettings(t, op)), get("/impressum")).Body.String()
		for _, want := range tc.want {
			if !strings.Contains(b, want) {
				t.Errorf("AStG %q: %q fehlt", tc.adr, want)
			}
		}
		if tc.adr == "" && strings.Contains(b, "Streitbeilegung") {
			t.Error("AStG ohne Angabe ausgegeben")
		}
	}
	op := completeOperator
	op.ADR = ""
	if gaps := OperatorGaps(op, true); len(gaps) != 1 || !strings.Contains(gaps[0].Text, "Streitbeilegung") {
		t.Errorf("Shop ohne AStG-Angabe: %v", gaps)
	}
	op.ADR = "yes"
	if gaps := OperatorGaps(op, true); len(gaps) != 1 || !strings.Contains(gaps[0].Text, "Schlichtungsstelle") {
		t.Errorf("Teilnahme ohne Stelle: %v", gaps)
	}
	if out, _ := CheckOperator(Operator{ADR: "no", ADRBody: "x"}); out.ADRBody != "" {
		t.Error("Stelle ohne Teilnahme gespeichert")
	}
}

// blockTexts liefert die Texte aller Blöcke einer Vorlage (Listen einzeln).
func blockTexts(t *testing.T, doc string) []string {
	t.Helper()
	var d struct {
		Blocks []struct {
			Type string `json:"type"`
			Data struct {
				Text  string `json:"text"`
				Items []struct {
					Content string `json:"content"`
				} `json:"items"`
			} `json:"data"`
		} `json:"blocks"`
	}
	if err := json.Unmarshal([]byte(doc), &d); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, b := range d.Blocks {
		switch b.Type {
		case "header", "paragraph":
			out = append(out, b.Data.Text)
		case "list":
			for _, it := range b.Data.Items {
				out = append(out, it.Content)
			}
		default:
			t.Errorf("unerwarteter Blocktyp %q", b.Type)
		}
	}
	return out
}

func TestR_INF_4_WithdrawalTemplate(t *testing.T) {
	const url = "https://weingut.example/vertrag-widerrufen"
	marks := map[string]string{
		"goods":   "Wertverlust der Waren",
		"refuse":  "Wir können die Rückzahlung verweigern",
		"last":    "die letzte Ware in Besitz genommen",
		"service": "einen angemessenen Betrag zu zahlen",
		"conclu":  "des Vertragsabschlusses",
		"we":      "Wir tragen die Kosten der Rücksendung der Waren.",
		"you":     "Sie tragen die unmittelbaren Kosten der Rücksendung der Waren.",
	}
	for _, tc := range []struct {
		name string
		o    TemplateOptions
		yes  []string
		no   []string
	}{
		{"Waren", TemplateOptions{Goods: true}, []string{"goods", "refuse", "last", "we"}, []string{"service", "conclu", "you"}},
		{"Waren, Kunde zahlt", TemplateOptions{Goods: true, CustomerPaysReturn: true}, []string{"you"}, []string{"we"}},
		{"Download", TemplateOptions{Digital: true}, []string{"conclu"}, []string{"goods", "refuse", "service", "we"}},
		{"Dienstleistung", TemplateOptions{Service: true}, []string{"conclu", "service"}, []string{"goods", "refuse"}},
		{"alles", TemplateOptions{Goods: true, Digital: true, Service: true}, []string{"goods", "refuse", "last", "service", "conclu"}, nil},
	} {
		tc.o.WithdrawURL = url
		doc := WithdrawalTemplate(completeOperator, tc.o)
		all := strings.Join(blockTexts(t, doc), "\n")
		for _, k := range tc.yes {
			if !strings.Contains(all, marks[k]) {
				t.Errorf("%s: %q fehlt", tc.name, marks[k])
			}
		}
		for _, k := range tc.no {
			if strings.Contains(all, marks[k]) {
				t.Errorf("%s: %q gehört nicht hinein", tc.name, marks[k])
			}
		}
		for _, want := range []string{
			"Sie haben das Recht, binnen vierzehn Tagen ohne Angabe von Gründen diesen Vertrag zu widerrufen.",
			"Weingut &lt;Huber&gt; GmbH, Weinstraße 1, 8462 Gamlitz, Österreich, Telefon +43 3453 1234, E-Mail office@weingut.example",
			"Sie können Ihr Widerrufsrecht auch online unter <a href=\"" + url + "\">" + url + "</a>",
			"„" + TextWithdraw + "“",
			"Eingangsbestätigung mit Informationen zum Inhalt der Widerrufserklärung sowie dem Datum und der Uhrzeit ihres Eingangs.",
			"Zur Wahrung der Widerrufsfrist reicht es aus",
			"Folgen des Widerrufs",
			"in keinem Fall werden Ihnen wegen dieser Rückzahlung Entgelte berechnet.",
		} {
			if !strings.Contains(all, want) {
				t.Errorf("%s: %q fehlt", tc.name, want)
			}
		}
		if strings.Contains(all, "<Huber>") {
			t.Errorf("%s: Name nicht escaped", tc.name)
		}
	}
	form := strings.Join(blockTexts(t, WithdrawalFormTemplate(completeOperator)), "\n")
	for _, want := range []string{"(Wenn Sie den Vertrag widerrufen wollen, dann füllen Sie bitte dieses Formular aus und senden Sie es zurück)",
		"An Weingut &lt;Huber&gt; GmbH, Weinstraße 1, 8462 Gamlitz, Österreich, office@weingut.example:",
		"Hiermit widerrufe(n) ich/wir (*) den von mir/uns (*) abgeschlossenen Vertrag über den Kauf der folgenden Waren (*)/die Erbringung der folgenden Dienstleistung (*)",
		"Bestellt am (*)/erhalten am (*)", "Name des/der Verbraucher(s)", "Anschrift des/der Verbraucher(s)",
		"Unterschrift des/der Verbraucher(s) (nur bei Mitteilung auf Papier)", "Datum", "(*) Unzutreffendes streichen."} {
		if !strings.Contains(form, want) {
			t.Errorf("Muster-Widerrufsformular: %q fehlt", want)
		}
	}
	// Ohne Betreiberangaben bleiben sichtbare Platzhalter.
	if !strings.Contains(WithdrawalTemplate(Operator{}, TemplateOptions{Goods: true, WithdrawURL: url}), "[Name, Anschrift, Telefonnummer und E-Mail-Adresse]") {
		t.Error("Platzhalter fehlt")
	}
}

func TestR_SYS_1_Readiness(t *testing.T) {
	ctx := context.Background()
	lp := newLegalModule()
	if shop, issues, err := Readiness(ctx, Deps{Settings: fakeSettings{}, Modules: []Module{lp}}); shop || issues != nil || err != nil {
		t.Errorf("ohne Shop: %v %v %v", shop, issues, err)
	}
	mods := []Module{lp, newShopModule(ReadinessIssue{Text: "Shop: keine Versandart.", Link: "/admin/shop/settings"})}
	_, issues, err := Readiness(ctx, Deps{Settings: fakeSettings{}, Modules: mods})
	if err != nil {
		t.Fatal(err)
	}
	text := ""
	for _, i := range issues {
		text += i.Text + "\n"
	}
	for _, want := range []string{"Name bzw. Firma", "„AGB“ ist nicht zugeordnet", "„Widerrufsbelehrung“", "„Muster-Widerrufsformular“",
		"„Datenschutzerklärung“", "„Versand & Zahlung“", "„Barrierefreiheitserklärung“", "Shop: keine Versandart."} {
		if !strings.Contains(text, want) {
			t.Errorf("Bereitschaft ohne %q:\n%s", want, text)
		}
	}
	// Entwurf zählt nicht.
	lp.publishAll()
	lp.pages[LegalTerms] = LegalText{Kind: LegalTerms, PageID: 9}
	mods[1] = newShopModule()
	_, issues, _ = Readiness(ctx, Deps{Settings: operatorSettings(t, completeOperator), Modules: mods})
	if len(issues) != 1 || !strings.Contains(issues[0].Text, "„AGB“ ist nicht veröffentlicht") || issues[0].Link != "/admin/content/pages/9" {
		t.Errorf("Entwurf: %v", issues)
	}
	// Barrierefreiheit ist Pflicht, auch für Kleinstunternehmen (Entscheidung 03.12.2026).
	lp.publishAll()
	delete(lp.pages, LegalAccessibility)
	micro := completeOperator
	micro.MicroEnterprise = true
	if _, issues, _ = Readiness(ctx, Deps{Settings: operatorSettings(t, micro), Modules: mods}); len(issues) != 1 {
		t.Errorf("Kleinstunternehmen ohne Barrierefreiheitserklärung: %v", issues)
	}
	lp.publishAll()
	if _, issues, err = Readiness(ctx, Deps{Settings: operatorSettings(t, completeOperator), Modules: mods}); len(issues) != 0 || err != nil {
		t.Errorf("vollständig: %v %v", issues, err)
	}
	// Fehler einer Quelle → Fehler (der Shop sperrt dann die Kasse).
	lp.err = errors.New("DB weg")
	if _, _, err = Readiness(ctx, Deps{Settings: operatorSettings(t, completeOperator), Modules: mods}); err == nil {
		t.Error("Fehler verschluckt")
	}
}

func TestR_SYS_3_AdminLegal(t *testing.T) {
	lp := newLegalModule()
	e := newAuthEnv(t, lp, newShopModule())
	tok := e.login(t, reqOpt{})
	csrf := e.csrf(t, tok)
	get := func() string { return e.req("GET", PathLegal, nil, reqOpt{cookie: tok}).Body.String() }
	b := get()
	for _, want := range []string{LegalDisclaimer, "Die Kasse ist gesperrt", "Betreiberangaben", "Pflichtseiten", "Widerrufsbelehrung",
		`name="goods" value="1">`, `<a href="/admin/rechtliches" aria-current="page">`} {
		if !strings.Contains(b, want) {
			t.Errorf("Rechtliches ohne %q", want)
		}
	}
	if strings.Contains(b, " checked>") || strings.Contains(b, " checked ") {
		t.Error("vorausgewählte Option im Formular")
	}

	form := url.Values{"csrf": {csrf}, "name": {"Huber GmbH"}, "legal_form": {"gmbh"}, "country": {"AT"}, "phone": {"0900 666"}}
	w := e.req("POST", "/admin/rechtliches/betreiber", form, reqOpt{cookie: tok})
	if w.Code != 400 || !strings.Contains(w.Body.String(), "Mehrwertnummern") || !strings.Contains(w.Body.String(), `value="Huber GmbH"`) {
		t.Errorf("Mehrwertnummer: %d", w.Code)
	}
	form.Set("phone", "+43 316 1234")
	form.Set("gisa", "12a")
	if w := e.req("POST", "/admin/rechtliches/betreiber", form, reqOpt{cookie: tok}); w.Code != 400 {
		t.Errorf("GISA: %d", w.Code)
	}
	form.Set("gisa", "123456")
	if w := e.req("POST", "/admin/rechtliches/betreiber", form, reqOpt{cookie: tok}); w.Code != 303 {
		t.Fatalf("speichern: %d %s", w.Code, w.Body)
	}
	op, err := LoadOperator(context.Background(), SettingsStore{DB: e.db})
	if err != nil || op.Name != "Huber GmbH" || op.Phone != "+43 316 1234" {
		t.Errorf("gespeichert: %+v %v", op, err)
	}
	// Kleinunternehmer und OSS schließen sich aus (Session 5.4).
	_ = SettingsStore{DB: e.db}.Set(context.Background(), KeyShopOSS, "1")
	form.Set("small_business", "1")
	if w := e.req("POST", "/admin/rechtliches/betreiber", form, reqOpt{cookie: tok}); w.Code != 400 || !strings.Contains(w.Body.String(), "schließen sich aus") {
		t.Errorf("Kleinunternehmer trotz OSS: %d", w.Code)
	}
	_ = SettingsStore{DB: e.db}.Set(context.Background(), KeyShopOSS, "")
	if w := e.req("POST", "/admin/rechtliches/betreiber", form, reqOpt{cookie: tok}); w.Code != 303 {
		t.Errorf("Kleinunternehmer ohne OSS: %d", w.Code)
	}
	form.Del("small_business")
	if w := e.req("POST", "/admin/rechtliches/betreiber", form, reqOpt{cookie: tok}); w.Code != 303 {
		t.Errorf("zurücksetzen: %d", w.Code)
	}

	// Vorlage: Widerrufsbelehrung nur mit Produktart und Rücksendekosten.
	tpl := url.Values{"csrf": {csrf}, "kind": {"widerrufsbelehrung"}}
	if w := e.req("POST", "/admin/rechtliches/vorlage", tpl, reqOpt{cookie: tok}); w.Code != 400 {
		t.Errorf("ohne Produktart: %d", w.Code)
	}
	tpl.Set("goods", "1")
	if w := e.req("POST", "/admin/rechtliches/vorlage", tpl, reqOpt{cookie: tok}); w.Code != 400 {
		t.Errorf("ohne Rücksendekosten: %d", w.Code)
	}
	tpl.Set("return_costs", "customer")
	w = e.req("POST", "/admin/rechtliches/vorlage", tpl, reqOpt{cookie: tok})
	if w.Code != 303 || w.Header().Get("Location") != "/admin/content/pages/77" || len(lp.created) != 1 ||
		!strings.Contains(lp.created[0], "https://example.at/vertrag-widerrufen") || !strings.Contains(lp.created[0], "Huber GmbH") {
		t.Errorf("Vorlage: %d %s %v", w.Code, w.Header().Get("Location"), lp.created)
	}
	if w := e.req("POST", "/admin/rechtliches/vorlage", url.Values{"csrf": {csrf}, "kind": {"unbekannt"}}, reqOpt{cookie: tok}); w.Code != 400 {
		t.Errorf("unbekannte Art: %d", w.Code)
	}
	// Zuordnen und lösen
	if w := e.req("POST", "/admin/rechtliches/register", url.Values{"csrf": {csrf}, "kind": {"agb"}, "page_id": {"5"}}, reqOpt{cookie: tok}); w.Code != 303 || lp.pages[LegalTerms].PageID != 5 {
		t.Errorf("zuordnen: %d", w.Code)
	}
	if w := e.req("POST", "/admin/rechtliches/register", url.Values{"csrf": {csrf}, "kind": {"agb"}, "page_id": {"0"}}, reqOpt{cookie: tok}); w.Code != 303 {
		t.Errorf("lösen: %d", w.Code)
	} else if _, ok := lp.pages[LegalTerms]; ok {
		t.Error("Zuordnung nicht gelöst")
	}
}

// Ohne Shop: keine Shop-Pflichtseiten im Admin, Vorlagen dafür abgelehnt.
func TestAdminLegalWithoutShop(t *testing.T) {
	lp := newLegalModule()
	e := newAuthEnv(t, lp)
	tok := e.login(t, reqOpt{})
	csrf := e.csrf(t, tok)
	b := e.req("GET", PathLegal, nil, reqOpt{cookie: tok}).Body.String()
	if strings.Contains(b, "Widerrufsbelehrung") || strings.Contains(b, "Kasse") || !strings.Contains(b, "Datenschutzerklärung") {
		t.Errorf("ohne Shop:\n%s", b)
	}
	if w := e.req("POST", "/admin/rechtliches/vorlage", url.Values{"csrf": {csrf}, "kind": {"agb"}}, reqOpt{cookie: tok}); w.Code != 400 {
		t.Errorf("AGB-Vorlage ohne Shop: %d", w.Code)
	}
}

// Die Kassen-Sperre rendert über PublicRenderer im Theme-Layout.
func TestPublicRendererPage(t *testing.T) {
	p, err := NewPublic(fakeSettings{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := serve(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.Page(w, r, http.StatusServiceUnavailable, PublicView{Title: "Kasse", NoIndex: true, Body: template.HTML("<p>gesperrt</p>")})
	}), get("/shop/kasse"))
	if b := w.Body.String(); w.Code != 503 || !strings.Contains(b, "<p>gesperrt</p>") || !strings.Contains(b, `content="noindex"`) || !strings.Contains(b, `href="/impressum"`) {
		t.Errorf("%d\n%s", w.Code, b)
	}
}

func TestR_IMP_1_LegalFormOnce(t *testing.T) {
	for _, tc := range []struct{ name, form, want string }{
		{"Huber GmbH", "gmbh", ""},
		{"Huber", "gmbh", "GmbH"},
		{"Maria Huber e.U.", "eu", ""},
		{"Maria Huber", "eu", "Eingetragenes Einzelunternehmen (e.U.)"},
		{"Huber & Co", "sonstige", ""},
	} {
		if got := (Operator{Name: tc.name, LegalForm: tc.form}).Imprint("").LegalForm; got != tc.want {
			t.Errorf("%s/%s: %q, erwartet %q", tc.name, tc.form, got, tc.want)
		}
	}
}

// R-BST-9: Kundenkontakt nicht über Mehrwertnummern (§ 6b KSchG).
func TestR_BST_9_NoPremiumPhone(t *testing.T) {
	for _, tc := range []struct {
		phone   string
		premium bool
	}{
		{"0900 123456", true}, {"0930 1234", true}, {"0939 1234", true},
		{"+43 900 123456", true}, {"0043 939 1", true},
		{"+43 316 1234", false}, {"0664 1234567", false}, {"+43 316 0900 12", false}, {"+49 900 1234", false},
	} {
		if got := IsPremiumPhone(tc.phone); got != tc.premium {
			t.Errorf("IsPremiumPhone(%q) = %v", tc.phone, got)
		}
	}
}
