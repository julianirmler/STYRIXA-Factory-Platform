package seo

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

func (p *pages) StructuredData(_ context.Context, path string) (core.PageData, bool, error) {
	f, ok := p.find(path)
	if !ok {
		return core.PageData{}, false, nil
	}
	return core.PageData{Meta: core.Meta{ID: f.id, Title: f.title, Description: f.summary,
		CreatedAt: time.Unix(f.createdAt, 0), UpdatedAt: time.Unix(1790000000, 0)},
		Home: path == "/", FAQ: p.faq[f.id]}, true, nil
}

func TestCheckOrg(t *testing.T) {
	o, err := checkOrg(orgData{Name: "  Tischlerei \n Muster ", Country: " at ", Phone: "+43  316 123456",
		Hours: []string{"Mo-Fr  08:00-17:00\r", "", "Sa,So 09:00-12:00"}})
	if err != nil || o.Type != "Organization" || o.Name != "Tischlerei Muster" || o.Country != "AT" ||
		o.Phone != "+43 316 123456" || strings.Join(o.Hours, "|") != "Mo-Fr 08:00-17:00|Sa,So 09:00-12:00" {
		t.Errorf("Normalisierung: %+v %v", o, err)
	}
	many := make([]string, 15)
	for i := range many {
		many[i] = "Mo 08:00-09:00"
	}
	for _, tc := range []struct {
		o  orgData
		ok bool
	}{
		{orgData{}, true},
		{orgData{Type: "LocalBusiness", Postal: "8010", City: "Graz", Phone: "0316/12 34-5"}, true},
		{orgData{Type: "Person"}, false},
		{orgData{Type: "<script>"}, false},
		{orgData{Name: strings.Repeat("ä", 121)}, false},
		{orgData{Name: "a\x00b"}, false},
		{orgData{City: strings.Repeat("x", 81)}, false},
		{orgData{Postal: "80"}, false},
		{orgData{Postal: "8010<"}, false},
		{orgData{Country: "AUT"}, false},
		{orgData{Country: "Ö1"}, false},
		{orgData{Phone: "123"}, false},
		{orgData{Phone: "+43 316 +1234"}, false},
		{orgData{Phone: "43+316 1234"}, false},
		{orgData{Phone: "tel:+43 316"}, false},
		{orgData{Phone: "+ ( ) / -"}, false},
		{orgData{Hours: []string{"Mo-Fr 8:00-17:00"}}, false},
		{orgData{Hours: []string{"Mon-Fri 08:00-17:00"}}, false},
		{orgData{Hours: []string{"Mo-Mo 08:00-17:00"}}, false},
		{orgData{Hours: []string{"Mo 08:00-25:00"}}, false},
		{orgData{Hours: []string{"Mo 08:60-17:00"}}, false},
		{orgData{Hours: []string{"Mo 00:00-24:00"}}, true},
		{orgData{Hours: []string{"Mo 08:00-17:00 <b>"}}, false},
		{orgData{Hours: []string{"08:00-17:00"}}, false},
		{orgData{Hours: many}, false},
		{orgData{Hours: many[:14]}, true},
	} {
		if _, err := checkOrg(tc.o); (err == nil) != tc.ok {
			t.Errorf("checkOrg(%+v): %v", tc.o, err)
		}
	}
}

func TestSchemaHours(t *testing.T) {
	for in, want := range map[string]string{
		"Mo-Fr 08:00-17:00":    "Mo-Fr 08:00-17:00",
		"Di,Do 10:00-18:30":    "Tu,Th 10:00-18:30",
		"Mi-So,Mo 09:00-12:00": "We-Su,Mo 09:00-12:00",
		"Sa 09:00-12:00":       "Sa 09:00-12:00",
	} {
		if got, ok := schemaHours(in); !ok || got != want {
			t.Errorf("schemaHours(%q) = %q %v", in, got, ok)
		}
	}
}

// ldGraph holt das einzige JSON-LD aus dem <head> und prüft, dass es gültiges
// JSON ist; nil = keins vorhanden.
func ldGraph(t *testing.T, body string) []map[string]any {
	t.Helper()
	const open = `<script type="application/ld+json">`
	if n := strings.Count(body, open); n == 0 {
		return nil
	} else if n > 1 {
		t.Fatalf("%d JSON-LD-Blöcke", n)
	}
	i := strings.Index(body, open) + len(open)
	j := strings.Index(body[i:], "</script>")
	if j < 0 || i > strings.Index(body, "</head>") {
		t.Fatalf("JSON-LD nicht im <head>\n%s", body)
	}
	var doc struct {
		Context string           `json:"@context"`
		Graph   []map[string]any `json:"@graph"`
	}
	if err := json.Unmarshal([]byte(body[i:i+j]), &doc); err != nil {
		t.Fatalf("kein gültiges JSON: %v\n%s", err, body[i:i+j])
	}
	if doc.Context != "https://schema.org" || len(doc.Graph) == 0 {
		t.Fatalf("Rahmen: %+v", doc)
	}
	return doc.Graph
}

