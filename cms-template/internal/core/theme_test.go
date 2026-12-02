package core

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
)

// themeSrc ist ein hochgeladenes Theme zum Testen (ThemeSource).
type themeSrc struct {
	at  *ActiveTheme
	err error
}

func (themeSrc) ID() string                 { return "themes" }
func (themeSrc) Requires() []string         { return nil }
func (themeSrc) Migrations() fs.FS          { return nil }
func (themeSrc) Mount(*http.ServeMux, Deps) {}
func (themeSrc) AdminNav() []NavItem        { return nil }
func (s *themeSrc) ActiveTheme(context.Context) (ActiveTheme, bool, error) {
	if s.err != nil || s.at == nil {
		return ActiveTheme{}, false, s.err
	}
	return *s.at, true, nil
}

const upLayout = `<!doctype html><html lang="{{ .Site.Lang }}"><head>{{ template "stx:head" . }}<link rel="stylesheet" href="{{ asset "css/theme.css" }}"></head>` +
	`<body>{{ template "partials/nav.html" . }}<main>{{ block "content" . }}{{ end }}</main>{{ template "stx:foot" . }}</body></html>`

func upTheme(marker string) fstest.MapFS {
	return fstest.MapFS{
		"layout.html":       file(upLayout),
		"page.html":         file(`{{ define "content" }}<article data-v="` + marker + `">{{ .Page.Content }}</article>{{ end }}`),
		"partials/nav.html": file(`<nav>{{ range .Menu }}{{ .Title }}{{ end }}</nav>`),
	}
}

func assetOK(name string) (string, error) {
	if name == "css/theme.css" {
		return "/theme/x/1.0.0/css/theme.css", nil
	}
	return "", errors.New("unbekannt")
}

func TestUploadedThemeSwitchesAtRuntime(t *testing.T) {
	src := &themeSrc{}
	asked := []string{}
	pm := pageModule{themeModule: themeModule{id: "content"}, asked: &asked, pages: map[string]PublicPage{
		"seite": {View: PublicView{Title: "Seite", Body: "<p>Hallo</p>", Path: "/seite"}}}}
	_, h := newTestPublic(t, src, pm)
	if b := serve(h, get("/seite")).Body.String(); strings.Contains(b, "data-v=") {
		t.Fatalf("Theme ohne Aktivierung:\n%s", b)
	}
	src.at = &ActiveTheme{Key: "x@1.0.0", ID: "x", Templates: upTheme("eins"), Asset: assetOK}
	b := serve(h, get("/seite")).Body.String()
	if !strings.Contains(b, `data-v="eins"`) || !strings.Contains(b, `href="/theme/x/1.0.0/css/theme.css"`) || !strings.Contains(b, "<title>") {
		t.Fatalf("Theme nicht verwendet:\n%s", b)
	}
	// Neuer Key → neu geparst, ohne Neustart.
	src.at = &ActiveTheme{Key: "x@1.1.0", ID: "x", Templates: upTheme("zwei"), Asset: assetOK}
	if b := serve(h, get("/seite")).Body.String(); !strings.Contains(b, `data-v="zwei"`) {
		t.Fatalf("Wechsel wirkt nicht:\n%s", b)
	}
	// 404 aus dem Kern im Theme-Layout.
	if w := serve(h, get("/nichts")); w.Code != 404 || !strings.Contains(w.Body.String(), "<main><h1>Seite nicht gefunden</h1>") {
		t.Errorf("404: %d\n%s", w.Code, w.Body)
	}
	// Kaputtes Theme oder Fehler der Quelle → eingebautes Layout, keine 500.
	src.at = &ActiveTheme{Key: "x@2.0.0", ID: "x", Templates: fstest.MapFS{"layout.html": file(`{{ if }}`)}, Asset: assetOK}
	if w := serve(h, get("/seite")); w.Code != 200 || strings.Contains(w.Body.String(), "data-v=") {
		t.Errorf("kaputtes Theme: %d\n%s", w.Code, w.Body)
	}
	src.at, src.err = nil, errors.New("DB weg")
	if w := serve(h, get("/seite")); w.Code != 200 {
		t.Errorf("Fehler der Quelle: %d", w.Code)
	}
}

func TestCheckThemeHooks(t *testing.T) {
	good := upTheme("x")
	if err := CheckTheme(good, assetOK); err != nil {
		t.Fatalf("gültig: %v", err)
	}
	for name, tc := range map[string]struct {
		edit func(fstest.MapFS)
		msg  string
	}{
		"Hook im if": {func(f fstest.MapFS) {
			f["layout.html"] = file(strings.Replace(upLayout, `{{ template "stx:foot" . }}`, `{{ if .Year }}{{ template "stx:foot" . }}{{ end }}`, 1))
		}, ""},
		"Hook fehlt": {func(f fstest.MapFS) {
			f["layout.html"] = file(strings.Replace(upLayout, `{{ template "stx:foot" . }}`, ``, 1))
		}, "stx:foot"},
		"layout fehlt":     {func(f fstest.MapFS) { delete(f, "layout.html") }, "templates/layout.html fehlt"},
		"page fehlt":       {func(f fstest.MapFS) { delete(f, "page.html") }, "templates/page.html fehlt"},
		"stx-define":       {func(f fstest.MapFS) { f["partials/x.html"] = file(`{{ define "stx:foot" }}{{ end }}`) }, "reserviert"},
		"asset unbekannt":  {func(f fstest.MapFS) { f["page.html"] = file(`{{ define "content" }}{{ asset "x.js" }}{{ end }}`) }, "Probelauf"},
		"money falsch":     {func(f fstest.MapFS) { f["page.html"] = file(`{{ define "content" }}{{ money .Page.Title }}{{ end }}`) }, "Probelauf"},
		"Shop nur geparst": {func(f fstest.MapFS) { f["shop/cart.html"] = file(`{{ define "content" }}{{ .Cart.Total }}{{ end }}`) }, ""},
		"Shop Syntax":      {func(f fstest.MapFS) { f["shop/cart.html"] = file(`{{ end }}`) }, "shop/cart.html"},
	} {
		t.Run(name, func(t *testing.T) {
			f := upTheme("x")
			tc.edit(f)
			err := CheckTheme(f, assetOK)
			if tc.msg == "" {
				if err != nil {
					t.Errorf("abgelehnt: %v", err)
				}
				return
			}
			var te ThemeError
			if !errors.As(err, &te) || !strings.Contains(err.Error(), tc.msg) {
				t.Errorf("Fehler %v, erwartet %q", err, tc.msg)
			}
		})
	}
}

func TestFontStack(t *testing.T) {
	for in, want := range map[string]string{
		"'Cormorant', Georgia, serif":    "'Cormorant', Georgia, serif",
		`"Inter",system-ui,  sans-serif`: "'Inter', system-ui, sans-serif",
		"Segoe UI, Roboto":               "Segoe UI, Roboto",
		"x;}body{":                       "",
		"'a'b'":                          "",
		"url(x)":                         "",
		"":                               "",
		"'Inter' </style>":               "",
	} {
		got, ok := FontStack(in)
		if got != want || ok != (want != "") {
			t.Errorf("%q → %q %v", in, got, ok)
		}
	}
}
