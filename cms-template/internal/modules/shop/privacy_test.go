package shop

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
	"golang.org/x/crypto/bcrypt"
)

// Abnahme Session 5.9: Kundendaten und DSGVO (R-DSG-2/3, R-BAR-1) und das
// Kundenkonto des Shops.

// accountsModule steht für mod_users (core.CustomerAccounts).
type accountsModule struct{ fakeModule }

func (accountsModule) CustomerAccounts() {}

func newPrivacyEnv(t *testing.T) *coEnv {
	t.Helper()
	return newCheckoutEnv(t, accountsModule{fakeModule{"users"}}).withAdmin()
}

// shippedOrder: Ware bestellt, bezahlt, versendet (→ Rechnung).
func (e *coEnv) shippedOrder(extra map[string]string) string {
	e.t.Helper()
	num := e.orderWith(extra, map[int64]string{e.bread: "2"}, consentTerms)
	e.pay(num)
	e.ship(num, "RR123456789AT")
	return num
}

func (e *coEnv) mods() []core.Module { return e.m.d.Modules }

// ---------- R-DSG-3: Auskunft ----------

func TestR_DSG_3_ExportJSON(t *testing.T) {
	e := newPrivacyEnv(t)
	num := e.shippedOrder(nil)
	other := e.orderWith(map[string]string{"email": "andere@example.at", "b_name": "Otto Fremd"}, map[int64]string{e.bread: "1"}, consentTerms)
	s := e.shopper()
	if code, _ := s.withdraw(withdrawForm("Anna Muster", num, "kunde@example.at")); code != http.StatusOK {
		t.Fatalf("Widerruf: %d", code)
	}
	ctx := context.Background()
	data, err := core.ExportPersonalData(ctx, e.db, e.mods(), "KUNDE@example.at", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(data)
	js := string(b)
	invoice := e.one(`SELECT number FROM shop_invoices WHERE kind = 'invoice'`)
	for _, want := range []string{num, "Anna Muster", "Gasse 2", invoice, "RR123456789AT", "AGB", `"widerrufe"`, `"bestellungen"`} {
		if !strings.Contains(js, want) {
			t.Errorf("Auskunft ohne %q: %s", want, js)
		}
	}
	for _, not := range []string{other, "Otto Fremd", "andere@example.at"} {
		if strings.Contains(js, not) {
			t.Errorf("Auskunft enthält fremde Daten %q", not)
		}
	}
	// Unbekannte Adresse: nur Kopf, kein Shop-Teil.
	data, err = core.ExportPersonalData(ctx, e.db, e.mods(), "niemand@example.at", time.Now())
	if err != nil || data["shop"] != nil {
		t.Errorf("unbekannte Adresse: %v %v", data, err)
	}
}

// ---------- R-DSG-3: Anonymisieren ----------

func TestR_DSG_3_Anonymize(t *testing.T) {
	e := newPrivacyEnv(t)
	ctx := context.Background()
	num := e.shippedOrder(nil)
	other := e.orderWith(map[string]string{"email": "andere@example.at", "b_name": "Otto Fremd"}, map[int64]string{e.ebook: "1"}, consentTerms, consentDigitalStart, consentDigitalLoss)
	e.pay(other)
	s := e.shopper()
	s.withdraw(withdrawForm("Anna Muster", num, "kunde@example.at"))
	e.exec(`UPDATE shop_withdrawals SET status = 'rejected'`)
	invBefore := e.one(`SELECT data_json FROM shop_invoices WHERE kind = 'invoice' AND order_id = (SELECT id FROM shop_orders WHERE number = ?)`, num)
	totalBefore := e.one(`SELECT total_cents || '/' || tax_cents FROM shop_orders WHERE number = ?`, num)
	ossBefore, err := ossRows(ctx, e.db, "AT", 2026, 4)
	if err != nil {
		t.Fatal(err)
	}
	// Kundenkonto zur Adresse
	if _, err := core.CreateInvitedUser(ctx, e.db, "kunde@example.at", core.RoleCustomer); err != nil {
		t.Fatal(err)
	}

	res, err := core.AnonymizePersonalData(ctx, e.db, e.mods(), "Kunde@Example.at", time.Now())
	if err != nil || len(res.Blockers) > 0 {
		t.Fatalf("anonymisieren: %v %v", res.Blockers, err)
	}
	if len(res.Done) == 0 || len(res.Kept) == 0 || !strings.Contains(strings.Join(res.Done, "|"), "Kundenkonto gelöscht") {
		t.Errorf("Bericht: %+v", res)
	}
	// Personenbezogenes ist weg …
	row := e.one(`SELECT customer_email || '|' || billing_json || '|' || shipping_json || '|' || COALESCE(tracking_number, '') || '|' || COALESCE(public_token, '') FROM shop_orders WHERE number = ?`, num)
	for _, not := range []string{"kunde@example.at", "Anna Muster", "Gasse 2", "RR123456789AT"} {
		if strings.Contains(row, not) {
			t.Errorf("Bestellung enthält noch %q: %s", not, row)
		}
	}
	if !strings.Contains(row, "@invalid") || !strings.Contains(row, `"country":"AT"`) {
		t.Errorf("Platzhalter/Land fehlt: %s", row)
	}
	w := e.one(`SELECT name || '|' || email || '|' || ip_hash FROM shop_withdrawals`)
	if strings.Contains(w, "Anna") || strings.Contains(w, "kunde@") {
		t.Errorf("Widerruf nicht anonymisiert: %s", w)
	}
	if n := e.one(`SELECT count(*) FROM shop_mail_outbox o JOIN shop_orders s ON s.id = o.order_id WHERE s.number = ? AND o.status != 'sent'`, num); n != "0" {
		t.Errorf("ungesendete Mails: %s", n)
	}
	if n := e.one(`SELECT count(*) FROM core_users WHERE email = 'kunde@example.at'`); n != "0" {
		t.Errorf("Kundenkonto nicht gelöscht")
	}
	// … Belege, Beträge und OSS bleiben unverändert (7 Jahre BAO).
	if got := e.one(`SELECT data_json FROM shop_invoices WHERE kind = 'invoice' AND order_id = (SELECT id FROM shop_orders WHERE number = ?)`, num); got != invBefore {
		t.Error("Rechnungs-Snapshot verändert")
	}
	if got := e.one(`SELECT total_cents || '/' || tax_cents FROM shop_orders WHERE number = ?`, num); got != totalBefore {
		t.Errorf("Beträge verändert: %s", got)
	}
	if ossAfter, _ := ossRows(ctx, e.db, "AT", 2026, 4); fmt.Sprint(ossAfter) != fmt.Sprint(ossBefore) {
		t.Error("OSS-Export verändert")
	}
	// Fremde Bestellung unberührt; Admin-Detail und Vertrags-PDF funktionieren weiter.
	if got := e.one(`SELECT customer_email FROM shop_orders WHERE number = ?`, other); got != "andere@example.at" {
		t.Errorf("fremde Bestellung verändert: %s", got)
	}
	for _, p := range []string{"/admin/shop/orders/" + num, "/admin/shop/orders/" + num + "/vertragsunterlagen.pdf"} {
		if w := e.adminDo("GET", p, core.RoleAdmin, nil, ""); w.Code != http.StatusOK {
			t.Errorf("%s nach Anonymisierung: %d", p, w.Code)
		}
	}
	// Zweiter Durchlauf: nichts mehr zu tun, kein Fehler.
	if res, err := core.AnonymizePersonalData(ctx, e.db, e.mods(), "kunde@example.at", time.Now()); err != nil || len(res.Done) != 0 {
		t.Errorf("zweiter Lauf: %+v %v", res, err)
	}
}

func TestR_DSG_3_AnonymizeBlocked(t *testing.T) {
	cases := []struct {
		name  string
		setup func(e *coEnv) string
		want  string
	}{
		{"unbezahlt", func(e *coEnv) string { return e.orderWith(nil, map[int64]string{e.bread: "1"}, consentTerms) }, "noch nicht bezahlt"},
		{"nicht versendet", func(e *coEnv) string {
			n := e.orderWith(nil, map[int64]string{e.bread: "1"}, consentTerms)
			e.pay(n)
			return n
		}, "noch nicht versendet"},
		{"Widerruf offen", func(e *coEnv) string {
			n := e.shippedOrder(nil)
			e.shopper().withdraw(withdrawForm("Anna Muster", n, "kunde@example.at"))
			return n
		}, "Widerruf W-"},
		{"Erstattung fehlgeschlagen", func(e *coEnv) string {
			n := e.shippedOrder(nil)
			e.exec(`INSERT INTO shop_refunds (order_id, status, mode, amount_cents) SELECT id, 'failed', 'stripe', 100 FROM shop_orders WHERE number = ?`, n)
			return n
		}, "Erstattung offen oder fehlgeschlagen"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newPrivacyEnv(t)
			num := c.setup(e)
			res, err := core.AnonymizePersonalData(context.Background(), e.db, e.mods(), "kunde@example.at", time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(strings.Join(res.Blockers, "|"), c.want) {
				t.Errorf("Blocker %q fehlt: %v", c.want, res.Blockers)
			}
			if got := e.one(`SELECT customer_email FROM shop_orders WHERE number = ?`, num); got != "kunde@example.at" {
				t.Errorf("trotz Sperre geändert: %s", got)
			}
		})
	}
	// Reine Download-Bestellung ist mit der Zahlung geliefert – kein Blocker.
	e := newPrivacyEnv(t)
	n := e.orderWith(nil, map[int64]string{e.ebook: "1"}, consentTerms, consentDigitalStart, consentDigitalLoss)
	e.pay(n)
	if b, _ := e.m.AnonymizeBlockers(context.Background(), "kunde@example.at"); len(b) != 0 {
		t.Errorf("Download bezahlt: %v", b)
	}
}

// ---------- R-DSG-3 / R-RE-2: Belege nach Ablauf der Frist ----------

func TestR_DSG_3_InvoiceRetention(t *testing.T) {
	e := newPrivacyEnv(t)
	ctx := context.Background()
	num := e.shippedOrder(nil)
	keep := e.shippedOrder(map[string]string{"email": "andere@example.at", "b_name": "Otto Fremd"})
	e.invoicePDF(num, kindInvoice) // PDF ablegen
	pdfPath := filepath.Join(e.m.invoicesDir(), e.one(`SELECT v.number FROM shop_invoices v JOIN shop_orders o ON o.id = v.order_id WHERE o.number = ?`, num)+".pdf")
	if _, err := os.Stat(pdfPath); err != nil {
		t.Fatal(err)
	}
	if _, err := core.AnonymizePersonalData(ctx, e.db, e.mods(), "kunde@example.at", time.Now()); err != nil {
		t.Fatal(err)
	}
	issued, _ := time.Parse(historyLayout, e.one(`SELECT issued_at FROM shop_invoices LIMIT 1`))
	lastDay := time.Date(issued.Year()+7, 12, 31, 12, 0, 0, 0, time.UTC)
	if n, err := e.m.clearExpiredRecipients(ctx, lastDay); err != nil || n != 0 {
		t.Fatalf("vor Fristende bereinigt: %d %v", n, err)
	}
	if n, err := e.m.clearExpiredRecipients(ctx, lastDay.AddDate(0, 0, 2)); err != nil || n != 1 {
		t.Fatalf("nach Fristende: %d %v", n, err)
	}
	data := e.one(`SELECT data_json FROM shop_invoices v JOIN shop_orders o ON o.id = v.order_id WHERE o.number = ?`, num)
	if strings.Contains(data, "Anna Muster") || strings.Contains(data, "Gasse 2") || !strings.Contains(data, textAnonymized) {
		t.Errorf("Empfänger nicht bereinigt: %s", data)
	}
	if _, err := os.Stat(pdfPath); !os.IsNotExist(err) {
		t.Errorf("PDF nicht gelöscht: %v", err)
	}
	// Nicht anonymisierte Bestellung bleibt unverändert.
	if got := e.one(`SELECT data_json FROM shop_invoices v JOIN shop_orders o ON o.id = v.order_id WHERE o.number = ?`, keep); !strings.Contains(got, "Otto Fremd") {
		t.Error("fremder Beleg bereinigt")
	}
	// Das PDF lässt sich aus dem bereinigten Snapshot neu erzeugen.
	if pdf := e.invoicePDF(num, kindInvoice); strings.Contains(string(pdf.text), "Anna Muster") {
		t.Error("neues PDF enthält den Empfänger")
	}
}

func TestRetentionOver(t *testing.T) {
	issued := time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC) // in Wien schon 2027
	for _, c := range []struct {
		now  time.Time
		want bool
	}{
		{time.Date(2034, 12, 31, 22, 0, 0, 0, time.UTC), false},
		{time.Date(2034, 12, 31, 23, 30, 0, 0, time.UTC), true},
	} {
		if got := retentionOver(issued, c.now); got != c.want {
			t.Errorf("%v: %v", c.now, got)
		}
	}
}

