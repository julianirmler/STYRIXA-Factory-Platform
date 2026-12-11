package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var testParams = Argon2Params{Memory: 64, Time: 1, Threads: 1}

const testPassword = "richtig-langes-passwort"

var testSecret = []byte("12345678901234567890")

type clock struct{ t time.Time }

func (c *clock) now() time.Time            { return c.t }
func (c *clock) add(d time.Duration)       { c.t = c.t.Add(d) }
func (c *clock) code(secret []byte) string { return CodeAt(secret, c.t) }

func newTestService(t *testing.T, env string) (*Service, *clock, string) {
	t.Helper()
	dir := t.TempDir()
	a := &Account{Name: "admin", Hash: HashPassword(testPassword, testParams), TOTPSecret: testSecret}
	if err := SaveAccount(dir, a); err != nil {
		t.Fatal(err)
	}
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	s := New(env, dir, a)
	s.Now = c.now
	return s, c, dir
}

func testHandler(s *Service) http.Handler {
	mux := http.NewServeMux()
	s.Routes(mux)
	mux.HandleFunc("GET /api/catalog", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("katalog")) })
	return s.Require(mux)
}

type loginReq struct{ Name, Password, Code string }

func login(h http.Handler, remote string, l loginReq, hdr map[string]string) *httptest.ResponseRecorder {
	b, _ := json.Marshal(map[string]string{"name": l.Name, "password": l.Password, "code": l.Code})
	r := httptest.NewRequest("POST", PathLogin, strings.NewReader(string(b)))
	r.RemoteAddr = remote
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func get(h http.Handler, path string, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func sessionCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == CookieName {
			return c
		}
	}
	t.Fatalf("kein Sitzungs-Cookie (Status %d: %s)", rec.Code, rec.Body)
	return nil
}

func TestPasswordHash(t *testing.T) {
	h := HashPassword("geheim", testParams)
	if !strings.HasPrefix(h, "$argon2id$v=19$m=64,t=1,p=1$") {
		t.Fatalf("Format: %s", h)
	}
	if HashPassword("geheim", testParams) == h {
		t.Error("gleicher Hash ohne neues Salt")
	}
	for _, tc := range []struct {
		hash, pw string
		ok       bool
	}{
		{h, "geheim", true},
		{h, "Geheim", false},
		{h, "", false},
		{"$argon2i$v=19$m=64,t=1,p=1$AAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAA", "geheim", false},
		{"kaputt", "geheim", false},
		{strings.Replace(h, "p=1", "p=0", 1), "geheim", false},
	} {
		if got := VerifyPassword(tc.hash, tc.pw); got != tc.ok {
			t.Errorf("%q/%q: %v, erwartet %v", tc.hash, tc.pw, got, tc.ok)
		}
	}
	if d := DefaultArgon2; d.Memory != 64*1024 || d.Time != 3 || d.Threads != 4 {
		t.Errorf("Standard-Parameter %+v (RFC 9106: 64 MiB, t=3, p=4)", d)
	}
}

func TestLoadAccount(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadAccount(dir); !errors.Is(err, ErrNoAccount) {
		t.Fatalf("ohne Datei: %v", err)
	}
	a := &Account{Name: "admin", Hash: HashPassword("x", testParams), TOTPSecret: testSecret}
	if err := SaveAccount(dir, a); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(filepath.Join(dir, AccountFile))
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("Rechte %o, erwartet 600", st.Mode().Perm())
	}
	if got, err := LoadAccount(dir); err != nil || got.Name != "admin" {
		t.Fatalf("laden: %v", err)
	}
	os.Chmod(filepath.Join(dir, AccountFile), 0o644)
	if _, err := LoadAccount(dir); err == nil || !strings.Contains(err.Error(), "0600") {
		t.Fatalf("lesbar für andere: %v", err)
	}
}

