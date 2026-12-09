package seo

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

func TestCheckGAID(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{"", "", true},
		{"G-AB12CD34EF", "G-AB12CD34EF", true},
		{"  g-ab12cd34ef \n", "G-AB12CD34EF", true},
		{"G-ABCD", "G-ABCD", true},
		{"G-ABC", "", false},
		{"G-" + strings.Repeat("A", 21), "", false},
		{"UA-12345-1", "", false},
		{"AW-123456789", "", false},
		{"G-AB12 CD34", "", false},
		{`G-AB12"><script>`, "", false},
		{"G-ÄB12CD34EF", "", false},
	} {
		got, err := checkGAID(tc.in)
		if got != tc.want || (err == nil) != tc.ok {
			t.Errorf("checkGAID(%q) = %q, %v", tc.in, got, err)
		}
	}
}

// googleURL: Verweise auf Google-Server (nicht das Wort „Google“ im Text).
var googleURL = regexp.MustCompile(`(?i)googletagmanager|google-analytics|analytics\.google|gtag`)

// Abnahme: ohne Mess-ID und ohne Einwilligung keine Anfrage an Google und kein
// Cookie; Google-Domains in der CSP nur bei aktiver Mess-ID.
func TestAnalytics(t *testing.T) {
	e := newEnv(t)
	off := func(when string) {
		t.Helper()
		for _, p := range []string{"/", "/ueber-uns", "/gibt-es-nicht"} {
			w := e.get(p)
			b := w.Body.String()
			if strings.Contains(b, "stx-consent") || googleURL.MatchString(b) || w.Header().Get("Set-Cookie") != "" {
				t.Errorf("%s %s: Banner oder Google trotz „aus“\n%s", when, p, b)
			}
			if csp := w.Header().Get("Content-Security-Policy"); csp == "" || strings.Contains(csp, "google") {
				t.Errorf("%s %s: CSP %q", when, p, csp)
			}
		}
	}
	off("Standard")

	for _, bad := range []string{"UA-12345-1", "G-1", `G-AB12"><script>`} {
		if b := e.form("/admin/seo/analytics", 400, "ga_id", bad); !strings.Contains(b, "Mess-ID eintragen") {
			t.Errorf("deutsche Meldung fehlt bei %q", bad)
		}
	}
	off("nach ungültiger Mess-ID")

	e.form("/admin/seo/analytics", 303, "ga_id", " g-ab12cd34ef ")
	var jsURL string
	for _, p := range []string{"/", "/ueber-uns", "/gibt-es-nicht"} {
		w := e.get(p)
		b := w.Body.String()
		if googleURL.MatchString(b) || w.Header().Get("Set-Cookie") != "" {
			t.Errorf("%s: Google-Adresse oder Cookie vor der Einwilligung\n%s", p, b)
		}
		for _, want := range []string{
			`id="stx-consent" role="region"`, `data-stx-consent="deny">Ablehnen</button>`, `data-stx-consent="grant">Akzeptieren</button>`,
			`data-stx-consent="open" aria-controls="stx-consent" hidden>Cookie-Einstellungen</button>`,
			`data-ga-id="G-AB12CD34EF" defer></script>`, `<link rel="stylesheet" href="/seo/consent.`,
		} {
			if !strings.Contains(b, want) {
				t.Errorf("%s: fehlt %s", p, want)
			}
		}
		// Banner und Skript im Fuß, Stil im Kopf; nichts vorausgewählt.
		if strings.Index(b, `href="/seo/consent.`) > strings.Index(b, "</head>") || strings.Index(b, "stx-consent") < strings.Index(b, "</head>") {
			t.Errorf("%s: falsche Stelle\n%s", p, b)
		}
		if strings.Contains(b, "checked") || strings.Contains(b, "autofocus") {
			t.Errorf("%s: vorausgewählt", p)
		}
		csp := w.Header().Get("Content-Security-Policy")
		for _, want := range []string{"script-src 'self' https://*.googletagmanager.com;", "connect-src 'self' https://*.google-analytics.com https://*.analytics.google.com https://*.googletagmanager.com;"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: CSP ohne %q: %s", p, want, csp)
			}
		}
		m := regexp.MustCompile(`<script src="(/seo/consent\.[0-9a-f]{12}\.js)"`).FindStringSubmatch(b)
		if m == nil {
			t.Fatalf("%s: Skript fehlt", p)
		}
		jsURL = m[1]
	}

	// Das Skript (lädt gtag.js erst nach Klick) kommt vom eigenen Server.
	w := e.get(jsURL)
	h := w.Header()
	if w.Code != 200 || h.Get("Content-Type") != "text/javascript; charset=utf-8" || h.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(h.Get("Cache-Control"), "immutable") || !strings.Contains(w.Body.String(), "googletagmanager.com/gtag/js") {
		t.Errorf("consent.js: %d %v", w.Code, h)
	}
	if w := e.get(strings.Replace(jsURL, ".js", ".css", 1)); w.Code != 404 {
		t.Errorf("falscher Hash: %d", w.Code)
	}
	for _, p := range []string{"/seo/consent.js", "/seo/consent.000000000000.js", "/seo/..%2fmodule.go"} {
		if w := e.get(p); w.Code != 404 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	css := regexp.MustCompile(`href="(/seo/consent\.[0-9a-f]{12}\.css)"`).FindStringSubmatch(e.get("/").Body.String())
	if css == nil || e.get(css[1]).Header().Get("Content-Type") != "text/css; charset=utf-8" {
		t.Error("consent.css nicht ausgeliefert")
	}

	// An der Prüfung vorbei in die DB geschrieben: gilt als aus.
	_ = e.set.Set(context.Background(), keyGAID, `G-AB12"><script>alert(1)</script>`)
	off("mit ungültiger Mess-ID in der DB")

	e.form("/admin/seo/analytics", 303, "ga_id", "")
	off("nach dem Entfernen")
}

