package core

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// v1Theme liefert ein Theme nach Spezifikation v1 (Datenvertrag, define/block
// "content", Funktionen) samt Menü, Branding und Assets.
type v1Theme struct {
	themeModule
	menu    []MenuItem
	brand   Branding
	failing bool
}

func (m v1Theme) Menu(context.Context) ([]MenuItem, error) {
	if m.failing {
		return nil, errors.New("kaputt")
	}
	return m.menu, nil
}
func (m v1Theme) Branding(context.Context) (Branding, error) { return m.brand, nil }
func (v1Theme) ThemeAsset(name string) (string, error) {
	if name != "css/theme.css" {
		return "", errors.New("unbekannt")
	}
	return "/theme/x/theme.abc123.css", nil
}

func (v1Theme) PublicPage(_ context.Context, path string) (PublicPage, bool, error) {
	if path != "leistungen/webdesign" {
		return PublicPage{}, false, nil
	}
	return PublicPage{View: PublicView{Title: "Webdesign", Body: "<p class=\"stx-paragraph\">Text</p>", Path: "/leistungen/webdesign"}}, true, nil
}

func (v1Theme) PageMeta(_ context.Context, path string) (Meta, bool, error) {
	return Meta{ID: 1, Title: "Webdesign", Description: "Kurz gesagt: schnell."}, path == "/leistungen/webdesign", nil
}

const v1Layout = `<!doctype html><html lang="{{ .Site.Lang }}"><head>{{ template "stx:head" . }}<link rel="stylesheet" href="{{ asset "css/theme.css" }}"></head>
<body><a href="#inhalt">{{ t "nav.skip" }}</a>
<header>{{with .Site.Logo}}<img src="{{.}}" width="{{$.Site.LogoWidth}}">{{end}}{{ .Site.Title }} ({{ .Site.Region }})
<nav>{{range .Menu}}<a href="{{.URL}}"{{if .Active}} aria-current="page"{{end}}>{{.Title}}</a>{{range .Children}}<a href="{{.URL}}"{{if .Active}} data-active{{end}}>{{.Title}}</a>{{end}}{{end}}</nav></header>
<main id="inhalt">{{ block "content" . }}{{ end }}</main>
<footer>{{range .Site.Legal}}<a href="{{.URL}}">{{.Title}}</a>{{end}} © {{ .Year }} {{ money 123456 }} csrf=[{{ .CSRF }}]</footer>{{ template "stx:foot" . }}</body></html>`

const v1Page = `{{ define "content" }}<article><h1>{{ .Page.Title }}</h1><p class="summary">{{ .Page.Summary }}</p><p data-slug="{{ .Page.Slug }}"></p>{{ .Page.Content }}</article>{{ end }}`

func TestPublicDataContractV1(t *testing.T) {
	theme := v1Theme{
		themeModule: themeModule{id: "design", files: fstest.MapFS{"layout.html": file(v1Layout), "page.html": file(v1Page)}},
		menu: []MenuItem{
			{Title: "Leistungen", URL: "/leistungen", Children: []MenuItem{{Title: "Webdesign", URL: "/leistungen/webdesign"}, {Title: "SEO", URL: "/leistungen/seo"}}},
			{Title: "Leistungen-Archiv", URL: "/leistungen-archiv"},
			{Title: "Kontakt", URL: "/kontakt"},
		},
		brand: Branding{Logo: "/design/logo/abc.png", LogoWidth: 200, LogoHeight: 80, Legal: []Link{{"Impressum", "/impressum"}, {"Datenschutz", "/datenschutz"}}},
	}
	p, h := newTestPublic(t, theme)
	p.now = func() time.Time { return time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC) }

	body := serve(h, get("/leistungen/webdesign")).Body.String()
	for _, want := range []string{
		`<html lang="de-CH">`,
		`href="/theme/x/theme.abc123.css"`,
		"Zum Inhalt springen",
		`<img src="/design/logo/abc.png" width="200">`,
		"Bäckerei &lt;Huber&gt; (de-CH)",
		`<a href="/leistungen" aria-current="page">Leistungen</a>`,
		`<a href="/leistungen/webdesign" data-active>Webdesign</a>`,
		`<a href="/leistungen/seo">SEO</a>`,
		`<a href="/leistungen-archiv">Leistungen-Archiv</a>`, // Präfix ohne „/“ ist nicht aktiv
		`<a href="/impressum">Impressum</a><a href="/datenschutz">Datenschutz</a>`,
		"© 2027",
		"€ 1’234.56", // money nach Region de-CH
		"csrf=[]",
		"<h1>Webdesign</h1>",
		`<p class="summary">Kurz gesagt: schnell.</p>`,
		`data-slug="webdesign"`,
		`<p class="stx-paragraph">Text</p>`,
		"<title>Webdesign – Bäckerei &lt;Huber&gt;</title>", // stx:head
	} {
		if !strings.Contains(body, want) {
			t.Errorf("fehlt %q in\n%s", want, body)
		}
	}

	// Kern-Seiten (404) laufen im Theme-Layout mit dem Kern-Inhalt.
	if nf := serve(h, get("/fehlt")).Body.String(); !strings.Contains(nf, "Seite nicht gefunden") || !strings.Contains(nf, "theme.abc123.css") {
		t.Errorf("404 im Theme-Layout erwartet:\n%s", nf)
	}

	// Fällt das Menü aus, bleibt die Seite erreichbar.
	theme.failing = true
	_, h = newTestPublic(t, theme)
	if w := serve(h, get("/leistungen/webdesign")); w.Code != 200 || strings.Contains(w.Body.String(), "Kontakt") {
		t.Errorf("Status %d ohne Menü erwartet:\n%s", w.Code, w.Body.String())
	}
}

