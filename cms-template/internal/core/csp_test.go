package core

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

type cspModule struct {
	themeModule
	src CSPSources
	err error
}

func (m cspModule) PublicCSP(context.Context) (CSPSources, error) { return m.src, m.err }

func directive(csp, name string) string {
	for _, d := range strings.Split(csp, "; ") {
		if strings.HasPrefix(d, name+" ") {
			return d
		}
	}
	return ""
}

// Entscheidung 02.12.2026: CSP für alle öffentlichen Seiten.
func TestPublicCSP(t *testing.T) {
	_, h := newTestPublic(t)
	for _, path := range []string{"/", "/gibt-es-nicht", "/kaputt"} {
		csp := serve(h, get(path)).Header().Get("Content-Security-Policy")
		if csp != publicCSPDefault {
			t.Errorf("%s: CSP %q", path, csp)
		}
	}
	for d, want := range map[string]string{
		"script-src":      "script-src 'self'",
		"style-src":       "style-src 'self' 'unsafe-inline'",
		"connect-src":     "connect-src 'self'",
		"object-src":      "object-src 'none'",
		"base-uri":        "base-uri 'none'",
		"frame-ancestors": "frame-ancestors 'self'",
	} {
		if got := directive(publicCSPDefault, d); got != want {
			t.Errorf("%s = %q, erwartet %q", d, got, want)
		}
	}
	if strings.Contains(publicCSPDefault, "google") || strings.Contains(publicCSPDefault, "unsafe-eval") {
		t.Errorf("Grundregel zu offen: %s", publicCSPDefault)
	}
	// Admin behält seine eigene CSP.
	if csp := serve(h, get("/admin/x")).Header().Get("Content-Security-Policy"); csp != adminCSP {
		t.Errorf("Admin-CSP %q", csp)
	}
}

func TestPublicCSPFromModules(t *testing.T) {
	mod := cspModule{themeModule: themeModule{id: "seo"}, src: CSPSources{
		Script:  []string{"https://*.googletagmanager.com", "'unsafe-inline'", "https://x.example.com/pfad", "http://example.com"},
		Connect: []string{"https://*.google-analytics.com", "*"},
		Img:     []string{"https://*.google-analytics.com; script-src *"},
	}}
	_, h := newTestPublic(t, mod)
	for _, path := range []string{"/", "/gibt-es-nicht"} {
		csp := serve(h, get(path)).Header().Get("Content-Security-Policy")
		if got := directive(csp, "script-src"); got != "script-src 'self' https://*.googletagmanager.com" {
			t.Errorf("%s: %q", path, got)
		}
		if got := directive(csp, "connect-src"); got != "connect-src 'self' https://*.google-analytics.com" {
			t.Errorf("%s: %q", path, got)
		}
		if got := directive(csp, "img-src"); got != "img-src 'self' https: data:" {
			t.Errorf("%s: %q", path, got)
		}
	}

	// Fehler eines Moduls: strenger, nie offener.
	mod.err = errors.New("DB weg")
	_, h = newTestPublic(t, mod)
	if csp := serve(h, get("/")).Header().Get("Content-Security-Policy"); csp != publicCSPDefault {
		t.Errorf("CSP bei Fehler %q", csp)
	}
}

// Die Vorschau liegt unter /admin und behält ihre eigene CSP.
func TestPreviewKeepsCSP(t *testing.T) {
	mod := cspModule{themeModule: themeModule{id: "seo"}, src: CSPSources{Script: []string{"https://*.googletagmanager.com"}}}
	p, _ := newTestPublic(t, mod)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin/vorschau", func(w http.ResponseWriter, r *http.Request) { p.Preview(w, r, PublicView{Title: "x"}) })
	csp := serve(SecurityHeaders(mux), get("/admin/vorschau")).Header().Get("Content-Security-Policy")
	if csp != previewCSP {
		t.Errorf("Vorschau-CSP %q", csp)
	}
}
