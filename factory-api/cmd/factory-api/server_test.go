package main

import (
	"bytes"
	"context"
	"encoding/base32"
	"encoding/json"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/julianirmler/styrixa-factory-platform/factory-api/internal/auth"
	"github.com/julianirmler/styrixa-factory-platform/factory-api/internal/catalog"
	"github.com/julianirmler/styrixa-factory-platform/factory-api/internal/deploy"
	"github.com/julianirmler/styrixa-factory-platform/factory-api/internal/deploy/testkey"
)

const (
	testPassword = "f1-passwort-nie-im-log"
	deployPass   = "deploy-passwort-nie-im-log"
	deployKey    = "-----BEGIN OPENSSH PRIVATE KEY-----\nschluessel-nie-im-log\n-----END OPENSSH PRIVATE KEY-----"
)

var testSecret = []byte("f1-totp-geheimnis-20")

type memStore map[string]deploy.Artifact

func (m memStore) Artifact(_ context.Context, id string) (deploy.Artifact, error) {
	a, ok := m[id]
	if !ok {
		return a, catalog.ErrNotFound
	}
	return a, nil
}

// testConfig legt ein Admin-Konto an (kleine argon2-Parameter) und liefert
// eine Konfiguration ohne Netzzugriff.
func testConfig(t *testing.T, env string) config {
	t.Helper()
	dir := t.TempDir()
	if err := auth.SaveAccount(dir, &auth.Account{Name: "admin", Hash: auth.HashPassword(testPassword, auth.Argon2Params{Memory: 64, Time: 1, Threads: 1}), TOTPSecret: testSecret}); err != nil {
		t.Fatal(err)
	}
	return config{env: env, addr: "127.0.0.1:0", repo: "x/y", cache: filepath.Join(dir, "cache"), data: dir,
		store: memStore{"core_linux_amd64": {Name: "k", GOOS: "linux", GOARCH: "amd64", BinaryPath: "/dev/null"}}}
}