func byType(g []map[string]any, typ string) map[string]any {
	for _, n := range g {
		if n["@type"] == typ {
			return n
		}
	}
	return nil
}

// Abnahme 4.3: JSON-LD gültig, Organization/LocalBusiness mit GISA bei de-AT,
// FAQPage bei Fragen, Article auf Inhaltsseiten.
func TestJSONLD(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for k, v := range map[string]string{core.KeySiteRegion: "de-AT", core.KeySiteGISA: "123456"} {
		_ = e.set.Set(ctx, k, v)
	}
	e.p.faq = map[int64][]core.QA{2: {{Question: "Liefern Sie?", Answer: `Ja </script><script>alert(1)</script> & gern`}}}

	// Ohne Firmendaten: Organization mit dem Titel der Website.
	g := ldGraph(t, e.get("/").Body.String())
	org := byType(g, "Organization")
	if org == nil || org["name"] != "Tischlerei" || org["@id"] != "https://example.at/#org" || byType(g, "Article") != nil {
		t.Errorf("Startseite: %v", g)
	}
	if id, _ := org["identifier"].(map[string]any); id["propertyID"] != "GISA" || id["value"] != "123456" {
		t.Errorf("GISA fehlt: %v", org)
	}
	if site := byType(g, "WebSite"); site == nil || site["url"] != "https://example.at/" {
		t.Errorf("WebSite: %v", g)
	}
	if _, ok := org["openingHours"]; ok {
		t.Error("Öffnungszeiten ohne Angabe")
	}

	e.form("/admin/seo/org", 303, "type", "HomeAndConstructionBusiness", "name", "Tischlerei Muster GmbH",
		"street", "Hauptplatz 1", "postal", "8010", "city", "Graz", "country", "", "phone", "+43 316 123456",
		"hours", "Mo-Fr 08:00-17:00\r\nSa 09:00-12:00\r\n")
	b := e.get("/ueber-uns").Body.String()
	if strings.Count(b, "</script>") != 1 || strings.Contains(b, "alert(1)</script>") {
		t.Fatalf("Text beendet das <script>\n%s", b)
	}
	g = ldGraph(t, b)
	biz := byType(g, "HomeAndConstructionBusiness")
	if biz == nil || biz["name"] != "Tischlerei Muster GmbH" || biz["telephone"] != "+43 316 123456" {
		t.Fatalf("LocalBusiness: %v", g)
	}
	addr, _ := biz["address"].(map[string]any)
	if addr["streetAddress"] != "Hauptplatz 1" || addr["postalCode"] != "8010" || addr["addressLocality"] != "Graz" || addr["addressCountry"] != "AT" {
		t.Errorf("Adresse: %v", addr)
	}
	if h, _ := biz["openingHours"].([]any); len(h) != 2 || h[0] != "Mo-Fr 08:00-17:00" {
		t.Errorf("Öffnungszeiten: %v", biz["openingHours"])
	}
	if id, _ := biz["identifier"].(map[string]any); id["value"] != "123456" {
		t.Errorf("GISA: %v", biz)
	}
	art := byType(g, "Article")
	if art == nil || art["headline"] != "Über uns" || art["description"] != "Seit 1987 & gerne." || art["url"] != "https://example.at/ueber-uns" ||
		art["inLanguage"] != "de-AT" || art["dateModified"] != time.Unix(1790000000, 0).UTC().Format(time.RFC3339) {
		t.Errorf("Article: %v", art)
	}
	if pub, _ := art["publisher"].(map[string]any); pub["@id"] != "https://example.at/#org" {
		t.Errorf("publisher: %v", art["publisher"])
	}
	faq := byType(g, "FAQPage")
	qs, _ := faq["mainEntity"].([]any)
	if len(qs) != 1 {
		t.Fatalf("FAQPage: %v", g)
	}
	q := qs[0].(map[string]any)
	if q["name"] != "Liefern Sie?" || q["acceptedAnswer"].(map[string]any)["text"] != `Ja </script><script>alert(1)</script> & gern` {
		t.Errorf("Frage: %v", q)
	}
	if byType(ldGraph(t, e.get("/kontakt").Body.String()), "FAQPage") != nil {
		t.Error("FAQPage ohne Fragen")
	}

	// Kein JSON-LD auf Fehlerseiten und „nicht indexieren“-Seiten.
	if ldGraph(t, e.get("/gibt-es-nicht").Body.String()) != nil {
		t.Error("JSON-LD auf der 404-Seite")
	}
	e.meta(3, 200, `{"noindex":true}`)
	if ldGraph(t, e.get("/kontakt").Body.String()) != nil {
		t.Error("JSON-LD trotz noindex")
	}

	// GISA nur bei de-AT; ohne site.url keine @id, Verweise per Name.
	_ = e.set.Set(ctx, core.KeySiteRegion, "de-DE")
	_ = e.set.Set(ctx, core.KeySiteURL, "")
	g = ldGraph(t, e.get("/ueber-uns").Body.String())
	biz = byType(g, "HomeAndConstructionBusiness")
	if _, ok := biz["identifier"]; ok || biz["@id"] != nil {
		t.Errorf("de-DE/ohne Adresse: %v", biz)
	}
	if pub, _ := byType(g, "Article")["publisher"].(map[string]any); pub["name"] != "Tischlerei Muster GmbH" {
		t.Errorf("publisher ohne site.url: %v", pub)
	}

	// An der Prüfung vorbei gespeicherte Firmendaten gelten als nicht hinterlegt.
	_ = e.set.Set(ctx, keyOrg, `{"type":"Person","name":"x"}`)
	if byType(ldGraph(t, e.get("/").Body.String()), "Organization") == nil {
		t.Error("ungültige Firmendaten übernommen")
	}
}

