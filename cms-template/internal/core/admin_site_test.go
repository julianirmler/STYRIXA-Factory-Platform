package core

import (
	"context"
	"net/url"
	"strings"
	"testing"
)

func TestNormalizeSiteURL(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"https://example.at", "https://example.at"},
		{" HTTPS://WWW.Example.AT/ ", "https://www.example.at"},
		{"example.at", "https://example.at"},
		{"http://127.0.0.1:8080", "http://127.0.0.1:8080"},
		{"https://example.at:443", "https://example.at"},
		{"http://example.at:80/", "http://example.at"},
		{"localhost:8080", "https://localhost:8080"},
		{"https://xn--mller-kva.at", "https://xn--mller-kva.at"},
		{"", ""},
		{"https://", ""},
		{"https://müller.at", ""},
		{"https://example.at/pfad", ""},
		{"https://example.at?x=1", ""},
		{"https://example.at#x", ""},
		{"https://u:p@example.at", ""},
		{"ftp://example.at", ""},
		{"javascript:alert(1)", ""},
		{"javascript://example.at", ""},
		{"https://example.at:0", ""},
		{"https://example.at:70000", ""},
		{"https://example.at:", ""},
		{"https://exa mple.at", ""},
		{"https://example..at", ""},
		{"https://-example.at", ""},
		{"https://example.at\r\nX: y", ""},
		{`https://example.at"><script>`, ""},
		{"https://" + strings.Repeat("a", 254), ""},
	} {
		got, err := NormalizeSiteURL(tc.in)
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Errorf("NormalizeSiteURL(%q) = %q, %v", tc.in, got, err)
		}
	}
}

func TestAdminSite(t *testing.T) {
	e := newAuthEnv(t)
	st := SettingsStore{DB: e.db}
	stored := func() string {
		v, _ := st.Get(context.Background(), KeySiteURL)
		return v
	}
	tok := e.login(t, reqOpt{})
	csrf := e.csrf(t, tok)
	post := func(u, c string) int {
		return e.req("POST", PathSite, url.Values{"url": {u}, "csrf": {c}}, reqOpt{cookie: tok}).Code
	}

	if b := e.req("GET", PathSite, nil, reqOpt{cookie: tok}).Body.String(); !strings.Contains(b, `value="https://example.at"`) ||
		!strings.Contains(b, `href="/admin/website" aria-current="page"`) {
		t.Errorf("Seite\n%s", b)
	}
	if c := post("https://neu.example", "falsch"); c != 403 || stored() != "https://example.at" {
		t.Errorf("ohne CSRF: %d %q", c, stored())
	}
	if c := post("https://neu.example/pfad", csrf); c != 400 || stored() != "https://example.at" {
		t.Errorf("ungültig: %d %q", c, stored())
	}
	if c := post("Neu.example/", csrf); c != 303 || stored() != "https://neu.example" {
		t.Errorf("speichern: %d %q", c, stored())
	}
	// Hinweis auf die abweichende Adresse dieser Anfrage (Host example.at).
	if b := e.req("GET", PathSite, nil, reqOpt{cookie: tok}).Body.String(); !strings.Contains(b, "example.at</code> geöffnet") {
		t.Errorf("Hinweis fehlt\n%s", b)
	}
	// Unangemeldet und als Editor gesperrt.
	if w := e.req("GET", PathSite, nil, reqOpt{}); w.Code != 303 {
		t.Errorf("ohne Login: %d", w.Code)
	}
	if _, err := e.db.Exec(`UPDATE core_users SET role = ?`, RoleEditor); err != nil {
		t.Fatal(err)
	}
	if w := e.req("GET", PathSite, nil, reqOpt{cookie: tok}); w.Code != 403 {
		t.Errorf("Editor GET: %d", w.Code)
	}
	if c := post("https://boese.example", csrf); c != 403 || stored() != "https://neu.example" {
		t.Errorf("Editor POST: %d %q", c, stored())
	}
}
