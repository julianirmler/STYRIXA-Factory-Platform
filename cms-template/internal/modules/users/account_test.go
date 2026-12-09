package users

import (
	"context"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
	"golang.org/x/crypto/bcrypt"
)

// Abnahme Session 5.9: Kundenkonto unter /konto (R-DSG-1, R-DSG-3, R-BAR-1).

// sectionModule steht für den Shop (core.AccountSection).
type sectionModule struct{}

func (sectionModule) ID() string                      { return "shop" }
func (sectionModule) Requires() []string              { return nil }
func (sectionModule) Migrations() fs.FS               { return nil }
func (sectionModule) Mount(*http.ServeMux, core.Deps) {}
func (sectionModule) AdminNav() []core.NavItem        { return nil }
func (sectionModule) AccountLinks() []core.AccountLink {
	return []core.AccountLink{{Title: "Bestellungen", Path: "/konto/bestellungen"}}
}

func newAccountEnv(t *testing.T, withSection bool) (*env, *fakeMail) {
	t.Helper()
	db, err := core.OpenDB(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e := &env{t: t, now: time.Now()}
	fm := &fakeMail{}
	m := &module{now: e.clock, mail: fm, cost: bcrypt.MinCost}
	mods := []core.Module{m}
	if withSection {
		mods = append(mods, sectionModule{})
	}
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
	m.Mount(mux, core.Deps{DB: db, Settings: st, Modules: mods})
	e.m, e.h = m, auth.Require(mux)
	return e, fm
}

var linkRE = regexp.MustCompile(`https://example\.at(/konto/[a-z-]+\?token=[A-Za-z0-9_%-]+)`)

// lastLink liefert den Pfad des Links aus der letzten Mail an to.
func lastLink(t *testing.T, fm *fakeMail, to string) string {
	t.Helper()
	fm.mu.Lock()
	defer fm.mu.Unlock()
	for i := len(fm.sent) - 1; i >= 0; i-- {
		if strings.HasPrefix(fm.sent[i], to+"\n") {
			if m := linkRE.FindStringSubmatch(fm.sent[i]); m != nil {
				p, _ := url.PathUnescape(m[1])
				return p
			}
		}
	}
	t.Fatalf("keine Mail mit Link an %s", to)
	return ""
}

// register legt ein Konto an und setzt das Passwort über den Link; danach
// ist der Client angemeldet.
func register(t *testing.T, e *env, fm *fakeMail, email string) *client {
	t.Helper()
	c := e.client()
	c.do("GET", "/konto/registrieren", nil)
	if w := c.do("POST", "/konto/registrieren", url.Values{"email": {email}}); w.Code != 200 {
		t.Fatalf("registrieren: %d %s", w.Code, w.Body)
	}
	link := lastLink(t, fm, email)
	if w := c.do("GET", link, nil); w.Code != 200 {
		t.Fatalf("Passwort-Seite: %d", w.Code)
	}
	tok := strings.SplitN(link, "token=", 2)[1]
	w := c.do("POST", "/konto/passwort-neu", url.Values{"token": {tok}, "password": {pw}, "password2": {pw}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != core.PathAccount {
		t.Fatalf("Passwort setzen: %d %s", w.Code, w.Body)
	}
	return c
}

func TestAccountRegisterAndLogin(t *testing.T) {
	e, fm := newAccountEnv(t, true)
	c := register(t, e, fm, "kunde@example.at")
	if w := c.do("GET", "/konto", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "kunde@example.at") ||
		!strings.Contains(w.Body.String(), `href="/konto/bestellungen"`) {
		t.Fatalf("Übersicht: %d %s", w.Code, w.Body)
	}
	// Link ist verbraucht.
	if w := c.do("GET", lastLink(t, fm, "kunde@example.at"), nil); w.Code != http.StatusNotFound {
		t.Errorf("Link zweimal: %d", w.Code)
	}
	// Abmelden, wieder anmelden.
	if w := c.do("POST", "/konto/abmelden", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("abmelden: %d", w.Code)
	}
	if w := c.do("GET", "/konto", nil); w.Code != http.StatusSeeOther {
		t.Errorf("nach Abmelden: %d", w.Code)
	}
	c.do("GET", "/konto/anmelden", nil)
	if w := c.do("POST", "/konto/anmelden", url.Values{"email": {"kunde@example.at"}, "password": {"falsch-falsch-falsch"}}); w.Code != http.StatusUnauthorized {
		t.Errorf("falsches Passwort: %d", w.Code)
	}
	if w := c.do("POST", "/konto/anmelden", url.Values{"email": {"kunde@example.at"}, "password": {pw}}); w.Code != http.StatusSeeOther {
		t.Errorf("anmelden: %d %s", w.Code, w.Body)
	}
	// Kundenkonto kommt nicht in den Admin-Bereich, Admin-Konto nicht ins Kundenkonto.
	if w := c.do("POST", core.PathLogin, url.Values{"email": {"kunde@example.at"}, "password": {pw}}); w.Code != http.StatusUnauthorized {
		t.Errorf("Kunde im Admin: %d", w.Code)
	}
	a := e.client()
	a.do("GET", "/konto/anmelden", nil)
	w := a.do("POST", "/konto/anmelden", url.Values{"email": {"admin@example.at"}, "password": {pw}})
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "E-Mail oder Passwort ist falsch.") {
		t.Errorf("Admin im Kundenkonto: %d", w.Code)
	}
}

func TestAccountRegisterNeutral(t *testing.T) {
	e, fm := newAccountEnv(t, true)
	register(t, e, fm, "kunde@example.at")
	fm.sent = nil
	bodies := map[string]string{}
	for _, mail := range []string{"kunde@example.at", "admin@example.at", "neu@example.at"} {
		c := e.client()
		c.do("GET", "/konto/registrieren", nil)
		w := c.do("POST", "/konto/registrieren", url.Values{"email": {mail}})
		if w.Code != 200 {
			t.Fatalf("%s: %d", mail, w.Code)
		}
		bodies[mail] = regexp.MustCompile(`value="[0-9a-f]{32}"`).ReplaceAllString(w.Body.String(), "")
	}
	if bodies["kunde@example.at"] != bodies["admin@example.at"] || bodies["admin@example.at"] != bodies["neu@example.at"] {
		t.Error("Antwort verrät, ob es die Adresse gibt")
	}
	// Mails: bestehendes Kundenkonto (neuer Passwort-Link) und neue Adresse – nie an Mitarbeiterkonten.
	got := strings.Join(fm.sent, "\n---\n")
	if strings.Contains(got, "admin@example.at") || !strings.Contains(got, "kunde@example.at") || !strings.Contains(got, "neu@example.at") {
		t.Errorf("Mails: %s", got)
	}
	var role string
	_ = e.m.d.DB.QueryRow(`SELECT role FROM core_users WHERE email = 'admin@example.at'`).Scan(&role)
	if role != core.RoleAdmin {
		t.Errorf("Admin-Rolle verändert: %s", role)
	}
}

func TestAccountRateLimit(t *testing.T) {
	e, _ := newAccountEnv(t, true)
	c := e.client()
	c.do("GET", "/konto/anmelden", nil)
	var code int
	for i := 0; i < 6; i++ {
		code = c.do("POST", "/konto/anmelden", url.Values{"email": {"x@example.at"}, "password": {"falsch-falsch-falsch"}}).Code
	}
	if code != http.StatusTooManyRequests {
		t.Errorf("Login-Limit: %d", code)
	}
	for i := 0; i < 6; i++ {
		code = c.do("POST", "/konto/passwort-vergessen", url.Values{"email": {"x@example.at"}}).Code
	}
	if code != http.StatusTooManyRequests {
		t.Errorf("Link-Limit: %d", code)
	}
}

func TestAccountChangeDataAndDelete(t *testing.T) {
	e, fm := newAccountEnv(t, true)
	c := register(t, e, fm, "kunde@example.at")
	c.do("GET", "/konto/daten", nil)
	// Falsches Passwort → Feldfehler mit aria-invalid.
	w := c.do("POST", "/konto/daten/email", url.Values{"email": {"neu@example.at"}, "current": {"falsch-falsch-falsch"}})
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), `id="acc-pw-email" name="current" type="password" maxlength="72" autocomplete="current-password" required aria-invalid="true" aria-describedby="acc-error"`) {
		t.Errorf("falsches Passwort: %d %s", w.Code, w.Body)
	}
	if w := c.do("POST", "/konto/daten/email", url.Values{"email": {"neu@example.at"}, "current": {pw}}); w.Code != http.StatusSeeOther {
		t.Fatalf("E-Mail ändern: %d %s", w.Code, w.Body)
	}
	link := lastLink(t, fm, "neu@example.at")
	tok := strings.SplitN(link, "token=", 2)[1]
	v := e.client()
	v.do("GET", link, nil)
	if w := v.do("POST", "/konto/email-bestaetigen", url.Values{"token": {tok}}); w.Code != 200 {
		t.Fatalf("bestätigen: %d %s", w.Code, w.Body)
	}
	// Alte Sitzung ist beendet; Anmeldung mit neuer Adresse.
	if w := c.do("GET", "/konto", nil); w.Code != http.StatusSeeOther {
		t.Errorf("alte Sitzung: %d", w.Code)
	}
	c.do("GET", "/konto/anmelden", nil)
	if w := c.do("POST", "/konto/anmelden", url.Values{"email": {"neu@example.at"}, "password": {pw}}); w.Code != http.StatusSeeOther {
		t.Fatalf("Login neue Adresse: %d", w.Code)
	}
	// Passwort ändern.
	c.do("GET", "/konto/daten", nil)
	if w := c.do("POST", "/konto/daten/passwort", url.Values{"current": {pw}, "password": {"noch-ein-langes-pw"}, "password2": {"noch-ein-langes-pw"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("Passwort ändern: %d %s", w.Code, w.Body)
	}
	// Konto löschen.
	c.do("GET", "/konto/loeschen", nil)
	if w := c.do("POST", "/konto/loeschen", url.Values{"current": {pw}}); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("Löschen mit altem Passwort: %d", w.Code)
	}
	w = c.do("POST", "/konto/loeschen", url.Values{"current": {"noch-ein-langes-pw"}})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "gelöscht") {
		t.Fatalf("löschen: %d %s", w.Code, w.Body)
	}
	var n int
	_ = e.m.d.DB.QueryRow(`SELECT count(*) FROM core_users WHERE role = 'customer'`).Scan(&n)
	if n != 0 {
		t.Errorf("Konto noch da")
	}
	if _, ok := c.cookies[core.CustomerCookie]; ok {
		t.Error("Konto-Cookie nicht gelöscht")
	}
}

