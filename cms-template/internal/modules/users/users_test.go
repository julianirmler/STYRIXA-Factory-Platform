package users

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
	"golang.org/x/crypto/bcrypt"
)

const pw = "ein-langes-passwort"

type fakeMail struct {
	mu   sync.Mutex
	sent []string
}

func (f *fakeMail) Send(_ context.Context, to, _, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, to+"\n"+body)
	return nil
}

func (f *fakeMail) SendMessage(ctx context.Context, m core.Message) error {
	return f.Send(ctx, m.To, m.Subject, m.Text)
}

type env struct {
	t     *testing.T
	m     *module
	h     http.Handler
	mu    sync.Mutex
	now   time.Time
	admin int64
}

func (e *env) clock() time.Time { e.mu.Lock(); defer e.mu.Unlock(); return e.now }
func (e *env) advance(d time.Duration) {
	e.mu.Lock()
	e.now = e.now.Add(d)
	e.mu.Unlock()
}

// newEnv baut die Handler-Kette wie main.go: Auth.Require mit Mux, Kern-Admin
// und dieses Modul als SecondFactor/ActivityLogger.
func newEnv(t *testing.T) (*env, *module) {
	t.Helper()
	db, err := core.OpenDB(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e := &env{t: t, now: time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)}
	m := &module{now: e.clock}
	mods := []core.Module{m}
	ctx := context.Background()
	if err := core.Migrate(ctx, db, mods); err != nil {
		t.Fatal(err)
	}
	st := core.SettingsStore{DB: db}
	_ = st.Set(ctx, core.KeySiteURL, "https://example.at")
	_ = st.Set(ctx, core.KeySiteTitle, "Tischlerei Muster")
	hash, _ := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.MinCost)
	res, err := db.Exec(`INSERT INTO core_users (email, password_hash, role) VALUES ('admin@example.at', ?, 'admin')`, string(hash))
	if err != nil {
		t.Fatal(err)
	}
	e.admin, _ = res.LastInsertId()
	auth := &core.Auth{DB: db, Settings: st, BcryptCost: bcrypt.MinCost, Now: e.clock, Mods: mods}
	mux := http.NewServeMux()
	auth.Mount(mux)
	admin, err := core.NewAdmin(db, st, mods)
	if err != nil {
		t.Fatal(err)
	}
	admin.Mount(mux)
	m.Mount(mux, core.Deps{DB: db, Settings: st, Admin: admin, Modules: mods})
	e.m = m
	e.h = auth.Require(mux)
	return e, m
}

// client hält die Cookies einer Browser-Sitzung.
type client struct {
	e       *env
	cookies map[string]string
}

func (e *env) client() *client { return &client{e: e, cookies: map[string]string{}} }

func (c *client) do(method, path string, form url.Values) *httptest.ResponseRecorder {
	var body string
	if form != nil {
		if csrf := c.cookies["csrf"]; csrf != "" && form.Get("csrf") == "" {
			form.Set("csrf", csrf)
		}
		body = form.Encode()
	}
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = "example.at"
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range c.cookies {
		if k != "csrf" {
			r.AddCookie(&http.Cookie{Name: k, Value: v})
		}
	}
	w := httptest.NewRecorder()
	c.e.h.ServeHTTP(w, r)
	for _, ck := range w.Result().Cookies() {
		if ck.MaxAge < 0 {
			delete(c.cookies, ck.Name)
		} else {
			c.cookies[ck.Name] = ck.Value
		}
	}
	// CSRF-Token aus dem Layout (hx-headers) merken.
	if m := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(w.Body.String()); m != nil {
		c.cookies["csrf"] = m[1]
	}
	return w
}

func (c *client) login(email, password string) *httptest.ResponseRecorder {
	return c.do("POST", core.PathLogin, url.Values{"email": {email}, "password": {password}})
}

