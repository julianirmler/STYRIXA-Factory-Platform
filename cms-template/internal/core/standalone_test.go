package core

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Session D.1: Anmeldung und Einrichtung nutzen admin.css, ohne Inline-Stile
// und -Skripte; die CSP ist strenger als vorher (kein 'unsafe-inline').
func checkStandalone(t *testing.T, name string, w *httptest.ResponseRecorder) string {
	t.Helper()
	if got := w.Header().Get("Content-Security-Policy"); got != standaloneCSP {
		t.Errorf("%s: CSP %q", name, got)
	}
	if strings.Contains(standaloneCSP, "unsafe-inline") {
		t.Fatal("CSP erlaubt Inline")
	}
	b := w.Body.String()
	if !strings.Contains(b, `<link rel="stylesheet" href="`+AdminStyleURL()+`">`) {
		t.Errorf("%s: Stylesheet fehlt", name)
	}
	for _, bad := range []string{"<style", "<script", " style="} {
		if strings.Contains(b, bad) {
			t.Errorf("%s: enthält %q", name, bad)
		}
	}
	return b
}

func TestStandalonePages(t *testing.T) {
	e := newAuthEnv(t)
	for _, name := range []string{"login", "code", "forgot", "forgot-sent", "reset", "reset-invalid", "reset-done"} {
		w := httptest.NewRecorder()
		e.a.render(w, http.StatusOK, name, authPage{})
		b := checkStandalone(t, name, w)
		if name == "code" {
			// Ein Feld (auch für Wiederherstellungscodes), optisch sechs Kästchen.
			for _, want := range []string{`class="otp"`, `autocomplete="one-time-code"`, `inputmode="numeric"`, `maxlength="20"`} {
				if !strings.Contains(b, want) {
					t.Errorf("Code-Feld: fehlt %s", want)
				}
			}
			if strings.Count(b, "<input") != 1 {
				t.Errorf("Code-Seite: %d Eingabefelder", strings.Count(b, "<input"))
			}
		}
	}

	_, h, _ := newTestInstaller(t)
	w := do(h, "GET", "/install", nil)
	b := checkStandalone(t, "install", w)
	for _, want := range []string{`<span class="step-num" aria-hidden="true">1</span>`, `<span class="step-num" aria-hidden="true">3</span>Dein Admin-Konto`, "Ein Satz aus mehreren Wörtern"} {
		if !strings.Contains(b, want) {
			t.Errorf("install: fehlt %s", want)
		}
	}
}

// Vor der Installation sind die Admin-Assets erreichbar, alles andere leitet um.
func TestRequireInstalledLetsAssetsThrough(t *testing.T) {
	in := &Installer{}
	var hit string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = r.URL.Path })
	h := in.RequireInstalled(next)
	for _, p := range []string{AdminStyleURL(), "/admin/static/inter-latin-wght-5.3.0.woff2", "/healthz", "/install"} {
		hit = ""
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", p, nil))
		if hit != p {
			t.Errorf("%s nicht durchgelassen", p)
		}
	}
	_, h2, _ := newTestInstaller(t)
	for p, code := range map[string]int{"/admin": http.StatusSeeOther, "/admin/staticx": http.StatusSeeOther, AdminStyleURL(): http.StatusOK} {
		if w := do(h2, "GET", p, nil); w.Code != code { // 200: Test-Mux beantwortet alles mit „startseite“
			t.Errorf("%s: %d, erwartet %d", p, w.Code, code)
		}
	}
}
