package core

import (
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

// roleModule registriert Routen mit verschiedenen Mindestrollen.
type roleModule struct{}

func (roleModule) ID() string          { return "rollen" }
func (roleModule) Requires() []string  { return nil }
func (roleModule) Migrations() fs.FS   { return nil }
func (roleModule) AdminNav() []NavItem { return nil }
func (roleModule) Mount(mux *http.ServeMux, _ Deps) {
	ok := func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) }
	mux.HandleFunc("GET /admin/rollen/standard", ok)
	mux.Handle("GET /admin/rollen/editor", RequireRole(RoleEditor, ok))
	mux.Handle("GET /admin/rollen/autor", RequireRole(RoleAuthor, ok))
	mux.Handle("POST /admin/rollen/autor", RequireRole(RoleAuthor, ok))
	mux.Handle("GET /admin/konto/2fa", RequireRole(RoleAuthor, ok))
}

// Abnahme 4.4 (Kern): Mindestrolle je Route, Standard Admin, Kunden nie.
func TestRequireRoleTable(t *testing.T) {
	e := newAuthEnv(t, roleModule{})
	tok := e.login(t, reqOpt{})
	csrf := e.csrf(t, tok)
	routes := []struct {
		method, path string
		min          string
	}{
		{"GET", "/admin/rollen/standard", RoleAdmin},
		{"GET", "/admin/test", RoleAdmin},
		{"POST", "/admin/test", RoleAdmin},
		{"GET", PathSite, RoleAdmin},
		{"GET", "/admin/gibtsnicht", RoleAdmin},
		{"GET", "/admin/rollen/editor", RoleEditor},
		{"GET", "/admin/rollen/autor", RoleAuthor},
		{"POST", "/admin/rollen/autor", RoleAuthor},
		{"GET", "/admin", RoleAuthor},
	}
	for _, role := range Roles {
		if _, err := e.db.Exec(`UPDATE core_users SET role = ? WHERE id = ?`, role, e.user); err != nil {
			t.Fatal(err)
		}
		for _, rt := range routes {
			var form url.Values
			if rt.method == "POST" {
				form = url.Values{"csrf": {csrf}}
			}
			w := e.req(rt.method, rt.path, form, reqOpt{cookie: tok})
			allowed := role != RoleCustomer && RoleAtLeast(role, rt.min)
			if allowed && w.Code == http.StatusForbidden || !allowed && w.Code != http.StatusForbidden {
				t.Errorf("%s %s als %s: Status %d (erlaubt: %v)", rt.method, rt.path, role, w.Code, allowed)
			}
		}
	}
	// Abmelden geht für jede Rolle, auch für Kunden.
	if w := e.req("POST", PathLogout, url.Values{"csrf": {csrf}}, reqOpt{cookie: tok}); w.Code != http.StatusSeeOther {
		t.Errorf("Logout als Kunde: %d", w.Code)
	}
}

func TestRequireRoleDirect(t *testing.T) {
	h := RequireRole(RoleEditor, func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	for role, want := range map[string]int{RoleAdmin: 200, RoleEditor: 200, RoleAuthor: 403, RoleCustomer: 403, "": 403} {
		r := httptest.NewRequest("GET", "/admin/x", nil).WithContext(WithUser(context.Background(), 1, role))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%q: %d, erwartet %d", role, w.Code, want)
		}
	}
	defer func() {
		if recover() == nil {
			t.Error("RequireRole(customer) muss scheitern")
		}
	}()
	RequireRole(RoleCustomer, nil)
}

func TestCustomerCannotLogin(t *testing.T) {
	e := newAuthEnv(t)
	if _, err := e.db.Exec(`UPDATE core_users SET role = 'customer'`); err != nil {
		t.Fatal(err)
	}
	w := e.req("POST", PathLogin, url.Values{"email": {testEmail}, "password": {testPassword}}, reqOpt{})
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), msgBadLogin) || sessionCookie(t, w) != nil {
		t.Fatalf("Kunde angemeldet: %d", w.Code)
	}
}