func TestAccountRoutesOnlyWithSection(t *testing.T) {
	e, _ := newAccountEnv(t, false)
	if w := e.client().do("GET", "/konto/anmelden", nil); w.Code != http.StatusNotFound {
		t.Errorf("ohne Konto-Bereiche: %d", w.Code)
	}
}

// ---------- R-DSG-1: nur technisch notwendige Cookies ----------

func TestR_DSG_1_AccountCookiesNecessary(t *testing.T) {
	e, fm := newAccountEnv(t, true)
	c := e.client()
	if w := c.do("GET", "/konto", nil); len(w.Result().Cookies()) != 0 {
		t.Errorf("Cookie ohne Formular: %v", w.Result().Cookies())
	}
	register(t, e, fm, "kunde@example.at")
	c = e.client()
	c.do("GET", "/konto/anmelden", nil)
	r := c.do("POST", "/konto/anmelden", url.Values{"email": {"kunde@example.at"}, "password": {pw}})
	for _, ck := range r.Result().Cookies() {
		if ck.Name != core.CustomerCookie || !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteLaxMode {
			t.Errorf("Cookie %s: %+v", ck.Name, ck)
		}
	}
	for name := range c.cookies {
		if name != core.CustomerCookie && name != core.PublicCSRFCookie && name != "csrf" {
			t.Errorf("weiteres Cookie %s", name)
		}
	}
}

