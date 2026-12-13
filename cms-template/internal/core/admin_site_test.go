package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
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

// E-Mail-Versand auf „Website“ (Session 5.6): Passwort nie angezeigt,
// leer = unverändert, Testmail an das eigene Konto.
func TestAdminMailSettings(t *testing.T) {
	e := newAuthEnv(t)
	st := SettingsStore{DB: e.db}
	ctx := context.Background()
	get := func(k string) string { v, _ := st.Get(ctx, k); return v }
	tok := e.login(t, reqOpt{})
	csrf := e.csrf(t, tok)
	post := func(path string, f url.Values) int {
		f.Set("csrf", csrf)
		return e.req("POST", path, f, reqOpt{cookie: tok}).Code
	}
	if b := e.req("GET", PathSite, nil, reqOpt{cookie: tok}).Body.String(); !strings.Contains(b, "noch nicht eingerichtet") || strings.Contains(b, "Testmail an mich") {
		t.Errorf("leer:\n%s", b)
	}
	for _, tc := range []struct {
		name string
		f    url.Values
		code int
	}{
		{"Host mit Schema", url.Values{"host": {"smtp://x.at"}, "from": {"a@b.at"}}, 400},
		{"Port", url.Values{"host": {"smtp.example.at"}, "port": {"99999"}, "from": {"a@b.at"}}, 400},
		{"Absender", url.Values{"host": {"smtp.example.at"}, "from": {"kein-absender"}}, 400},
		{"Header-Injektion", url.Values{"host": {"smtp.example.at"}, "from": {"a@b.at\r\nBcc: x@y.at"}}, 400},
		{"gültig", url.Values{"host": {"SMTP.Example.at"}, "user": {"web"}, "password": {"geheim-123"}, "from": {"Huber GmbH <office@huber.at>"}}, 303},
	} {
		if c := post(PathSite+"/mail", tc.f); c != tc.code {
			t.Errorf("%s: %d", tc.name, c)
		}
	}
	if get(KeySMTPHost) != "smtp.example.at" || get(KeySMTPPort) != "587" || get(KeySMTPPassword) != "geheim-123" || get(KeyMailFrom) != `"Huber GmbH" <office@huber.at>` {
		t.Errorf("gespeichert: %q %q %q", get(KeySMTPHost), get(KeySMTPPort), get(KeyMailFrom))
	}
	b := e.req("GET", PathSite, nil, reqOpt{cookie: tok}).Body.String()
	if strings.Contains(b, "geheim-123") || !strings.Contains(b, "Ein Passwort ist gespeichert") || !strings.Contains(b, "Testmail an mich") {
		t.Errorf("Seite zeigt Passwort oder Status falsch")
	}
	// leer lassen = unverändert, Löschen-Schalter löscht
	post(PathSite+"/mail", url.Values{"host": {"smtp.example.at"}, "from": {"office@huber.at"}})
	if get(KeySMTPPassword) != "geheim-123" {
		t.Error("leeres Passwortfeld hat das Passwort geändert")
	}
	if c := post(PathSite+"/mail/test", url.Values{}); c != 303 || len(e.mail.sent) != 1 || e.mail.sent[0].to != testEmail {
		t.Errorf("Testmail: %d %v", c, e.mail.sent)
	}
	post(PathSite+"/mail", url.Values{"host": {"smtp.example.at"}, "from": {"office@huber.at"}, "remove_password": {"1"}})
	if get(KeySMTPPassword) != "" {
		t.Error("Passwort nicht gelöscht")
	}
	if ok, _ := MailConfigured(ctx, st); !ok {
		t.Error("MailConfigured")
	}
	post(PathSite+"/mail", url.Values{"host": {""}})
	if ok, _ := MailConfigured(ctx, st); ok {
		t.Error("Versand nicht abgeschaltet")
	}
}

// Cron-Aufruf (Abnahme 5.10): Schlüssel nur als Admin erzeugen, genau einmal
// angezeigt, gespeichert nur als Hash; der Befehl funktioniert gegen /cron,
// ein neuer Schlüssel macht den alten ungültig, Abschalten löscht ihn.
func TestAdminCron(t *testing.T) {
	e := newAuthEnv(t)
	st := SettingsStore{DB: e.db}
	tok := e.login(t, reqOpt{})
	csrf := e.csrf(t, tok)
	cmdRe := regexp.MustCompile(`X-Styrixa-Cron-Token: ([A-Za-z0-9_-]+)&#39; https://example\.at/cron`)
	create := func() string {
		t.Helper()
		w := e.req("POST", PathSite+"/cron", url.Values{"csrf": {csrf}}, reqOpt{cookie: tok})
		m := cmdRe.FindStringSubmatch(w.Body.String())
		if w.Code != 200 || m == nil || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("erzeugen: %d %q\n%s", w.Code, w.Header().Get("Cache-Control"), w.Body.String())
		}
		return m[1]
	}
	if b := e.req("GET", PathSite, nil, reqOpt{cookie: tok}).Body.String(); !strings.Contains(b, "Noch kein Cron-Aufruf eingerichtet") {
		t.Errorf("Ausgangszustand\n%s", b)
	}
	if w := e.req("POST", PathSite+"/cron", url.Values{"csrf": {"falsch"}}, reqOpt{cookie: tok}); w.Code != 403 {
		t.Errorf("ohne CSRF: %d", w.Code)
	}
	first := create()
	hash, _ := st.Get(context.Background(), KeyCronTokenHash)
	if hash == "" || strings.Contains(hash, first) {
		t.Fatalf("gespeichert: %q", hash)
	}
	j := &Jobs{Deps: Deps{DB: e.db, Settings: st}}
	mux := http.NewServeMux()
	j.Mount(mux)
	cron := func(token string) int {
		r := httptest.NewRequest("GET", PathCron, nil)
		r.Header.Set(CronTokenHeader, token)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	if c := cron(first); c != 200 {
		t.Errorf("Cron mit Schlüssel: %d", c)
	}
	b := e.req("GET", PathSite, nil, reqOpt{cookie: tok}).Body.String()
	if strings.Contains(b, first) || !strings.Contains(b, "Ein Cron-Schlüssel ist eingerichtet") {
		t.Errorf("Schlüssel erneut angezeigt oder Status fehlt\n%s", b)
	}
	second := create()
	if c := cron(first); c != 404 || cron(second) != 200 {
		t.Errorf("alter Schlüssel %d, neuer %d", c, cron(second))
	}
	if w := e.req("POST", PathSite+"/cron", url.Values{"csrf": {csrf}, "off": {"1"}}, reqOpt{cookie: tok}); w.Code != 303 || cron(second) != 404 {
		t.Errorf("abschalten: %d, Cron %d", w.Code, cron(second))
	}
	if _, err := e.db.Exec(`UPDATE core_users SET role = ?`, RoleEditor); err != nil {
		t.Fatal(err)
	}
	if w := e.req("POST", PathSite+"/cron", url.Values{"csrf": {csrf}}, reqOpt{cookie: tok}); w.Code != 403 {
		t.Errorf("Editor: %d", w.Code)
	}
}