func TestNavForAuthor(t *testing.T) {
	mods := append([]Module{
		fakeAdminModule{id: "seiten", nav: []NavItem{{Label: "Seiten", Path: "/admin/seiten/liste", Role: RoleAuthor, Order: 20}},
			files: fstest.MapFS{"pages/liste.html": {Data: []byte(`<p>x</p>`)}}},
		fakeAdminModule{id: "medien", nav: []NavItem{{Label: "Medien", Path: "/admin/medien/liste", Role: RoleEditor, Order: 30}},
			files: fstest.MapFS{"pages/liste.html": {Data: []byte(`<p>x</p>`)}}},
	}, testMods...)
	e := newAuthEnv(t, mods...)
	tok := e.login(t, reqOpt{})
	if _, err := e.db.Exec(`UPDATE core_users SET role = 'author'`); err != nil {
		t.Fatal(err)
	}
	w := e.req("GET", "/admin/seiten/liste", nil, reqOpt{cookie: tok})
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, `href="/admin/seiten/liste"`) || strings.Contains(body, `href="/admin/medien/liste"`) ||
		strings.Contains(body, `href="`+PathSite+`"`) {
		t.Fatalf("Autor-Navigation falsch: %d\n%s", w.Code, body)
	}
}

// fakeTwoFactor ersetzt das Users-Modul: Code „123456“ gilt, jeder Code nur einmal.
type fakeTwoFactor struct {
	roleModule
	mu      sync.Mutex
	enabled bool
	used    map[string]bool
	log     []string
}

func (f *fakeTwoFactor) TwoFactorEnabled(context.Context, int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.enabled, nil
}

func (f *fakeTwoFactor) VerifySecondFactor(_ context.Context, _ int64, code string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if code != "123456" || f.used[code] {
		return false, nil
	}
	f.used[code] = true
	return true, nil
}

func (f *fakeTwoFactor) TwoFactorSetupPath() string { return "/admin/konto/2fa" }

func (f *fakeTwoFactor) LogActivity(_ context.Context, _ int64, action, _ string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, action)
}

func (f *fakeTwoFactor) actions() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.log, " ")
}

func pendingOf(w interface{ Result() *http.Response }) string {
	for _, c := range w.Result().Cookies() {
		if c.Name == pendingCookie {
			return c.Value
		}
	}
	return ""
}

func TestLoginWithSecondFactor(t *testing.T) {
	sf := &fakeTwoFactor{enabled: true, used: map[string]bool{}}
	e := newAuthEnv(t, sf)
	w := e.req("POST", PathLogin, url.Values{"email": {testEmail}, "password": {testPassword}}, reqOpt{})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != PathLoginCode {
		t.Fatalf("Login mit 2FA: %d %s", w.Code, w.Header().Get("Location"))
	}
	if sessionCookie(t, w) != nil {
		t.Fatal("Session vor dem Code")
	}
	pend := pendingOf(w)
	if pend == "" {
		t.Fatal("kein Cookie für die ausstehende Anmeldung")
	}
	withPending := reqOpt{hdr: map[string]string{"Cookie": pendingCookie + "=" + pend}}
	if w := e.req("GET", PathLoginCode, nil, withPending); w.Code != 200 || !strings.Contains(w.Body.String(), `name="code"`) {
		t.Fatalf("Code-Formular: %d", w.Code)
	}
	if w := e.req("GET", PathLoginCode, nil, reqOpt{}); w.Code != http.StatusSeeOther {
		t.Fatalf("Code-Formular ohne Anmeldung: %d", w.Code)
	}
	w = e.req("POST", PathLoginCode, url.Values{"code": {"000000"}}, withPending)
	if w.Code != http.StatusUnauthorized || sessionCookie(t, w) != nil {
		t.Fatalf("falscher Code: %d", w.Code)
	}
	w = e.req("POST", PathLoginCode, url.Values{"code": {"123456"}}, withPending)
	c := sessionCookie(t, w)
	if w.Code != http.StatusSeeOther || c == nil || c.Value == "" {
		t.Fatalf("richtiger Code: %d", w.Code)
	}
	if w := e.req("GET", "/admin/test", nil, reqOpt{cookie: c.Value}); w.Code != 200 {
		t.Fatalf("Session nach 2FA: %d", w.Code)
	}
	// Die ausstehende Anmeldung ist verbraucht.
	if w := e.req("POST", PathLoginCode, url.Values{"code": {"123456"}}, withPending); sessionCookie(t, w) != nil {
		t.Fatal("ausstehende Anmeldung zweimal verwendbar")
	}
	if got := sf.actions(); got != ActLoginFailed2F+" "+ActLogin {
		t.Errorf("Protokoll: %q", got)
	}
}