// ---------- R-DSG-2: Textbausteine ----------

func TestR_DSG_2_PrivacySnippets(t *testing.T) {
	titles := func(e *coEnv) string {
		var out []string
		for _, s := range core.CollectPrivacySnippets(context.Background(), e.mods(), "de-AT") {
			out = append(out, s.Title+"="+s.Text)
		}
		return strings.Join(out, "\n")
	}
	got := titles(newCheckoutEnv(t))
	for _, want := range []string{"Technisch notwendige Cookies", "Bestellungen im Online-Shop", "Zahlung über Stripe", "Versand", "Widerruf", "§ 132 BAO", "§ 165 Abs. 3 TKG 2021"} {
		if !strings.Contains(got, want) {
			t.Errorf("Baustein %q fehlt", want)
		}
	}
	if strings.Contains(got, "Kundenkonto=") || strings.Contains(got, "stx_konto") {
		t.Error("Kundenkonto ohne Konten")
	}
	if got := titles(newPrivacyEnv(t)); !strings.Contains(got, "Kundenkonto=") || !strings.Contains(got, "stx_konto") {
		t.Error("Kundenkonto-Baustein fehlt")
	}
}

// ---------- Kundenkonto: Bestellungen ----------

// customer meldet ein Kundenkonto an und liefert den Browser.
func (e *coEnv) customer(email string) *shopper {
	e.t.Helper()
	ctx := context.Background()
	id, err := core.CreateInvitedUser(ctx, e.db, email, core.RoleCustomer)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := core.SetCustomerPassword(ctx, e.db, id, "ein-langes-passwort", bcrypt.MinCost); err != nil {
		e.t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "localhost"
	if err := core.StartCustomerSession(ctx, w, r, e.db, id, time.Now()); err != nil {
		e.t.Fatal(err)
	}
	s := e.shopper()
	for _, c := range w.Result().Cookies() {
		s.cookies[c.Name] = c
	}
	return s
}

func TestAccountOrders(t *testing.T) {
	e := newPrivacyEnv(t)
	guest := e.shippedOrder(nil) // als Gast bestellt
	foreign := e.shippedOrder(map[string]string{"email": "andere@example.at"})
	s := e.customer("Kunde@Example.at")

	w := s.do("GET", "/konto/bestellungen", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), guest) || strings.Contains(w.Body.String(), foreign) {
		t.Fatalf("Liste: %d %s", w.Code, w.Body)
	}
	body := s.do("GET", "/konto/bestellungen/"+guest, nil).Body.String()
	inv := e.one(`SELECT v.id FROM shop_invoices v JOIN shop_orders o ON o.id = v.order_id WHERE o.number = ?`, guest)
	for _, want := range []string{"/beleg/" + inv + ".pdf", "vertragsunterlagen.pdf", core.TextWithdraw, "RR123456789AT"} {
		if !strings.Contains(body, want) {
			t.Errorf("Detail ohne %q", want)
		}
	}
	if w := s.do("GET", "/konto/bestellungen/"+guest+"/beleg/"+inv+".pdf", nil); w.Code != 200 || w.Header().Get("Content-Type") != "application/pdf" {
		t.Errorf("Beleg: %d", w.Code)
	}
	if w := s.do("GET", "/konto/bestellungen/"+guest+"/vertragsunterlagen.pdf", nil); w.Code != 200 {
		t.Errorf("Vertragsunterlagen: %d", w.Code)
	}
	// Fremde Bestellung und fremder Beleg: 404, auch über die eigene Nummer.
	finv := e.one(`SELECT v.id FROM shop_invoices v JOIN shop_orders o ON o.id = v.order_id WHERE o.number = ?`, foreign)
	for _, p := range []string{"/konto/bestellungen/" + foreign, "/konto/bestellungen/" + foreign + "/beleg/" + finv + ".pdf",
		"/konto/bestellungen/" + guest + "/beleg/" + finv + ".pdf", "/konto/bestellungen/" + foreign + "/vertragsunterlagen.pdf"} {
		if w := s.do("GET", p, nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	// Ohne Anmeldung: zur Anmeldung.
	if w := e.shopper().do("GET", "/konto/bestellungen", nil); w.Code != http.StatusSeeOther || w.Header().Get("Location") != core.PathAccountLogin {
		t.Errorf("ohne Login: %d %s", w.Code, w.Header().Get("Location"))
	}
	// Mitarbeiter-Session im Konto-Cookie zählt nicht.
	if _, err := e.db.Exec(`UPDATE core_users SET role = 'admin'`); err != nil {
		t.Fatal(err)
	}
	if w := s.do("GET", "/konto/bestellungen", nil); w.Code != http.StatusSeeOther {
		t.Errorf("Admin-Konto im Kundenbereich: %d", w.Code)
	}
}

func TestAccountRoutesOnlyWithAccounts(t *testing.T) {
	e := newCheckoutEnv(t)
	if w := e.shopper().do("GET", "/konto/bestellungen", nil); w.Code != http.StatusNotFound {
		t.Errorf("ohne Kundenkonten: %d", w.Code)
	}
}

// ---------- R-BAR-1: Barrierefreiheit der Kern-Shop-Templates ----------

var (
	reInput    = regexp.MustCompile(`<(input|select|textarea)\b[^>]*>`)
	reAttr     = func(name string) *regexp.Regexp { return regexp.MustCompile(`\b` + name + `="([^"]*)"`) }
	reID       = reAttr("id")
	reType     = reAttr("type")
	reTabindex = regexp.MustCompile(`tabindex="[1-9]`)
	reErrorP   = regexp.MustCompile(`<p class="stx-error"[^>]*>`)
)

// checkAccessibleTemplate prüft den Quelltext eines Templates: Jedes Feld hat
// ein Label (for=id oder umschließend), Fehlermeldungen sind role="alert"
// mit id und werden per aria-describedby referenziert, keine positive
// Tab-Reihenfolge.
func checkAccessibleTemplate(t *testing.T, name, src string) {
	t.Helper()
	for _, loc := range reInput.FindAllStringIndex(src, -1) {
		tag := src[loc[0]:loc[1]]
		if m := reType.FindStringSubmatch(tag); m != nil && (m[1] == "hidden" || m[1] == "submit") {
			continue
		}
		if m := reID.FindStringSubmatch(tag); m != nil && strings.Contains(src, `for="`+m[1]+`"`) {
			continue
		}
		before := src[max(0, loc[0]-40):loc[0]]
		if strings.Contains(before, "<label") && !strings.Contains(before[strings.LastIndex(before, "<label"):], "</label>") {
			continue // <label class="stx-check"><input …> Text</label>
		}
		t.Errorf("%s: Feld ohne Label: %s", name, tag)
	}
	if reTabindex.MatchString(src) {
		t.Errorf("%s: positiver tabindex", name)
	}
	for _, p := range reErrorP.FindAllString(src, -1) {
		id := reID.FindStringSubmatch(p)
		if !strings.Contains(p, `role="alert"`) || id == nil {
			t.Errorf("%s: Fehlermeldung ohne role/id: %s", name, p)
			continue
		}
		if !strings.Contains(src, `aria-describedby="`+id[1]) && !strings.Contains(src, ` `+id[1]+`"`) && !strings.Contains(src, id[1]+`{{end}}"`) {
			t.Errorf("%s: Fehlermeldung %s wird nicht referenziert", name, id[1])
		}
	}
}

func TestR_BAR_1_ShopTemplatesAccessible(t *testing.T) {
	files, err := fs.Glob(publicTemplatesFS(), "public/*.html")
	if err != nil || len(files) < 6 {
		t.Fatalf("Templates: %v %v", files, err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		checkAccessibleTemplate(t, f, string(b))
	}
	css, _ := publicAssets.ReadFile("assets/public.css")
	for _, want := range []string{":focus-visible", "min-height: 44px", `[aria-invalid="true"]`} {
		if !strings.Contains(string(css), want) {
			t.Errorf("public.css ohne %s", want)
		}
	}

	// Gerendert: Feldfehler in der Kasse markieren das Feld und verweisen auf die Meldung.
	e := newCheckoutEnv(t)
	s := e.shopper()
	s.add(e.bread, "1")
	s.do("GET", pathCheckout, nil)
	f := input(map[string]string{"b_zip": "x", "csrf": s.csrf()})
	w := s.do("POST", pathCheckout, f)
	body := w.Body.String()
	if w.Code != http.StatusBadRequest || !regexp.MustCompile(`id="b_zip" name="b_zip" aria-invalid="true" aria-describedby="checkout-error"`).MatchString(body) ||
		!strings.Contains(body, `role="alert" id="checkout-error" tabindex="-1" autofocus`) {
		t.Errorf("Feldfehler PLZ: %d %s", w.Code, body)
	}
	f = input(map[string]string{"email": "kein-mail", "csrf": s.csrf()})
	if body := s.do("POST", pathCheckout, f).Body.String(); !strings.Contains(body, `aria-describedby="email-hint checkout-error" aria-invalid="true"`) {
		t.Errorf("Feldfehler E-Mail: %s", body)
	}
}

// publicTemplatesFS: die Rückfall-Templates liegen im Paketordner.
func publicTemplatesFS() fs.FS { return os.DirFS(".") }