func TestOrgAdmin(t *testing.T) {
	e := newEnv(t)
	b := e.form("/admin/seo/org", 400, "type", "LocalBusiness", "name", "Muster", "hours", "Montag 8-17")
	if !strings.Contains(b, "Öffnungszeit „Montag 8-17“ ist ungültig") || !strings.Contains(b, `value="Muster"`) {
		t.Errorf("Meldung oder Eingabe fehlt\n%s", b)
	}
	if raw, _ := e.set.Get(context.Background(), keyOrg); raw != "" {
		t.Errorf("trotz Fehler gespeichert: %s", raw)
	}
	e.form("/admin/seo/org", 303, "type", "Store", "city", "Graz", "hours", "Sa 09:00-12:00")
	b = e.get("/admin/seo").Body.String()
	for _, want := range []string{`<option value="Store" selected>`, `value="Graz"`, "Sa 09:00-12:00", `href="/llms.txt"`} {
		if !strings.Contains(b, want) {
			t.Errorf("Admin zeigt %q nicht", want)
		}
	}
	e.role = core.RoleEditor
	e.form("/admin/seo/org", 403, "type", "Store")
}

// Abnahme 4.3: llms.txt listet Seiten mit Kurzbeschreibung.
func TestLLMS(t *testing.T) {
	e := newEnv(t)
	e.p.list = append(e.p.list, fakePage{5, "/preise", "Preise [2027]", "Ab 1.800 Euro\nje Tisch.", 100})
	e.meta(3, 200, `{"noindex":true}`)
	e.meta(1, 200, `{"description":"Möbel nach Maß aus Graz."}`)
	w := e.get("/llms.txt")
	if w.Code != 200 || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" || w.Header().Get("ETag") == "" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	want := "# Tischlerei\n\n> Möbel nach Maß aus Graz.\n\n## Seiten\n\n" +
		"- [Start](https://example.at/): Möbel nach Maß aus Graz.\n" +
		"- [Über uns](https://example.at/ueber-uns): Seit 1987 & gerne.\n" +
		"- [Preise \\[2027\\]](https://example.at/preise): Ab 1.800 Euro je Tisch.\n"
	if got := w.Body.String(); got != want {
		t.Errorf("llms.txt:\n%s\nerwartet:\n%s", got, want)
	}
	if strings.Contains(w.Body.String(), "Kontakt") || strings.Contains(w.Body.String(), "Entwurf") {
		t.Error("noindex-Seite oder Entwurf gelistet")
	}
	_ = e.set.Set(context.Background(), core.KeySiteURL, "")
	if b := e.get("/llms.txt").Body.String(); !strings.Contains(b, "- [Über uns](/ueber-uns)") {
		t.Errorf("ohne site.url: relative Pfade erwartet\n%s", b)
	}
}