func mustServer(t *testing.T, cfg config) *server {
	t.Helper()
	s, err := newServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// apiRoutes: alle Routen unter /api/ (Methode, Beispielpfad). Kommt eine neue
// Route dazu, gehört sie hier hinein – der Test prüft, dass sie geschützt ist.
var apiRoutes = []struct{ method, path string }{
	{"GET", "/api/catalog"},
	{"GET", "/api/packages/select?modules=media&target=linux/amd64"},
	{"GET", "/api/packages/core_linux_amd64/download"},
	{"POST", "/api/packages/core_linux_amd64/deploy"},
	{"POST", "/api/builds"},
	{"GET", "/api/builds/media"},
	{"GET", "/api/session"},
	{"GET", "/api/news"},
	{"GET", "/api/gibt-es-nicht"},
	{"GET", "/api"},
}

func do(h http.Handler, method, path string, body string, cookie *http.Cookie, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:40000"
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

// Abnahme F.1: In test und prod antworten alle /api/*-Routen ohne gültige
// Sitzung mit 401; ausgenommen sind Anmeldung, Abmeldung und /healthz.
func TestAPIRequiresSession(t *testing.T) {
	for _, env := range []string{auth.EnvTest, auth.EnvProd} {
		t.Run(env, func(t *testing.T) {
			h := mustServer(t, testConfig(t, env)).handler
			for _, rt := range apiRoutes {
				rec := do(h, rt.method, rt.path, `{}`, nil, nil)
				if rec.Code != 401 {
					t.Errorf("%s %s: %d, erwartet 401", rt.method, rt.path, rec.Code)
				}
				rec = do(h, rt.method, rt.path, `{}`, &http.Cookie{Name: auth.CookieName, Value: "erfunden"}, nil)
				if rec.Code != 401 {
					t.Errorf("%s %s mit falscher Sitzung: %d", rt.method, rt.path, rec.Code)
				}
			}
			if rec := do(h, "GET", "/healthz", "", nil, nil); rec.Code != 200 {
				t.Errorf("/healthz: %d", rec.Code)
			}
			if rec := do(h, "POST", auth.PathLogin, `{"name":"admin","password":"x","code":"1"}`, nil, nil); rec.Code != 401 || !strings.Contains(rec.Body.String(), "Benutzername") {
				t.Errorf("Login erreichbar: %d %s", rec.Code, rec.Body)
			}
			if rec := do(h, "POST", auth.PathLogout, "", nil, nil); rec.Code != 204 {
				t.Errorf("Logout erreichbar: %d", rec.Code)
			}
		})
	}
}

// --env local verhält sich wie bisher: keine Anmeldung.
func TestLocalUnchanged(t *testing.T) {
	cfg := testConfig(t, auth.EnvLocal)
	os.Remove(filepath.Join(cfg.data, auth.AccountFile)) // local braucht kein Konto
	h := mustServer(t, cfg).handler
	rec := do(h, "POST", "/api/packages/core_linux_amd64/deploy", `{"target":{"method":"ssh","host":"x","user":"a;b"}}`, nil, nil)
	if rec.Code != 422 {
		t.Fatalf("Deploy ohne Anmeldung in local: %d", rec.Code)
	}
	if rec := do(h, "GET", "/api/session", "", nil, nil); rec.Code != 200 {
		t.Fatalf("/api/session: %d", rec.Code)
	}
	rec = do(h, "GET", "/healthz", "", nil, nil)
	if rec.Header().Get("Strict-Transport-Security") != "" || rec.Header().Get("X-Robots-Tag") != "" {
		t.Error("HSTS/noindex in local")
	}
	if rec := do(h, "GET", "/robots.txt", "", nil, nil); rec.Code != 404 {
		t.Errorf("robots.txt in local: %d", rec.Code)
	}
}

func TestStartRefused(t *testing.T) {
	for _, tc := range []struct {
		name string
		mod  func(*config)
		want string
	}{
		{"test ohne Konto", func(c *config) { os.Remove(filepath.Join(c.data, auth.AccountFile)) }, "kein Admin-Konto"},
		{"prod ohne Konto", func(c *config) { c.env = auth.EnvProd; os.Remove(filepath.Join(c.data, auth.AccountFile)) }, "kein Admin-Konto"},
		{"test mit Build-Token", func(c *config) { c.buildToken = "github_pat_x" }, "STYRIXA_BUILD_TOKEN"},
		{"test öffentlich", func(c *config) { c.addr = "0.0.0.0:8091" }, "127.0.0.1"},
		{"prod öffentlich", func(c *config) { c.env = auth.EnvProd; c.addr = ":8090" }, "127.0.0.1"},
		{"Konto für alle lesbar", func(c *config) { os.Chmod(filepath.Join(c.data, auth.AccountFile), 0o644) }, "0600"},
		{"unbekannte Betriebsart", func(c *config) { c.env = "staging" }, "erlaubt sind"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testConfig(t, auth.EnvTest)
			tc.mod(&cfg)
			_, err := newServer(cfg)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Fehler %v, erwartet %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "github_pat_x") {
				t.Fatal("Token in der Fehlermeldung")
			}
		})
	}
	// Erlaubt: prod mit Token (Build bei Bedarf), local mit Token und ohne Konto.
	cfg := testConfig(t, auth.EnvProd)
	cfg.buildToken = "github_pat_x"
	if s := mustServer(t, cfg); s.catalog.Builder == nil {
		t.Error("prod mit Token ohne Build bei Bedarf")
	}
	cfg = testConfig(t, auth.EnvTest)
	if s := mustServer(t, cfg); s.catalog.Builder != nil {
		t.Error("test mit Build bei Bedarf")
	}
}

func TestSecurityHeaders(t *testing.T) {
	for _, env := range []string{auth.EnvLocal, auth.EnvTest, auth.EnvProd} {
		t.Run(env, func(t *testing.T) {
			h := mustServer(t, testConfig(t, env)).handler
			rec := do(h, "GET", "/api/catalog", "", nil, nil)
			hd := rec.Header()
			if hd.Get("Content-Security-Policy") != APICSP || hd.Get("X-Content-Type-Options") != "nosniff" || hd.Get("X-Frame-Options") != "DENY" {
				t.Errorf("Header: %v", hd)
			}
			online := env != auth.EnvLocal
			if (hd.Get("Strict-Transport-Security") != "") != online || (hd.Get("X-Robots-Tag") == "noindex, nofollow") != online {
				t.Errorf("HSTS/noindex nur online: %v", hd)
			}
			if online {
				if rec := do(h, "GET", "/robots.txt", "", nil, nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Disallow: /") {
					t.Errorf("robots.txt: %d %s", rec.Code, rec.Body)
				}
			}
		})
	}
}

// CSRF: Cross-Origin-POST wird vor jeder Verarbeitung abgelehnt.
func TestCrossOriginRejected(t *testing.T) {
	h := mustServer(t, testConfig(t, auth.EnvProd)).handler
	for _, hdr := range []map[string]string{
		{"Sec-Fetch-Site": "cross-site"},
		{"Sec-Fetch-Site": "", "Origin": "https://boese.example"},
	} {
		rec := do(h, "POST", auth.PathLogin, `{}`, nil, hdr)
		if rec.Code != 403 {
			t.Errorf("%v: %d, erwartet 403", hdr, rec.Code)
		}
	}
}

