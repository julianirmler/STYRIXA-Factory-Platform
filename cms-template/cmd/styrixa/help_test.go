//go:build mod_content && mod_dashboard && mod_design && mod_media && mod_seo && mod_shop && mod_themes && mod_users

package main

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/julianirmler/styrixa-cms/internal/core"
	"github.com/julianirmler/styrixa-cms/internal/modules/content"
)

// Abnahme Session L.1 (Lotse): Jede Admin-Seite hat einen Hilfe-Artikel,
// Artikel enthalten nur erlaubtes Markup und interne Links, erklärungs-
// bedürftige Felder haben einen Feldhinweis. Läuft mit allen Modulen.

// helpExempt sind GET-Routen, die keine Seite im Admin-Layout liefern – sie
// brauchen keinen eigenen Artikel (die Seite, von der aus man sie aufruft, hat einen).
var helpExempt = map[string]string{
	"/admin/content/pages/{id}/preview":                  "öffentliche Vorschau einer Seite",
	"/admin/media/api":                                   "JSON für den Bildwähler im Editor",
	"/admin/seo/pages/{id}":                              "JSON für die SEO-Felder im Editor",
	"/admin/themes/{id}/{version}/screenshot":            "Vorschaubild eines Themes",
	"/admin/themes/import/{id}/image/{seq}":              "Bild-Schritt des Content-Imports",
	"/admin/shop/orders/{number}/vertragsunterlagen.pdf": "PDF-Download",
	"/admin/shop/orders/{number}/beleg/{id}":             "PDF-Download (Rechnung, Korrektur)",
	"/admin/shop/taxes/oss.csv":                          "CSV-Download",
	"/admin/shop/products/{id}/garantielabel.svg":        "Bild des EU-Garantielabels",
}

func helpIndex(t *testing.T) *core.Help {
	t.Helper()
	mods, err := core.Modules()
	if err != nil {
		t.Fatal(err)
	}
	h := core.NewHelp(mods)
	if _, err := h.Articles(); err != nil {
		t.Fatal(err)
	}
	return h
}

func TestHelpCoversAdminRoutes(t *testing.T) {
	h := helpIndex(t)
	getRoutes := map[string]string{} // normalisierte Route → Mindestrolle
	for r, role := range routeRoles {
		if strings.HasPrefix(r, "GET ") {
			getRoutes[core.NormalizeHelpRoute(r)] = role
		}
	}
	for r := range helpExempt {
		if _, ok := getRoutes[r]; !ok {
			t.Errorf("Ausnahme %s ist keine Route mehr – aus helpExempt streichen", r)
		}
	}
	for r, role := range getRoutes {
		if _, ok := helpExempt[r]; ok {
			continue
		}
		a := h.ForPattern("GET " + r)
		if a == nil {
			t.Errorf("Admin-Seite %s hat keinen Hilfe-Artikel (routen: im Kopf eines Artikels unter internal/modules/<id>/help/ ergänzen)", r)
			continue
		}
		// Wer die Seite öffnen darf, muss auch ihre Hilfe sehen.
		if !core.RoleAtLeast(role, a.Role) {
			t.Errorf("%s: Artikel %q verlangt Rolle %s, die Seite nur %s", r, a.ID, a.Role, role)
		}
	}
	list, _ := h.Articles()
	for _, a := range list {
		for _, r := range a.Routes {
			if _, ok := getRoutes[r]; !ok {
				t.Errorf("Artikel %q nennt Route %s, die es nicht (als GET) gibt", a.ID, r)
			}
		}
	}
}

var (
	helpTag      = regexp.MustCompile(`<(/?)([a-zA-Z][a-zA-Z0-9]*)([^>]*)>`)
	helpHref     = regexp.MustCompile(`href="([^"]*)"`)
	helpUnsafe   = regexp.MustCompile(`(?i)<script|<style|<iframe|<img|javascript:|\son[a-z]+\s*=|style\s*=`)
	helpBlockTag = map[string]bool{"p": true, "h2": true, "h3": true, "ol": true, "ul": true, "li": true}
)

