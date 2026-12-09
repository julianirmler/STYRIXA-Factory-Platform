//go:build smoke

// Smoke-Test Shop (Session 5.10): ein Shop-Durchlauf mit dem echten Binary,
// ohne Stripe – Betreiberangaben und Pflichtseiten über den Admin, Versandart
// und Vorkasse, Produkt anlegen, Bereitschaft grün; als Besucher in den
// Warenkorb, Kasse, „zahlungspflichtig bestellen“; im Admin als bezahlt
// markieren und versenden.
//
//	go test -tags "smoke mod_content mod_dashboard" -run '^TestSmokeShop$' ./cmd/styrixa
package main

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

const smokeShopTags = smokeTags + " mod_media mod_shop"

var (
	smokeCSRFRE   = regexp.MustCompile(`name="csrf" value="([^"]+)"`)
	smokeHiddenRE = regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`)
	smokeOrderRE  = regexp.MustCompile(`STX-[0-9]{4}-[0-9]+`)
)

func TestSmokeShop(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	base, dataDir := startSmokeServer(ctx, t, smokeShopTags)
	admin := newSmokeClient(t, base)
	smokeInstallLogin(t, admin, dataDir)

	// 1. Betreiberangaben (R-IMP-1) – Pflichtangaben für einen Shop.
	r := admin.form("/admin/rechtliches/betreiber", "name", "Huber GmbH", "legal_form", "gmbh", "street", "Hauptplatz 1",
		"zip", "8010", "city", "Graz", "country", "AT", "phone", "+43 316 1234", "email", "office@huber.example",
		"register_no", "FN 123456a", "register_court", "LG Graz", "vat_id", "ATU12345678", "chamber", "WKO Steiermark",
		"authority", "Magistrat Graz", "purpose", "Handel mit Waren", "adr", "no")
	if r.code != http.StatusSeeOther {
		t.Fatalf("Betreiberangaben: %d\n%s", r.code, smokeError(r.body))
	}

	// 2. Pflichtseiten aus den Vorlagen anlegen und veröffentlichen (R-SYS-1).
	for _, kind := range []string{"datenschutz", "agb", "widerrufsbelehrung", "widerrufsformular", "versand-zahlung", "barrierefreiheit"} {
		r := admin.form("/admin/rechtliches/vorlage", "kind", kind, "goods", "1", "return_costs", "customer")
		var id int64
		if _, err := fmt.Sscanf(r.location, "/admin/content/pages/%d", &id); r.code != http.StatusSeeOther || err != nil {
			t.Fatalf("Pflichtseite %s: %d %q\n%s", kind, r.code, r.location, smokeError(r.body))
		}
		if r := admin.form(fmt.Sprintf("/admin/content/pages/%d/publish", id)); r.code != http.StatusSeeOther {
			t.Fatalf("Pflichtseite %s veröffentlichen: %d\n%s", kind, r.code, smokeError(r.body))
		}
	}

	// 3. E-Mail-Versand (Pflicht für Bestellbestätigungen; hier ein Port ohne
	// Server – die Mails bleiben in der Warteschlange), Versandart, Vorkasse.
	_, smtpPort, _ := strings.Cut(freeAddr(t), ":")
	if r := admin.form("/admin/website/mail", "host", "127.0.0.1", "port", smtpPort, "from", "shop@huber.example"); r.code != http.StatusSeeOther {
		t.Fatalf("E-Mail: %d\n%s", r.code, smokeError(r.body))
	}
	r = admin.do("POST", "/admin/shop/settings/shipping", "application/x-www-form-urlencoded", url.Values{
		"name": {"Post"}, "price": {"5,90"}, "free_from": {"50,00"}, "active": {"1"}, "countries": {"AT", "DE"}}.Encode())
	if r.code != http.StatusSeeOther {
		t.Fatalf("Versandart: %d\n%s", r.code, smokeError(r.body))
	}
	r = admin.form("/admin/shop/settings/prepayment", "active", "1", "holder", "Huber GmbH",
		"iban", "AT611904300234573201", "bic", "BKAUATWW", "bank", "Testbank")
	if r.code != http.StatusSeeOther {
		t.Fatalf("Vorkasse: %d\n%s", r.code, smokeError(r.body))
	}

	// 4. Produkt mit Variante, aktiv.
	r = admin.form("/admin/shop/products", "title", "Kürbiskernöl", "product_type", "physical")
	var pid int64
	if _, err := fmt.Sscanf(r.location, "/admin/shop/products/%d", &pid); r.code != http.StatusSeeOther || err != nil {
		t.Fatalf("Produkt anlegen: %d %q\n%s", r.code, r.location, smokeError(r.body))
	}
	prod := fmt.Sprintf("/admin/shop/products/%d", pid)
	r = admin.form(prod+"/variants", "sku", "KKO-250", "name", "250 ml", "price", "12,90", "content_amount", "250",
		"content_unit", "ml", "track_stock", "1", "stock", "10")
	if r.code != http.StatusSeeOther {
		t.Fatalf("Variante: %d\n%s", r.code, smokeError(r.body))
	}
	r = admin.form(prod, "title", "Kürbiskernöl", "slug", "kuerbiskernoel", "summary", "Steirisches Kürbiskernöl g.g.A.",
		"status", "active", "tax_class", "food", "product_type", "physical", "delivery_days", "3")
	if r.code != http.StatusSeeOther {
		t.Fatalf("Produkt speichern: %d\n%s", r.code, smokeError(r.body))
	}

	// 5. Bereitschaft grün: „Rechtliches“ meldet nichts mehr.
	if r := admin.get("/admin/rechtliches"); r.code != http.StatusOK || strings.Contains(r.body, "Kasse ist gesperrt") {
		var open []string
		for _, m := range regexp.MustCompile(`<li><a href="[^"]*">([^<]+)</a></li>`).FindAllStringSubmatch(r.body, -1) {
			if !strings.Contains(m[0], "stx-nav") {
				open = append(open, html.UnescapeString(m[1]))
			}
		}
		t.Fatalf("Bereitschaft nicht grün (%d): %v", r.code, open)
	}

	// 6. Besucher: Produktseite, Warenkorb, Kasse.
	shopper := newSmokeClient(t, base)
	r = shopper.get("/shop/kuerbiskernoel")
	if r.code != http.StatusOK || !strings.Contains(r.body, "inkl. USt.") || !strings.Contains(r.body, "Lieferzeit: 3 Tage") {
		t.Fatalf("Produktseite: %d\n%s", r.code, r.body)
	}
	// Das Warenkorb-Formular braucht kein Token (Cross-Origin-Schutz genügt).
	vid := regexp.MustCompile(`name="variant" value="(\d+)"`).FindStringSubmatch(r.body)
	if vid == nil {
		t.Fatalf("Produktseite ohne Warenkorb-Formular:\n%s", r.body)
	}
	if r := shopper.form("/shop/warenkorb", "variant", vid[1], "qty", "2"); r.code != http.StatusSeeOther {
		t.Fatalf("Warenkorb: %d\n%s", r.code, r.body)
	}
	if r := shopper.get("/shop/warenkorb"); !strings.Contains(r.body, "€\u00a025,80") && !strings.Contains(r.body, "€ 25,80") {
		t.Fatalf("Warenkorb ohne € 25,80:\n%s", r.body)
	}
	r = shopper.get("/shop/kasse")
	m := smokeCSRFRE.FindStringSubmatch(r.body)
	if r.code != http.StatusOK || m == nil {
		t.Fatalf("Kasse gesperrt oder ohne Token: %d\n%s", r.code, r.body)
	}
	csrf := m[1]
	ship := regexp.MustCompile(`name="ship_method" value="(\d+)"`).FindStringSubmatch(r.body)
	if ship == nil {
		t.Fatalf("Kasse ohne Versandart:\n%s", r.body)
	}
	r = shopper.form("/shop/kasse", "csrf", csrf, "email", "kunde@example.at", "b_name", "Anna Muster", "b_street", "Gasse 2",
		"b_zip", "1010", "b_city", "Wien", "b_country", "AT", "payment", "prepayment", "ship_method", ship[1])
	if r.code != http.StatusOK || !strings.Contains(r.body, ">zahlungspflichtig bestellen</button>") {
		t.Fatalf("Übersicht: %d\n%s", r.code, r.body)
	}
	order := url.Values{}
	for _, h := range smokeHiddenRE.FindAllStringSubmatch(r.body, -1) {
		order.Set(h[1], html.UnescapeString(h[2]))
	}
	order.Set("consent_terms", "1")
	r = shopper.do("POST", "/shop/kasse/bestellen", "application/x-www-form-urlencoded", order.Encode())
	if r.code != http.StatusSeeOther || !strings.HasPrefix(r.location, "/shop/danke/") {
		t.Fatalf("Bestellen: %d %q\n%s", r.code, r.location, r.body)
	}
	r = shopper.get(r.location)
	num := smokeOrderRE.FindString(r.body)
	if r.code != http.StatusOK || num == "" || !strings.Contains(r.body, "AT61 1904 3002 3457 3201") {
		t.Fatalf("Danke-Seite: %d\n%s", r.code, r.body)
	}

	// 7. Admin: Bestellung offen, als bezahlt markieren, versenden → Rechnung.
	if r := admin.get("/admin/shop/orders"); !strings.Contains(r.body, num) {
		t.Fatalf("Bestellung %s nicht in der Liste", num)
	}
	if r := admin.form("/admin/shop/orders/" + num + "/paid"); r.code != http.StatusSeeOther {
		t.Fatalf("bezahlt: %d\n%s", r.code, smokeError(r.body))
	}
	if r := admin.form("/admin/shop/orders/"+num+"/shipped", "tracking", ""); r.code != http.StatusSeeOther {
		t.Fatalf("versendet: %d\n%s", r.code, smokeError(r.body))
	}
	if r := admin.get("/admin/shop/orders/" + num); !strings.Contains(r.body, "/beleg/") {
		t.Fatalf("Bestellung ohne Rechnung:\n%s", smokeError(r.body))
	}
}