func secretOf(t *testing.T, e *env, uid int64) []byte {
	t.Helper()
	var s []byte
	if err := e.m.d.DB.QueryRow(`SELECT secret FROM users_totp WHERE user_id = ?`, uid).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func (e *env) code(secret []byte) string { return hotp(secret, uint64(totpStep(e.clock())), 6) }

func (e *env) actions(t *testing.T) string {
	t.Helper()
	rows, err := e.m.d.DB.Query(`SELECT action FROM users_activity ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		rows.Scan(&a)
		out = append(out, a)
	}
	return strings.Join(out, " ")
}

// Abnahme 4.4: Admin muss 2FA einrichten; danach Anmeldung nur mit gültigem
// Code, kein Code zweimal, Wiederherstellungscodes einmalig; alles im Protokoll.
func TestTwoFactorLifecycle(t *testing.T) {
	e, _ := newEnv(t)
	c := e.client()
	if w := c.login("admin@example.at", pw); w.Code != http.StatusSeeOther {
		t.Fatalf("Login: %d", w.Code)
	}
	if w := c.do("GET", PathUsers, nil); w.Code != http.StatusSeeOther || w.Header().Get("Location") != PathTwoFA {
		t.Fatalf("keine Pflicht-Einrichtung: %d %s", w.Code, w.Header().Get("Location"))
	}
	w := c.do("GET", PathTwoFA, nil)
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "<svg ") || !strings.Contains(body, "otpauth://totp/Tischlerei%20Muster:admin@example.at") ||
		w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Einrichtungsseite: %d %q\n%s", w.Code, w.Header().Get("Cache-Control"), body)
	}
	secret := secretOf(t, e, e.admin)
	if w := c.do("POST", PathTwoFA, url.Values{"code": {"000000"}}); w.Code != 400 {
		t.Fatalf("falscher Code bei der Einrichtung: %d", w.Code)
	}
	w = c.do("POST", PathTwoFA, url.Values{"code": {e.code(secret)}})
	codes := regexp.MustCompile(`<li><code>([a-z2-7]{5}-[a-z2-7]{5})</code></li>`).FindAllStringSubmatch(w.Body.String(), -1)
	if w.Code != 200 || len(codes) != 10 {
		t.Fatalf("Bestätigen: %d, %d Codes", w.Code, len(codes))
	}
	if w := c.do("GET", PathUsers, nil); w.Code != 200 {
		t.Fatalf("Benutzerliste nach Einrichtung: %d", w.Code)
	}
	if w := c.do("POST", core.PathLogout, url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("Logout: %d", w.Code)
	}

	// Anmelden: derselbe Code (gleicher Zeitschritt) gilt nicht noch einmal.
	c = e.client()
	if w := c.login("admin@example.at", pw); w.Header().Get("Location") != core.PathLoginCode || c.cookies[core.SessionCookie] != "" {
		t.Fatalf("Login mit 2FA: %d %s", w.Code, w.Header().Get("Location"))
	}
	if w := c.do("POST", core.PathLoginCode, url.Values{"code": {e.code(secret)}}); w.Code != 401 {
		t.Fatalf("Code wiederverwendet: %d", w.Code)
	}
	e.advance(30 * time.Second)
	if w := c.do("POST", core.PathLoginCode, url.Values{"code": {e.code(secret)}}); w.Code != http.StatusSeeOther || c.cookies[core.SessionCookie] == "" {
		t.Fatalf("Login mit neuem Code: %d", w.Code)
	}

	// Wiederherstellungscode: einmal gültig, Groß-/Kleinschreibung egal.
	rc := strings.ToUpper(codes[0][1])
	for i, want := range []int{http.StatusSeeOther, 401} {
		c := e.client()
		c.login("admin@example.at", pw)
		if w := c.do("POST", core.PathLoginCode, url.Values{"code": {rc}}); w.Code != want {
			t.Fatalf("Wiederherstellungscode Versuch %d: %d", i+1, w.Code)
		}
	}
	want := "login 2fa_enabled logout login_2fa_failed login recovery_used login login_2fa_failed"
	if got := e.actions(t); got != want {
		t.Errorf("Protokoll\n%s\nerwartet\n%s", got, want)
	}

	// Admins können 2FA nicht abschalten.
	if w := c.do("POST", PathTwoFA+"/aus", url.Values{"code": {e.code(secret)}}); w.Code != http.StatusForbidden {
		t.Fatalf("Admin schaltet 2FA ab: %d", w.Code)
	}
}

// adminClient: angemeldeter Admin mit eingerichteter 2FA.
func adminClient(t *testing.T, e *env) *client {
	t.Helper()
	c := e.client()
	c.login("admin@example.at", pw)
	c.do("GET", PathTwoFA, nil)
	if w := c.do("POST", PathTwoFA, url.Values{"code": {e.code(secretOf(t, e, e.admin))}}); w.Code != 200 {
		t.Fatalf("2FA einrichten: %d", w.Code)
	}
	return c
}

func userID(t *testing.T, e *env, email string) int64 {
	t.Helper()
	var id int64
	if err := e.m.d.DB.QueryRow(`SELECT id FROM core_users WHERE email = ?`, email).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestInviteRolesAndProtection(t *testing.T) {
	e, m := newEnv(t)
	c := adminClient(t, e)

	// Ohne Mailversand: Link einmal anzeigen.
	w := c.do("POST", PathUsers, url.Values{"email": {"autor@example.at"}, "role": {core.RoleAuthor}})
	link := regexp.MustCompile(`https://example\.at/admin/passwort-neu\?token=[A-Za-z0-9_%-]+`).FindString(w.Body.String())
	if w.Code != 200 || link == "" {
		t.Fatalf("Einladung: %d\n%s", w.Code, w.Body)
	}
	for _, tc := range []url.Values{
		{"email": {"autor@example.at"}, "role": {core.RoleAuthor}}, // doppelt
		{"email": {"keine-mail"}, "role": {core.RoleAuthor}},
		{"email": {"x@example.at"}, "role": {"chef"}},
	} {
		if w := c.do("POST", PathUsers, tc); w.Code != 400 {
			t.Errorf("%v: %d", tc, w.Code)
		}
	}
	// Mit Mailversand: Link per Mail, nicht auf der Seite.
	fm := &fakeMail{}
	m.mail = fm
	w = c.do("POST", PathUsers, url.Values{"email": {"redaktion@example.at"}, "role": {core.RoleEditor}})
	if w.Code != 200 || strings.Contains(w.Body.String(), "passwort-neu?token") || len(fm.sent) != 1 || !strings.Contains(fm.sent[0], "/admin/passwort-neu?token=") {
		t.Fatalf("Einladung per Mail: %d %v", w.Code, fm.sent)
	}

	// Autor legt sein Passwort fest und meldet sich an (ohne 2FA-Pflicht).
	tok, _ := url.QueryUnescape(strings.TrimPrefix(link, "https://example.at/admin/passwort-neu?token="))
	a := e.client()
	if w := a.do("POST", core.PathReset, url.Values{"token": {tok}, "password": {"autor-passwort-1"}, "password2": {"autor-passwort-1"}}); w.Code != 200 {
		t.Fatalf("Passwort festlegen: %d", w.Code)
	}
	if w := a.login("autor@example.at", "autor-passwort-1"); w.Header().Get("Location") != "/admin" {
		t.Fatalf("Autor-Login: %d %s", w.Code, w.Header().Get("Location"))
	}
	if w := a.do("GET", PathUsers, nil); w.Code != http.StatusForbidden {
		t.Errorf("Autor sieht Benutzerliste: %d", w.Code)
	}
	if w := a.do("GET", PathActivity, nil); w.Code != http.StatusForbidden {
		t.Errorf("Autor sieht Protokoll: %d", w.Code)
	}
	if w := a.do("GET", PathTwoFA, nil); w.Code != 200 {
		t.Errorf("Autor ohne Zugang zur eigenen 2FA: %d", w.Code)
	}
	// Autor richtet 2FA ein und schaltet sie mit Code wieder ab.
	aid := userID(t, e, "autor@example.at")
	a.do("POST", PathTwoFA, url.Values{"code": {e.code(secretOf(t, e, aid))}})
	e.advance(30 * time.Second)
	if w := a.do("POST", PathTwoFA+"/aus", url.Values{"code": {"123"}}); w.Code != 400 {
		t.Errorf("Abschalten ohne gültigen Code: %d", w.Code)
	}
	if w := a.do("POST", PathTwoFA+"/aus", url.Values{"code": {e.code(secretOf(t, e, aid))}}); w.Code != 200 {
		t.Errorf("Abschalten: %d", w.Code)
	}

	// Rolle ändern meldet das Konto ab und wird protokolliert.
	if w := c.do("POST", PathUsers+"/"+itoa(aid)+"/role", url.Values{"role": {core.RoleEditor}}); w.Code != 200 {
		t.Fatalf("Rolle ändern: %d", w.Code)
	}
	if w := a.do("GET", PathTwoFA, nil); w.Code != http.StatusSeeOther {
		t.Errorf("Session nach Rollenänderung noch gültig: %d", w.Code)
	}
	// Eigenes Konto und unbekannte Konten
	if w := c.do("POST", PathUsers+"/"+itoa(e.admin)+"/role", url.Values{"role": {core.RoleEditor}}); w.Code != 400 {
		t.Errorf("eigene Rolle geändert: %d", w.Code)
	}
	if w := c.do("POST", PathUsers+"/"+itoa(e.admin)+"/delete", url.Values{}); w.Code != 400 {
		t.Errorf("eigenes Konto gelöscht: %d", w.Code)
	}
	if w := c.do("POST", PathUsers+"/999/delete", url.Values{}); w.Code != 404 {
		t.Errorf("unbekanntes Konto: %d", w.Code)
	}
	// Zweiter Admin: der erste kann ihn herabstufen, aber nie den letzten.
	rid := userID(t, e, "redaktion@example.at")
	if w := c.do("POST", PathUsers+"/"+itoa(rid)+"/2fa-reset", url.Values{}); w.Code != 200 {
		t.Errorf("2FA zurücksetzen: %d", w.Code)
	}
	if w := c.do("POST", PathUsers+"/"+itoa(rid)+"/delete", url.Values{}); w.Code != 200 {
		t.Errorf("Löschen: %d", w.Code)
	}
	if err := core.SetUserRole(context.Background(), e.m.d.DB, e.admin, core.RoleEditor); err != core.ErrLastAdmin {
		t.Errorf("letzter Admin: %v", err)
	}

	w = c.do("GET", PathActivity, nil)
	body := w.Body.String()
	for _, want := range []string{"Benutzer eingeladen", "autor@example.at (Autor)", "Rolle geändert", "autor@example.at: Autor → Redakteur",
		"2FA zurückgesetzt", "Benutzer gelöscht", "2FA abgeschaltet", "Passwort neu festgelegt", "Angemeldet"} {
		if !strings.Contains(body, want) {
			t.Errorf("Protokoll ohne %q", want)
		}
	}
	if strings.Contains(body, "127.0.0.1") || strings.Contains(body, "192.0.2") {
		t.Error("Protokoll enthält eine IP-Adresse")
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestActivityRetention(t *testing.T) {
	e, m := newEnv(t)
	ctx := context.Background()
	m.LogActivity(ctx, e.admin, core.ActLogin, "")
	if _, err := m.d.DB.Exec(`INSERT INTO users_activity (at, user_id, action) VALUES (?, ?, 'login')`,
		time.Now().Add(-181*24*time.Hour).Unix(), e.admin); err != nil {
		t.Fatal(err)
	}
	if err := cleanup(ctx, m.d); err != nil {
		t.Fatal(err)
	}
	var n int
	m.d.DB.QueryRow(`SELECT count(*) FROM users_activity`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d Einträge, erwartet 1 (der alte gelöscht)", n)
	}
}