func TestSecondFactorAttemptsAndExpiry(t *testing.T) {
	sf := &fakeTwoFactor{enabled: true, used: map[string]bool{}}
	e := newAuthEnv(t, sf)
	start := func() reqOpt {
		w := e.req("POST", PathLogin, url.Values{"email": {testEmail}, "password": {testPassword}}, reqOpt{})
		return reqOpt{hdr: map[string]string{"Cookie": pendingCookie + "=" + pendingOf(w)}}
	}
	o := start()
	for i := 0; i < maxCodeTries; i++ {
		e.req("POST", PathLoginCode, url.Values{"code": {"999999"}}, o)
	}
	if w := e.req("POST", PathLoginCode, url.Values{"code": {"123456"}}, o); sessionCookie(t, w) != nil {
		t.Fatal("Code nach 5 Fehlversuchen noch angenommen")
	}
	e.advance(16 * time.Minute) // Rate-Limit des Kontos vorbei
	o = start()
	e.advance(pendingTTL + time.Second)
	if w := e.req("POST", PathLoginCode, url.Values{"code": {"123456"}}, o); sessionCookie(t, w) != nil {
		t.Fatal("abgelaufene Anmeldung angenommen")
	}
}

// Admins ohne zweiten Faktor dürfen nur auf die Einrichtungsseite.
func TestAdminMustSetUpSecondFactor(t *testing.T) {
	sf := &fakeTwoFactor{used: map[string]bool{}}
	e := newAuthEnv(t, sf)
	tok := e.login(t, reqOpt{}) // ohne 2FA: Login wie bisher
	csrf := e.csrf(t, tok)
	if w := e.req("GET", "/admin/test", nil, reqOpt{cookie: tok}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/admin/konto/2fa" {
		t.Fatalf("keine Umleitung zur Einrichtung: %d %s", w.Code, w.Header().Get("Location"))
	}
	if w := e.req("POST", "/admin/test", url.Values{"csrf": {csrf}}, reqOpt{cookie: tok}); w.Code != http.StatusForbidden {
		t.Fatalf("POST ohne 2FA: %d", w.Code)
	}
	if w := e.req("GET", "/admin/konto/2fa", nil, reqOpt{cookie: tok}); w.Code != 200 {
		t.Fatalf("Einrichtungsseite: %d", w.Code)
	}
	// Redakteure dürfen ohne 2FA arbeiten.
	if _, err := e.db.Exec(`UPDATE core_users SET role = 'editor'`); err != nil {
		t.Fatal(err)
	}
	if w := e.req("GET", "/admin/rollen/editor", nil, reqOpt{cookie: tok}); w.Code != 200 {
		t.Fatalf("Redakteur ohne 2FA: %d", w.Code)
	}
	if w := e.req("POST", PathLogout, url.Values{"csrf": {csrf}}, reqOpt{cookie: tok}); w.Code != http.StatusSeeOther {
		t.Fatalf("Logout: %d", w.Code)
	}
	if got := sf.actions(); got != ActLogin+" "+ActLogout {
		t.Errorf("Protokoll: %q", got)
	}
}