// smokeInstallLogin installiert mit dem Code aus dem Datenordner, meldet an
// und übernimmt das CSRF-Token des Admin-Layouts.
func smokeInstallLogin(t *testing.T, c *smokeClient, dataDir string) {
	t.Helper()
	code, err := os.ReadFile(filepath.Join(dataDir, "install-code"))
	if err != nil {
		t.Fatalf("Installations-Code: %v", err)
	}
	const email, password = "smoke@example.at", "smoke-test-passwort-123"
	if r := c.form("/install", "code", strings.TrimSpace(string(code)), "title", "Smoke-Shop", "region", "de-AT",
		"email", email, "password", password, "password2", password); r.code != http.StatusOK {
		t.Fatalf("POST /install: %d\n%s", r.code, r.body)
	}
	if r := c.form("/admin/login", "email", email, "password", password); r.code != http.StatusSeeOther {
		t.Fatalf("Login: %d", r.code)
	}
	m := smokeCSRFRE.FindStringSubmatch(c.get("/admin").body)
	if m == nil {
		t.Fatal("kein CSRF-Token im Admin-Layout")
	}
	c.csrf = m[1]
}

// smokeError zieht Fehlermeldungen aus einer Admin-Seite (sonst den Anfang).
func smokeError(body string) string {
	if m := regexp.MustCompile(`(?s)role="alert"[^>]*>(.*?)</`).FindAllStringSubmatch(body, -1); m != nil {
		var out []string
		for _, x := range m {
			out = append(out, x[1])
		}
		return strings.Join(out, "\n")
	}
	if len(body) > 2000 {
		return body[:2000]
	}
	return body
}