// Abnahme F.1: Passwörter, TOTP-Geheimnisse, Sitzungs-IDs und Deploy-
// Zugangsdaten erscheinen in keinem Log.
func TestNoSecretsInLog(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	log.SetOutput(&buf) // auch Ausgaben über das alte log-Paket
	t.Cleanup(func() { slog.SetDefault(old); log.SetOutput(os.Stderr) })

	// Admin-Konto über den echten Ablauf anlegen; die Terminal-Ausgabe (QR,
	// Schlüssel) ist für den Admin bestimmt und geht nicht ins Log.
	dir := t.TempDir()
	now := time.Now()
	var term bytes.Buffer
	var secret []byte
	in := &lazyCode{now: now, term: &term, secret: &secret}
	err := auth.CreateAdmin(auth.CreateOptions{Dir: dir, Name: "admin", Params: auth.Argon2Params{Memory: 64, Time: 1, Threads: 1},
		In: in, Out: &term, ReadSecret: func(string) (string, error) { return testPassword, nil }, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	acct, _ := auth.LoadAccount(dir)

	cfg := testConfig(t, auth.EnvProd)
	cfg.data = dir
	srv := mustServer(t, cfg)
	srv.auth.Now = func() time.Time { return now.Add(time.Minute) }
	ts := httptest.NewUnstartedServer(srv.handler)
	ts.Config.ErrorLog = log.New(&buf, "", 0)
	ts.Start()
	defer ts.Close()

	post := func(path, body string, cookie *http.Cookie) *http.Response {
		req, _ := http.NewRequest("POST", ts.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		return res
	}
	code := auth.CodeAt(acct.TOTPSecret, now.Add(time.Minute))
	body := func(pw, c string) string {
		b, _ := json.Marshal(map[string]string{"name": "admin", "password": pw, "code": c})
		return string(b)
	}
	if res := post(auth.PathLogin, body(testPassword+"-falsch", "123456"), nil); res.StatusCode != 401 {
		t.Fatalf("Fehl-Login: %d", res.StatusCode)
	}
	res := post(auth.PathLogin, body(testPassword, code), nil)
	if res.StatusCode != 200 {
		t.Fatalf("Login: %d", res.StatusCode)
	}
	var ck *http.Cookie
	for _, c := range res.Cookies() {
		if c.Name == auth.CookieName {
			ck = c
		}
	}
	dbody, _ := json.Marshal(map[string]any{"target": map[string]any{"method": "ftp", "host": "127.0.0.1", "user": "u", "publicUrl": "https://x.at"},
		"password": deployPass, "privateKey": deployKey})
	if res := post("/api/packages/core_linux_amd64/deploy", string(dbody), ck); res.StatusCode != 200 {
		t.Fatalf("Deploy: %d", res.StatusCode)
	}
	dbody, _ = json.Marshal(map[string]any{"target": map[string]any{"method": "ssh", "host": "127.0.0.1", "user": "u", "appPort": 8080, "publicUrl": "https://x.at"},
		"password": deployPass, "privateKey": deployKey})
	post("/api/packages/fehlt_linux_amd64/deploy", string(dbody), ck)
	// D.3: ein echter, im Browser-Format erzeugter Schlüssel (gültig, also parsbar).
	browserKey := testkey.Browser()
	dbody, _ = json.Marshal(map[string]any{"target": map[string]any{"method": "ssh", "host": "127.0.0.1", "user": "u", "appPort": 8080, "publicUrl": "https://x.at"},
		"privateKey": string(browserKey)})
	post("/api/packages/core_linux_amd64/deploy", string(dbody), ck)
	post(auth.PathLogout, "", ck)
	// Nach dem Abmelden: Anfrage mit der alten ID
	post("/api/packages/core_linux_amd64/deploy", string(dbody), ck)
	ts.Close()

	logs := buf.String()
	if !strings.Contains(logs, "factory login failed") || !strings.Contains(logs, "factory login") {
		t.Fatalf("Log unvollständig – Test prüft nichts:\n%s", logs)
	}
	b32 := base32.StdEncoding.WithPadding(base32.NoPadding)
	for name, s := range map[string]string{
		"Passwort":         testPassword,
		"TOTP-Geheimnis":   b32.EncodeToString(acct.TOTPSecret),
		"TOTP-Roh":         string(acct.TOTPSecret),
		"TOTP-Code":        code,
		"Passwort-Hash":    acct.Hash,
		"Sitzungs-ID":      ck.Value,
		"Deploy-Passwort":  deployPass,
		"Deploy-Schlüssel": "schluessel-nie-im-log",
	} {
		if strings.Contains(logs, s) {
			t.Errorf("%s steht im Log:\n%s", name, logs)
		}
	}
	for i, l := range strings.Split(strings.TrimSpace(string(browserKey)), "\n") {
		if !strings.HasPrefix(l, "-----") && strings.Contains(logs, l) {
			t.Errorf("Zeile %d des Browser-Schlüssels steht im Log:\n%s", i, logs)
		}
	}
	if !strings.Contains(term.String(), groupFour(b32.EncodeToString(acct.TOTPSecret))[:9]) {
		t.Error("Schlüssel fehlt in der Terminal-Ausgabe (Test-Aufbau)")
	}
}

// lazyCode liefert beim ersten Lesen den gültigen Code zum Geheimnis, das
// CreateAdmin vorher ins Terminal geschrieben hat.
type lazyCode struct {
	now    time.Time
	term   *bytes.Buffer
	secret *[]byte
	done   bool
}

func (l *lazyCode) Read(p []byte) (int, error) {
	if l.done {
		return 0, io.EOF
	}
	l.done = true
	out := l.term.String()
	i := strings.Index(out, "eingeben: ")
	line := out[i+len("eingeben: "):]
	line = strings.ReplaceAll(line[:strings.Index(line, "\n")], " ", "")
	s, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(line)
	if err != nil {
		return 0, err
	}
	*l.secret = s
	return copy(p, auth.CodeAt(s, l.now)+"\n"), nil
}

func groupFour(s string) string {
	var b strings.Builder
	for i, r := range s {
		if i > 0 && i%4 == 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// F.2: /healthz meldet die Version nur direkt am Server (für das Selbst-Update),
// nicht über den Proxy.
func TestHealthzVersionOnlyDirect(t *testing.T) {
	cfg := testConfig(t, auth.EnvTest)
	cfg.version = "edge-20261213T101500Z-abc1234"
	h := mustServer(t, cfg).handler
	if rec := do(h, "GET", "/healthz", "", nil, nil); rec.Code != 200 || rec.Header().Get("X-Styrixa-Factory-Version") != cfg.version {
		t.Errorf("direkt: %d %q", rec.Code, rec.Header().Get("X-Styrixa-Factory-Version"))
	}
	if rec := do(h, "GET", "/healthz", "", nil, map[string]string{"X-Forwarded-For": "203.0.113.9"}); rec.Header().Get("X-Styrixa-Factory-Version") != "" {
		t.Error("Version über den Proxy sichtbar")
	}
	r := httptest.NewRequest("GET", "/healthz", nil)
	r.RemoteAddr = "203.0.113.9:1234"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Header().Get("X-Styrixa-Factory-Version") != "" {
		t.Error("Version für fremde Adresse sichtbar")
	}
}

// F.2: Neuigkeiten – Testsystem mit „Unveröffentlicht“, Produktiv ohne; nur mit Sitzung.
func TestNewsByEnv(t *testing.T) {
	src := []byte("## [Unveröffentlicht]\n### Neu\n- [Factory] Neuigkeiten\n\n## [v1.0.0] – 2026-12-01\n### Neu\n- [CMS] Seiten\n")
	for _, tt := range []struct {
		env  string
		want int
	}{{auth.EnvTest, 2}, {auth.EnvProd, 1}, {auth.EnvLocal, 2}} {
		cfg := testConfig(t, tt.env)
		cfg.changelog, cfg.version = src, "1.2.3"
		s := mustServer(t, cfg)
		var c *http.Cookie
		if tt.env != auth.EnvLocal {
			c = login(t, s.handler)
		}
		rec := do(s.handler, "GET", "/api/news", "", c, nil)
		var body struct {
			Version  string
			Releases []struct{ Version string }
		}
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &body) != nil || len(body.Releases) != tt.want || body.Version != "1.2.3" {
			t.Errorf("%s: %d %s", tt.env, rec.Code, rec.Body)
		}
	}
}

// F.2: Ohne --ui liefert der Paket-Build das eingebettete UI aus.
func TestBundledUI(t *testing.T) {
	cfg := testConfig(t, auth.EnvLocal)
	cfg.uiFS = fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>STYRIXA Factory</title>")}}
	h := mustServer(t, cfg).handler
	rec := do(h, "GET", "/", "", nil, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "STYRIXA Factory") || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "default-src 'self'") {
		t.Errorf("%d %q %s", rec.Code, rec.Header().Get("Content-Security-Policy"), rec.Body)
	}
}

// login meldet das Test-Konto an und liefert das Sitzungs-Cookie.
func login(t *testing.T, h http.Handler) *http.Cookie {
	t.Helper()
	code := auth.CodeAt(testSecret, time.Now())
	rec := do(h, "POST", auth.PathLogin, `{"name":"admin","password":"`+testPassword+`","code":"`+code+`"}`, nil, nil)
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName {
			return c
		}
	}
	t.Fatalf("Anmeldung: %d %s", rec.Code, rec.Body)
	return nil
}