// Jeder Artikel geht durch den Sanitizer aus 3.1: Block-Tags (p, h2, h3, ol,
// ul, li) ohne Attribute, sonst nur Inline-Tags, die SanitizeInline
// unverändert lässt, und nur interne Links.
func TestHelpArticlesSanitized(t *testing.T) {
	list, err := helpIndex(t).Articles()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		body, err := a.Body()
		if err != nil {
			t.Fatal(err)
		}
		src := string(body)
		var inline strings.Builder
		last := 0
		for _, m := range helpTag.FindAllStringSubmatchIndex(src, -1) {
			name := strings.ToLower(src[m[4]:m[5]])
			if !helpBlockTag[name] {
				continue
			}
			if attrs := strings.TrimSpace(src[m[6]:m[7]]); attrs != "" {
				t.Errorf("%s: <%s %s> – Block-Tags ohne Attribute", a.ID, name, attrs)
			}
			inline.WriteString(src[last:m[0]])
			inline.WriteString(" ")
			last = m[1]
		}
		inline.WriteString(src[last:])
		rest := inline.String()
		clean := content.SanitizeInline(rest)
		if got, want := tagsOf(clean), tagsOf(rest); got != want {
			t.Errorf("%s: Sanitizer ändert Markup\n  Artikel:    %s\n  bereinigt:  %s", a.ID, want, got)
		}
		for _, m := range helpHref.FindAllStringSubmatch(src, -1) {
			if !strings.HasPrefix(m[1], "/") || strings.HasPrefix(m[1], "//") {
				t.Errorf("%s: externer oder ungültiger Link %q – nur Adressen ab „/“", a.ID, m[1])
			}
		}
		if m := helpUnsafe.FindString(src); m != "" {
			t.Errorf("%s: %q nicht erlaubt", a.ID, m)
		}
	}
}

// tagsOf: die Folge der Tags mit Attributen, z. B. „<strong></strong><a href="/x"></a>“.
func tagsOf(s string) string {
	var b strings.Builder
	for _, m := range helpTag.FindAllString(s, -1) {
		b.WriteString(m)
	}
	return b.String()
}

// Pflicht-Feldhinweise laut PHASE-E.md (L.1): kurzer Hinweis per
// aria-describedby, längere Erklärung als <details class="field-more">.
func TestFieldHints(t *testing.T) {
	const root = "../../internal/"
	tmpl := []struct{ file, hintID, field string }{
		{"core/admin/templates/core/legal.html", "op-regno-hint", "Firmenbuchnummer"},
		{"core/admin/templates/core/legal.html", "op-uid-hint", "UID"},
		{"core/admin/templates/core/legal.html", "op-adr-hint", "AStG"},
		{"core/admin/templates/core/legal.html", "op-small-hint", "Kleinunternehmer"},
		{"modules/media/templates/library.html", "alt-hint", "Alt-Text"},
		{"modules/shop/templates/taxes.html", "oss-hint", "OSS"},
		{"modules/shop/templates/product.html", "p-type-hint", "Download-Zustimmung"},
		{"modules/shop/templates/product.html", "p-delivery-hint", "Lieferzeit"},
		{"modules/shop/templates/product.html", "p-warranty-hint", "Garantie"},
		{"modules/shop/templates/product.html", "p-excl-hint", "Widerrufsausschluss"},
		{"modules/shop/templates/product.html", "p-tax-hint", "Steuerklasse"},
	}
	for _, tc := range tmpl {
		src, err := os.ReadFile(root + tc.file)
		if err != nil {
			t.Fatal(err)
		}
		s := string(src)
		if !strings.Contains(s, `aria-describedby="`+tc.hintID) {
			t.Errorf("%s (%s): Feld ohne aria-describedby=%q", tc.field, tc.file, tc.hintID)
		}
		i := strings.Index(s, `id="`+tc.hintID+`"`)
		if i < 0 {
			t.Errorf("%s (%s): Hinweis id=%q fehlt", tc.field, tc.file, tc.hintID)
			continue
		}
		end := strings.Index(s[i:], "</details>")
		if j := strings.Index(s[i:], `<details class="field-more">`); j < 0 || end < 0 || j > 300 {
			t.Errorf("%s (%s): keine aufklappbare Erklärung (field-more) direkt nach dem Hinweis", tc.field, tc.file)
		}
	}
	// In Skripten erzeugte Felder (Editor, SEO-Felder im Editor).
	// quotes: Anführungszeichen im Aufruf, wenn die längere Erklärung dabei ist.
	js := []struct {
		file, needle, field string
		quotes              int
	}{
		{"modules/content/static/editor-blocks.js", "fieldHint(this.a,", "Kurzantwort", 4},
		{"modules/seo/static/seo-panel.js", `field("seo-title",`, "SEO-Titel", 8},
		{"modules/seo/static/seo-panel.js", `field("seo-description",`, "SEO-Beschreibung", 8},
	}
	for _, tc := range js {
		src, err := os.ReadFile(root + tc.file)
		if err != nil {
			t.Fatal(err)
		}
		s := string(src)
		i := strings.Index(s, tc.needle)
		if i < 0 || !strings.Contains(s, `"field-more"`) || !strings.Contains(s, "aria-describedby") {
			t.Errorf("%s (%s): Feldhinweis fehlt", tc.field, tc.file)
			continue
		}
		call := s[i:min(len(s), i+800)]
		if strings.Count(call[:strings.Index(call, ");")], `"`) < tc.quotes {
			t.Errorf("%s (%s): ohne längere Erklärung", tc.field, tc.file)
		}
	}
}