// ---------- R-BAR-1 ----------

var (
	reField = regexp.MustCompile(`<input\b[^>]*>`)
	reIDAtt = regexp.MustCompile(`\bid="([^"]*)"`)
)

func TestR_BAR_1_AccountTemplatesAccessible(t *testing.T) {
	b, err := os.ReadFile("public/account.html")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, tag := range reField.FindAllString(src, -1) {
		if strings.Contains(tag, `type="hidden"`) {
			continue
		}
		m := reIDAtt.FindStringSubmatch(tag)
		if m == nil || !strings.Contains(src, `for="`+m[1]+`"`) {
			t.Errorf("Feld ohne Label: %s", tag)
		}
	}
	if !strings.Contains(src, `role="alert" id="acc-error"`) || regexp.MustCompile(`tabindex="[1-9]`).MatchString(src) {
		t.Error("Fehlermeldung bzw. Tab-Reihenfolge")
	}
	css, _ := os.ReadFile("public/account.css")
	for _, want := range []string{":focus-visible", "min-height: 44px", `[aria-invalid="true"]`} {
		if !strings.Contains(string(css), want) {
			t.Errorf("account.css ohne %s", want)
		}
	}
	// Gerendert: ungültige Adresse → Feld markiert, Meldung verknüpft und fokussiert.
	e, _ := newAccountEnv(t, true)
	c := e.client()
	c.do("GET", "/konto/registrieren", nil)
	body := c.do("POST", "/konto/registrieren", url.Values{"email": {"kein-mail"}}).Body.String()
	if !strings.Contains(body, `aria-describedby="acc-email-hint acc-error" aria-invalid="true"`) ||
		!strings.Contains(body, `role="alert" id="acc-error" tabindex="-1" autofocus`) {
		t.Errorf("Feldfehler: %s", body)
	}
}