func TestCreateAdmin(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	newSecretFn = func() []byte { return append([]byte(nil), testSecret...) }
	t.Cleanup(func() { newSecretFn = newSecret })
	secrets := func(vals ...string) func(string) (string, error) {
		return func(string) (string, error) {
			if len(vals) == 0 {
				return "", errors.New("keine Eingabe")
			}
			v := vals[0]
			vals = vals[1:]
			return v, nil
		}
	}
	good := CodeAt(testSecret, now)
	for _, tc := range []struct {
		name    string
		user    string
		pw      []string
		in      string
		replace bool
		exists  bool
		wantErr string
	}{
		{"ok", "admin", []string{testPassword, testPassword}, good + "\n", false, false, ""},
		{"Code mit Leerzeichen", "admin", []string{testPassword, testPassword}, good[:3] + " " + good[3:] + "\n", false, false, ""},
		{"zweiter Versuch", "admin", []string{testPassword, testPassword}, "000000\n" + good + "\n", false, false, ""},
		{"Code dreimal falsch", "admin", []string{testPassword, testPassword}, "1\n2\n3\n", false, false, "dreimal"},
		{"kein Code", "admin", []string{testPassword, testPassword}, "", false, false, "keine Bestätigung"},
		{"zu kurz", "admin", []string{"kurz", "kurz"}, good + "\n", false, false, "zu kurz"},
		{"Wiederholung falsch", "admin", []string{testPassword, testPassword + "x"}, good + "\n", false, false, "nicht überein"},
		{"Name ungültig", "ad min", []string{testPassword, testPassword}, good + "\n", false, false, "Benutzername"},
		{"existiert", "admin", []string{testPassword, testPassword}, good + "\n", false, true, "bereits"},
		{"ersetzen", "admin", []string{testPassword, testPassword}, good + "\n", true, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.exists {
				SaveAccount(dir, &Account{Name: "alt", Hash: HashPassword("x", testParams), TOTPSecret: testSecret})
				os.WriteFile(filepath.Join(dir, SessionFile), []byte(`{}`), 0o600)
			}
			var out strings.Builder
			err := CreateAdmin(CreateOptions{Dir: dir, Name: tc.user, Replace: tc.replace, Params: testParams,
				In: strings.NewReader(tc.in), Out: &out, ReadSecret: secrets(tc.pw...), Now: func() time.Time { return now }})
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("Fehler %v, erwartet %q", err, tc.wantErr)
				}
				if a, _ := LoadAccount(dir); a != nil && !tc.exists {
					t.Fatal("Konto trotz Fehler gespeichert")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			a, err := LoadAccount(dir)
			if err != nil || a.Name != tc.user || !VerifyPassword(a.Hash, testPassword) || string(a.TOTPSecret) != string(testSecret) {
				t.Fatalf("Konto: %+v %v", a, err)
			}
			if strings.Contains(out.String(), testPassword) {
				t.Error("Passwort in der Ausgabe")
			}
			if !strings.Contains(out.String(), "GEZD GNBV") || !strings.Contains(out.String(), "█") {
				t.Errorf("Schlüssel oder QR fehlt:\n%s", out.String())
			}
			if _, err := os.Stat(filepath.Join(dir, SessionFile)); !errors.Is(err, os.ErrNotExist) {
				t.Error("Sitzungen nach dem Zurücksetzen nicht gelöscht")
			}
		})
	}
}