func TestAnalyticsAdmin(t *testing.T) {
	e := newEnv(t)
	b := e.get("/admin/seo").Body.String()
	for _, want := range []string{"Google Analytics 4", "Standardmäßig aus", "Data Privacy Framework", "Datenaufbewahrung", "IP-Adressen", "Widerruf"} {
		if !strings.Contains(b, want) {
			t.Errorf("Admin: fehlt %q", want)
		}
	}
	if strings.Contains(b, "Google Analytics ist aktiv") {
		t.Error("als aktiv angezeigt")
	}
	e.form("/admin/seo/analytics", 303, "ga_id", "G-AB12CD34EF")
	if b := e.get("/admin/seo").Body.String(); !strings.Contains(b, "Google Analytics ist aktiv") || !strings.Contains(b, `value="G-AB12CD34EF"`) {
		t.Error("aktive Mess-ID nicht angezeigt")
	}
	e.role = core.RoleEditor
	e.form("/admin/seo/analytics", 403, "ga_id", "")
	if id, _ := e.set.Get(context.Background(), keyGAID); id != "G-AB12CD34EF" {
		t.Errorf("Editor hat die Mess-ID geändert: %q", id)
	}
}

func TestPrivacyText(t *testing.T) {
	for region, want := range map[string]string{"de-AT": "TKG 2021", "de-DE": "TDDDG", "de-CH": "FMG", "": "TKG 2021"} {
		p := privacyText(region)
		for _, w := range []string{want, "Art. 6 Abs. 1 lit. a DSGVO", "Google Ireland Limited", "USA", "Data Privacy Framework", "12 Monate", "Cookie-Einstellungen", "widerrufen"} {
			if !strings.Contains(p, w) {
				t.Errorf("%s: fehlt %q", region, w)
			}
		}
	}
}

// TestR_DSG_2_AnalyticsSnippet: Der Google-Analytics-Baustein erscheint unter
// „Datenschutz“ nur, wenn eine Mess-ID eingetragen ist (Session 5.9).
func TestR_DSG_2_AnalyticsSnippet(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if s := e.m.PrivacySnippets(ctx, "de-AT"); len(s) != 0 {
		t.Errorf("ohne Mess-ID: %v", s)
	}
	_ = e.set.Set(ctx, keyGAID, "G-AB12CD34EF")
	s := e.m.PrivacySnippets(ctx, "de-DE")
	if len(s) != 1 || s[0].Title != "Google Analytics" || s[0].Text != privacyText("de-DE") {
		t.Errorf("mit Mess-ID: %v", s)
	}
}