func TestPublicAssetWithoutProvider(t *testing.T) {
	theme := themeModule{id: "design", files: fstest.MapFS{"home.html": file(`{{asset "css/x.css"}}`)}}
	_, h := newTestPublic(t, theme)
	if w := serve(h, get("/")); w.Code != 500 {
		t.Errorf("Status %d, erwartet 500 ohne ThemeAssets", w.Code)
	}
}

func TestPublicRegionTemplates(t *testing.T) {
	theme := themeModule{id: "design", files: fstest.MapFS{"home.html": file(`[{{money 100}}|{{t "shop.tax_note"}}|{{t "gibt.es.nicht"}}]`)}}
	settings := fakeSettings{KeySiteRegion: "de-DE"}
	p, err := NewPublic(settings, []Module{theme})
	if err != nil {
		t.Fatal(err)
	}
	h := p.Recover(SecurityHeaders(muxFor(p)))
	for region, want := range map[string]string{
		"de-DE": "[1,00 €|inkl. MwSt., zzgl. Versand|gibt.es.nicht]",
		"de-AT": "[€ 1,00|inkl. USt., zzgl. Versand|gibt.es.nicht]",
		"de-CH": "[€ 1.00|inkl. MWST, zzgl. Versand|gibt.es.nicht]",
		"xx":    "[€ 1,00|inkl. USt., zzgl. Versand|gibt.es.nicht]", // ungültig → Standard
	} {
		settings[KeySiteRegion] = region
		if body := serve(h, get("/")).Body.String(); !strings.Contains(body, want) {
			t.Errorf("%s: %q fehlt in\n%s", region, want, body)
		}
	}
}

func TestFormatMoney(t *testing.T) {
	for _, tc := range []struct {
		region string
		cents  int64
		want   string
	}{
		{"de-AT", 0, "€ 0,00"},
		{"de-AT", 5, "€ 0,05"},
		{"de-AT", 89000, "€ 890,00"},
		{"de-AT", 123456789, "€ 1.234.567,89"},
		{"de-AT", -1999, "€ -19,99"},
		{"de-DE", 100000, "1.000,00 €"},
		{"de-CH", 100000, "€ 1’000.00"},
		{"de-AT", math.MinInt64, "€ -92.233.720.368.547.758,08"},
	} {
		if got := FormatMoney(tc.region, tc.cents); got != tc.want {
			t.Errorf("FormatMoney(%s, %d) = %q, erwartet %q", tc.region, tc.cents, got, tc.want)
		}
	}
	type cents int64
	if s, err := moneyAny("de-AT", cents(250)); err != nil || s != "€ 2,50" {
		t.Errorf("eigener Cent-Typ: %q %v", s, err)
	}
	if _, err := moneyAny("de-AT", 2.5); err == nil {
		t.Error("float ohne Fehler")
	}
}

func TestMarkActive(t *testing.T) {
	items := markActive([]MenuItem{{URL: "/a", Children: []MenuItem{{URL: "/a/b"}}}, {URL: "/ab"}}, "/A/b")
	if !items[0].Active || !items[0].Children[0].Active || items[1].Active {
		t.Errorf("%+v", items)
	}
	if markActive([]MenuItem{{URL: "/a"}}, "/")[0].Active {
		t.Error("Startseite markiert Einträge")
	}
}

func muxFor(p *Public) *http.ServeMux {
	mux := http.NewServeMux()
	p.Mount(mux)
	return mux
}