func TestLoginAndSession(t *testing.T) {
	s, c, dir := newTestService(t, EnvProd)
	h := testHandler(s)

	if rec := get(h, "/api/catalog", nil); rec.Code != 401 || !strings.Contains(rec.Body.String(), `"env":"prod"`) {
		t.Fatalf("ohne Sitzung: %d %s", rec.Code, rec.Body)
	}
	if rec := get(h, PathSession, nil); rec.Code != 401 {
		t.Fatalf("/api/session ohne Sitzung: %d", rec.Code)
	}
	if rec := get(h, "/api/catalog", &http.Cookie{Name: CookieName, Value: "erfunden"}); rec.Code != 401 {
		t.Fatalf("erfundene Sitzung: %d", rec.Code)
	}

	rec := login(h, "203.0.113.5:1234", loginReq{"admin", testPassword, c.code(testSecret)}, nil)
	if rec.Code != 200 {
		t.Fatalf("Anmeldung: %d %s", rec.Code, rec.Body)
	}
	ck := sessionCookie(t, rec)
	if !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteStrictMode || ck.MaxAge != 12*3600 || ck.Path != "/" || len(ck.Value) < 40 {
		t.Fatalf("Cookie: %+v", ck)
	}
	if rec := get(h, "/api/catalog", ck); rec.Code != 200 {
		t.Fatalf("mit Sitzung: %d", rec.Code)
	}
	if rec := get(h, PathSession, ck); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"user":"admin"`) {
		t.Fatalf("/api/session: %d %s", rec.Code, rec.Body)
	}

	// Gespeichert wird nur der Hash der ID, Datei 0600.
	raw, _ := os.ReadFile(filepath.Join(dir, SessionFile))
	st, _ := os.Stat(filepath.Join(dir, SessionFile))
	if strings.Contains(string(raw), ck.Value) || !strings.Contains(string(raw), hashID(ck.Value)) || st.Mode().Perm() != 0o600 {
		t.Fatalf("sessions.json (%o): %s", st.Mode().Perm(), raw)
	}
	// Neustart übernimmt die Sitzung.
	s2 := New(EnvProd, dir, s.Account)
	s2.Now = c.now
	if !s2.Valid(ck.Value) {
		t.Fatal("Sitzung nach Neustart verloren")
	}

	// Derselbe Code gilt nicht zweimal.
	if rec := login(h, "203.0.113.5:1234", loginReq{"admin", testPassword, c.code(testSecret)}, nil); rec.Code != 401 {
		t.Fatalf("Code doppelt verwendet: %d", rec.Code)
	}

	// Ablauf nach 12 Stunden.
	c.add(12*time.Hour - time.Second)
	if rec := get(h, "/api/catalog", ck); rec.Code != 200 {
		t.Fatalf("vor Ablauf: %d", rec.Code)
	}
	c.add(time.Second)
	if rec := get(h, "/api/catalog", ck); rec.Code != 401 {
		t.Fatalf("nach 12 h: %d", rec.Code)
	}

	// Abmelden löscht die Sitzung.
	c.add(time.Minute)
	ck = sessionCookie(t, login(h, "203.0.113.5:1234", loginReq{"admin", testPassword, c.code(testSecret)}, nil))
	r := httptest.NewRequest("POST", PathLogout, nil)
	r.AddCookie(ck)
	out := httptest.NewRecorder()
	h.ServeHTTP(out, r)
	if out.Code != 204 || sessionCookie(t, out).MaxAge >= 0 {
		t.Fatalf("Abmelden: %d %v", out.Code, out.Result().Cookies())
	}
	if rec := get(h, "/api/catalog", ck); rec.Code != 401 {
		t.Fatalf("nach Abmelden: %d", rec.Code)
	}
	if s.Valid(ck.Value) || New(EnvProd, dir, s.Account).Valid(ck.Value) {
		t.Fatal("Sitzung nach Abmelden noch gültig (Speicher oder Datei)")
	}
}

func TestLoginFailures(t *testing.T) {
	s, c, _ := newTestService(t, EnvTest)
	h := testHandler(s)
	for _, tc := range []struct {
		name string
		req  loginReq
	}{
		{"falscher Name", loginReq{"root", testPassword, ""}},
		{"falsches Passwort", loginReq{"admin", "falsch", ""}},
		{"falscher Code", loginReq{"admin", testPassword, "000000"}},
		{"ohne Code", loginReq{"admin", testPassword, "-"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s.mu.Lock()
			s.acctFails, s.ipFails = nil, map[string][]time.Time{}
			s.mu.Unlock()
			req := tc.req
			if req.Code == "" {
				req.Code = c.code(testSecret)
			}
			rec := login(h, "203.0.113.7:1", req, nil)
			if rec.Code != 401 || !strings.Contains(rec.Body.String(), "Benutzername, Passwort oder Code") {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
			if len(rec.Result().Cookies()) != 0 {
				t.Fatal("Cookie trotz Fehler")
			}
		})
	}
}

// Abnahme F.1: nach 5 Fehlversuchen 15 Minuten gesperrt – auch mit richtigen Daten.
func TestLockout(t *testing.T) {
	s, c, _ := newTestService(t, EnvTest)
	h := testHandler(s)
	ips := []string{"203.0.113.1:1", "203.0.113.2:1", "203.0.113.3:1", "203.0.113.4:1", "203.0.113.5:1"}
	for i, ip := range ips { // verschiedene IPs: das Konto zählt trotzdem
		if rec := login(h, ip, loginReq{"admin", "falsch", "000000"}, nil); rec.Code != 401 {
			t.Fatalf("Versuch %d: %d", i+1, rec.Code)
		}
	}
	good := func() int {
		return login(h, "198.51.100.9:1", loginReq{"admin", testPassword, c.code(testSecret)}, nil).Code
	}
	if code := good(); code != 429 {
		t.Fatalf("gesperrt erwartet, bekommen %d", code)
	}
	c.add(14 * time.Minute)
	if code := good(); code != 429 {
		t.Fatalf("nach 14 Min.: %d", code)
	}
	c.add(time.Minute)
	if code := good(); code != 200 {
		t.Fatalf("nach 15 Min.: %d", code)
	}

	// 4 Fehlversuche, dann Erfolg → Zähler zurückgesetzt.
	c.add(time.Minute)
	for i := 0; i < 4; i++ {
		login(h, "203.0.113.1:1", loginReq{"admin", "falsch", "000000"}, nil)
	}
	if code := good(); code != 200 {
		t.Fatalf("5. Versuch richtig: %d", code)
	}
	if rec := login(h, "203.0.113.1:1", loginReq{"admin", "falsch", "000000"}, nil); rec.Code != 401 {
		t.Fatalf("nach Erfolg zählt neu: %d", rec.Code)
	}
}

// Rate-Limit je IP: 10 Fehlversuche in 15 Minuten, unabhängig von der Kontosperre.
func TestIPRateLimit(t *testing.T) {
	s, c, _ := newTestService(t, EnvTest)
	h := testHandler(s)
	attempt := func(remote string, hdr map[string]string) int {
		s.mu.Lock()
		s.lockedUntil, s.acctFails = time.Time{}, nil // Kontosperre hier ausblenden
		s.mu.Unlock()
		return login(h, remote, loginReq{"admin", "falsch", "000000"}, hdr).Code
	}
	proxy := func(ip string) map[string]string { return map[string]string{"X-Forwarded-For": "1.2.3.4, " + ip} }
	for i := 0; i < IPLimit; i++ {
		if code := attempt("127.0.0.1:5000", proxy("203.0.113.50")); code != 401 {
			t.Fatalf("Versuch %d: %d", i+1, code)
		}
	}
	if code := attempt("127.0.0.1:5000", proxy("203.0.113.50")); code != 429 {
		t.Fatalf("über dem Limit: %d", code)
	}
	// Andere IP hinter dem Proxy: eigenes Kontingent. Der linke XFF-Eintrag
	// (vom Client gesetzt) zählt nicht.
	if code := attempt("127.0.0.1:5000", proxy("203.0.113.51")); code != 401 {
		t.Fatalf("andere IP: %d", code)
	}
	if code := attempt("127.0.0.1:5000", map[string]string{"X-Forwarded-For": "203.0.113.50, 203.0.113.52"}); code != 401 {
		t.Fatalf("gefälschter linker Eintrag: %d", code)
	}
	// Direkter Client (nicht Loopback): X-Forwarded-For wird ignoriert.
	for i := 0; i < IPLimit; i++ {
		attempt("198.51.100.7:1", proxy(fmt.Sprintf("203.0.113.%d", 100+i)))
	}
	if code := attempt("198.51.100.7:1", proxy("203.0.113.99")); code != 429 {
		t.Fatalf("XFF von außen darf das Limit nicht umgehen: %d", code)
	}
	c.add(IPWindow)
	if code := attempt("127.0.0.1:5000", proxy("203.0.113.50")); code != 401 {
		t.Fatalf("nach dem Fenster: %d", code)
	}
}

func TestClientIPAndHTTPS(t *testing.T) {
	for _, tc := range []struct {
		remote, xff, proto string
		ip                 string
		https              bool
	}{
		{"203.0.113.1:1", "", "", "203.0.113.1", false},
		{"203.0.113.1:1", "198.51.100.1", "https", "203.0.113.1", false},
		{"127.0.0.1:1", "", "", "127.0.0.1", false},
		{"127.0.0.1:1", "198.51.100.1", "https", "198.51.100.1", true},
		{"127.0.0.1:1", "10.0.0.1, 198.51.100.2", "http", "198.51.100.2", false},
		{"[::1]:1", "2001:db8::1", "HTTPS", "2001:db8::1", true},
		{"127.0.0.1:1", "kein-ip", "", "127.0.0.1", false},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.remote
		if tc.xff != "" {
			r.Header.Set("X-Forwarded-For", tc.xff)
		}
		if tc.proto != "" {
			r.Header.Set("X-Forwarded-Proto", tc.proto)
		}
		if got := ClientIP(r); got != tc.ip {
			t.Errorf("%+v: IP %s", tc, got)
		}
		if got := IsHTTPS(r); got != tc.https {
			t.Errorf("%+v: HTTPS %v", tc, got)
		}
	}
}

func TestLocalNeedsNoLogin(t *testing.T) {
	s := New(EnvLocal, t.TempDir(), nil)
	h := testHandler(s)
	if rec := get(h, "/api/catalog", nil); rec.Code != 200 {
		t.Fatalf("local: %d", rec.Code)
	}
	if rec := get(h, PathSession, nil); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"env":"local"}` {
		t.Fatalf("local /api/session: %d %s", rec.Code, rec.Body)
	}
	if rec := login(h, "127.0.0.1:1", loginReq{"a", "b", "c"}, nil); rec.Code != 404 {
		t.Fatalf("local Login: %d", rec.Code)
	}
}

func TestSessionLimit(t *testing.T) {
	s, c, _ := newTestService(t, EnvProd)
	var ids []string
	for i := 0; i < maxSessions+5; i++ {
		c.add(time.Second)
		ids = append(ids, s.newSession())
	}
	if len(s.sessions) != maxSessions || s.Valid(ids[0]) || !s.Valid(ids[len(ids)-1]) {
		t.Fatalf("%d Sitzungen, älteste gültig: %v", len(s.sessions), s.Valid(ids[0]))
	}
}