// ---------- R-DSG-3: Protokoll in Auskunft und Anonymisierung ----------

func TestR_DSG_3_UsersActivity(t *testing.T) {
	e, fm := newAccountEnv(t, true)
	register(t, e, fm, "kunde@example.at")
	ctx := context.Background()
	var id int64
	_ = e.m.d.DB.QueryRow(`SELECT id FROM core_users WHERE email = 'kunde@example.at'`).Scan(&id)
	e.m.LogActivity(ctx, id, core.ActLogin, "")
	e.m.LogActivity(ctx, e.admin, core.ActLogin, "")
	data, err := core.ExportPersonalData(ctx, e.m.d.DB, e.m.d.Modules, "kunde@example.at", time.Now())
	if err != nil || data["users"] == nil || data["konto"] == nil {
		t.Fatalf("Auskunft: %v %v", data, err)
	}
	res, err := core.AnonymizePersonalData(ctx, e.m.d.DB, e.m.d.Modules, "kunde@example.at", time.Now())
	if err != nil || len(res.Done) != 2 {
		t.Fatalf("anonymisieren: %+v %v", res, err)
	}
	var n int
	_ = e.m.d.DB.QueryRow(`SELECT count(*) FROM users_activity`).Scan(&n)
	if n != 1 {
		t.Errorf("Protokoll: %d Einträge (nur der Admin-Eintrag soll bleiben)", n)
	}
	// Mitarbeiterkonto: bleibt, Hinweis.
	res, _ = core.AnonymizePersonalData(ctx, e.m.d.DB, e.m.d.Modules, "admin@example.at", time.Now())
	if len(res.Kept) != 1 || !strings.Contains(res.Kept[0], "Mitarbeiterkonto") {
		t.Errorf("Admin: %+v", res)
	}
}
