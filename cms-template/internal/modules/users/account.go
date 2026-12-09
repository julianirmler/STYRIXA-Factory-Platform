package users

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Kundenkonto unter /konto (Session 5.9). Freiwillig: Gastbestellung bleibt
// Standard. Die Mechanik (Sessions, Passwörter, Rate-Limit) liegt im Kern;
// dieses Modul liefert die Seiten. Gemountet nur, wenn ein anderes Modul
// Konto-Bereiche meldet (core.AccountSection, z. B. Shop-Bestellungen).

//go:embed public/account.html public/account.css
var accountFS embed.FS

var accountTmpl = template.Must(template.New("account").ParseFS(accountFS, "public/account.html"))

const (
	pathAccountCSS = "/konto/static/account.css"
	accountLinkTTL = 24 * time.Hour
	msgMailMissing = "Kundenkonten sind gerade nicht verfügbar. Bitte versuchen Sie es später erneut."
	msgTooMany     = "Zu viele Anfragen. Bitte in 15 Minuten erneut versuchen."
	msgPwWrong     = "Das Passwort ist falsch."
	msgBadForm     = "Sicherheitsprüfung fehlgeschlagen. Bitte die Seite neu laden und erneut versuchen."
)

// CustomerAccounts implementiert core.CustomerAccounts.
func (*module) CustomerAccounts() {}

type accountView struct {
	CSRF, Email, NewEmail, Error, Notice, Token, Bad, Valid, PrivacyURL, OperatorEmail string
	MinLen                                                                             int
	Links                                                                              []core.AccountLink
}

func (m *module) mountAccount(mux *http.ServeMux) {
	if m.d.DB == nil || len(core.AccountLinks(m.d.Modules)) == 0 {
		return
	}
	db := m.d.DB
	mux.Handle("GET /konto", core.RequireCustomer(db, m.accountHome))
	mux.Handle("GET /konto/{$}", core.RequireCustomer(db, m.accountHome))
	mux.HandleFunc("GET /konto/anmelden", m.loginPage)
	mux.Handle("POST /konto/anmelden", core.PublicPOST(m.loginSubmit))
	mux.Handle("POST /konto/abmelden", core.RequireCustomer(db, m.logoutSubmit))
	mux.HandleFunc("GET /konto/registrieren", m.registerPage)
	mux.Handle("POST /konto/registrieren", core.PublicPOST(m.registerSubmit))
	mux.HandleFunc("GET /konto/passwort-vergessen", m.forgotPage)
	mux.Handle("POST /konto/passwort-vergessen", core.PublicPOST(m.forgotSubmit))
	mux.HandleFunc("GET /konto/passwort-neu", m.passwordPage)
	mux.Handle("POST /konto/passwort-neu", core.PublicPOST(m.passwordSubmit))
	mux.Handle("GET /konto/daten", core.RequireCustomer(db, m.dataPage))
	mux.Handle("POST /konto/daten/email", core.RequireCustomer(db, m.emailSubmit))
	mux.Handle("POST /konto/daten/passwort", core.RequireCustomer(db, m.changePassword))
	mux.HandleFunc("GET /konto/email-bestaetigen", m.emailConfirmPage)
	mux.Handle("POST /konto/email-bestaetigen", core.PublicPOST(m.emailConfirmSubmit))
	mux.Handle("GET /konto/loeschen", core.RequireCustomer(db, m.deletePage))
	mux.Handle("POST /konto/loeschen", core.RequireCustomer(db, m.deleteSubmit))
	mux.HandleFunc("GET /konto/static/account.css", m.accountCSS) // = pathAccountCSS
}

// PublicHead implementiert core.PublicHead: Stylesheet auf Konto-Seiten.
func (m *module) PublicHead(_ context.Context, v core.PublicView) (template.HTML, error) {
	if v.Path == core.PathAccount || strings.HasPrefix(v.Path, core.PathAccount+"/") {
		return `<link rel="stylesheet" href="` + pathAccountCSS + `">` + "\n", nil
	}
	return "", nil
}

func (m *module) accountCSS(w http.ResponseWriter, r *http.Request) {
	b, _ := accountFS.ReadFile("public/account.css")
	core.ServeGenerated(w, r, "text/css; charset=utf-8", b)
}

func (m *module) render(w http.ResponseWriter, r *http.Request, status int, name, title string, v accountView) {
	v.MinLen = core.MinPasswordLen
	var b bytes.Buffer
	if err := accountTmpl.ExecuteTemplate(&b, name, v); err != nil {
		slog.Error("users: Konto-Template", "name", name, "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer") // Tokens in der URL nicht weitergeben
	if m.d.Site == nil {
		h.Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		_, _ = w.Write(b.Bytes())
		return
	}
	m.d.Site.Page(w, r, status, core.PublicView{Title: title, Path: r.URL.Path, NoIndex: true, NoStore: true,
		Body: template.HTML(b.String())})
}

func (m *module) accountFail(w http.ResponseWriter, r *http.Request, what string, err error) {
	slog.Error("users: Konto: "+what, "err", err) // nie Adressen, Tokens oder Passwörter
	if m.d.Site != nil {
		m.d.Site.Error(w, r, http.StatusInternalServerError)
		return
	}
	http.Error(w, msgInternal, http.StatusInternalServerError)
}

// publicForm liest ein öffentliches Formular und prüft das Double-Submit-Token.
func publicForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxForm)
	if err := r.ParseForm(); err != nil || !core.CheckPublicCSRF(r) {
		http.Error(w, msgBadForm, http.StatusForbidden)
		return false
	}
	return true
}

func (m *module) now2() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// ---- Anmelden / Abmelden ----

func (m *module) loginPage(w http.ResponseWriter, r *http.Request) {
	if cu, err := core.LoadCustomer(r, m.d.DB, m.now2()); err == nil && cu != nil {
		http.Redirect(w, r, core.PathAccount, http.StatusSeeOther)
		return
	}
	v := accountView{CSRF: core.PublicCSRF(w, r)}
	switch r.URL.Query().Get("hinweis") {
	case "abgemeldet":
		v.Notice = "Sie sind abgemeldet."
	case "passwort":
		v.Notice = "Ihr Passwort ist geändert. Bitte melden Sie sich neu an."
	}
	m.render(w, r, http.StatusOK, "login", "Anmelden", v)
}

func (m *module) loginSubmit(w http.ResponseWriter, r *http.Request) {
	if !publicForm(w, r) {
		return
	}
	ctx := r.Context()
	email := strings.TrimSpace(r.PostFormValue("email"))
	id, err := core.CustomerLogin(ctx, m.d.DB, email, r.PostFormValue("password"), core.ClientIP(r), m.cost, m.now2())
	switch {
	case errors.Is(err, core.ErrCustomerLogin), errors.Is(err, core.ErrCustomerTooMany):
		status := http.StatusUnauthorized
		if errors.Is(err, core.ErrCustomerTooMany) {
			status = http.StatusTooManyRequests
		}
		m.render(w, r, status, "login", "Anmelden", accountView{CSRF: core.PublicCSRF(w, r), Email: email, Error: err.Error()})
		return
	case err != nil:
		m.accountFail(w, r, "Anmeldung", err)
		return
	}
	if err := core.StartCustomerSession(ctx, w, r, m.d.DB, id, m.now2()); err != nil {
		m.accountFail(w, r, "Session", err)
		return
	}
	http.Redirect(w, r, core.PathAccount, http.StatusSeeOther)
}

func (m *module) logoutSubmit(w http.ResponseWriter, r *http.Request) {
	if err := core.EndCustomerSession(r.Context(), w, r, m.d.DB); err != nil {
		m.accountFail(w, r, "Abmeldung", err)
		return
	}
	http.Redirect(w, r, core.PathAccountLogin+"?hinweis=abgemeldet", http.StatusSeeOther)
}

// ---- Übersicht ----

func (m *module) accountHome(w http.ResponseWriter, r *http.Request) {
	cu, _ := core.CurrentCustomer(r.Context())
	m.render(w, r, http.StatusOK, "home", "Mein Konto", accountView{CSRF: cu.CSRF, Email: cu.Email, Links: core.AccountLinks(m.d.Modules)})
}

// ---- Registrierung und Passwort vergessen ----

func (m *module) privacyURL(ctx context.Context) string {
	lp := core.FindLegalPages(m.d.Modules)
	if lp == nil {
		return ""
	}
	t, ok, err := lp.Current(ctx, core.LegalPrivacy)
	if err != nil || !ok {
		return ""
	}
	return t.Path
}

func (m *module) registerPage(w http.ResponseWriter, r *http.Request) {
	m.render(w, r, http.StatusOK, "register", "Kundenkonto anlegen",
		accountView{CSRF: core.PublicCSRF(w, r), PrivacyURL: m.privacyURL(r.Context())})
}

func (m *module) forgotPage(w http.ResponseWriter, r *http.Request) {
	m.render(w, r, http.StatusOK, "forgot", "Passwort vergessen", accountView{CSRF: core.PublicCSRF(w, r)})
}

func (m *module) registerSubmit(w http.ResponseWriter, r *http.Request) {
	m.linkSubmit(w, r, "register", "Kundenkonto anlegen", true)
}

func (m *module) forgotSubmit(w http.ResponseWriter, r *http.Request) {
	m.linkSubmit(w, r, "forgot", "Passwort vergessen", false)
}

// linkSubmit antwortet immer gleich – ob es die Adresse schon gibt, verrät die
// Seite nicht. Nachsehen und Mailen erst nach der Antwort (core.Defer).
func (m *module) linkSubmit(w http.ResponseWriter, r *http.Request, page, title string, create bool) {
	if !publicForm(w, r) {
		return
	}
	ctx := r.Context()
	email := strings.TrimSpace(r.PostFormValue("email"))
	v := accountView{CSRF: core.PublicCSRF(w, r), Email: email, PrivacyURL: m.privacyURL(ctx)}
	if !core.ValidEmail(email) {
		v.Error = msgBadEmail
		m.render(w, r, http.StatusUnprocessableEntity, page, title, v)
		return
	}
	if !m.mailConfigured(ctx) {
		v.Error = msgMailMissing
		m.render(w, r, http.StatusServiceUnavailable, page, title, v)
		return
	}
	blocked, err := core.LimitAttempt(ctx, m.d.DB, "konto-link-", email, core.ClientIP(r), m.now2())
	if err != nil {
		m.accountFail(w, r, "Rate-Limit", err)
		return
	}
	if blocked {
		v.Error = msgTooMany
		m.render(w, r, http.StatusTooManyRequests, page, title, v)
		return
	}
	core.Defer(r, func(ctx context.Context) {
		if err := m.sendAccountLink(ctx, email, create); err != nil {
			slog.Error("users: Konto-Link nicht gesendet", "err", err)
		}
	})
	m.render(w, r, http.StatusOK, "sent", title, accountView{Valid: "24 Stunden"})
}

// sendAccountLink: neue Adresse (nur bei Registrierung) → Kundenkonto ohne
// Passwort anlegen; Kundenkonto → Link zum (neuen) Passwort. Mitarbeiterkonten
// bekommen hier nie einen Link (die gehen über /admin/passwort-vergessen).
func (m *module) sendAccountLink(ctx context.Context, email string, create bool) error {
	id, role, ok, err := core.CustomerByEmail(ctx, m.d.DB, email)
	if err != nil {
		return err
	}
	switch {
	case !ok && !create:
		return nil
	case !ok:
		if id, err = core.CreateInvitedUser(ctx, m.d.DB, email, core.RoleCustomer); err != nil {
			if errors.Is(err, core.ErrEmailTaken) {
				return nil
			}
			return err
		}
	case role != core.RoleCustomer:
		return nil
	}
	link, err := core.NewAccountPasswordLink(ctx, m.d.DB, m.d.Settings, id, accountLinkTTL)
	if err != nil {
		return err
	}
	title, _ := m.d.Settings.Get(ctx, core.KeySiteTitle)
	body := "Guten Tag,\n\nfür Ihr Kundenkonto bei „" + title + "“ wurde ein Link zum Festlegen des Passworts angefordert.\n\n" +
		"Über diesen Link legen Sie innerhalb von 24 Stunden einmalig Ihr Passwort fest:\n\n" + link + "\n\n" +
		"Wenn Sie das nicht angefordert haben, ignorieren Sie diese E-Mail – es wird nichts geändert.\n"
	return m.mailer().Send(ctx, email, "Ihr Kundenkonto bei „"+title+"“", body)
}

// ---- Passwort festlegen (Link) ----

func (m *module) passwordPage(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	ok, err := core.PasswordTokenValid(r.Context(), m.d.DB, token, m.now2())
	if err != nil {
		m.accountFail(w, r, "Token", err)
		return
	}
	if !ok {
		m.render(w, r, http.StatusNotFound, "invalid", "Link ungültig", accountView{})
		return
	}
	m.render(w, r, http.StatusOK, "password", "Passwort festlegen", accountView{CSRF: core.PublicCSRF(w, r), Token: token})
}

func (m *module) passwordSubmit(w http.ResponseWriter, r *http.Request) {
	if !publicForm(w, r) {
		return
	}
	ctx := r.Context()
	token, pw, pw2 := r.PostFormValue("token"), r.PostFormValue("password"), r.PostFormValue("password2")
	if field, msg := core.ValidatePassword(pw, pw2); field != "" {
		if ok, err := core.PasswordTokenValid(ctx, m.d.DB, token, m.now2()); err != nil || !ok {
			m.render(w, r, http.StatusNotFound, "invalid", "Link ungültig", accountView{})
			return
		}
		m.render(w, r, http.StatusUnprocessableEntity, "password", "Passwort festlegen",
			accountView{CSRF: core.PublicCSRF(w, r), Token: token, Error: msg, Bad: field})
		return
	}
	id, err := core.RedeemAccountPassword(ctx, m.d.DB, token, pw, m.cost, m.now2())
	if errors.Is(err, core.ErrTokenInvalid) {
		m.render(w, r, http.StatusNotFound, "invalid", "Link ungültig", accountView{})
		return
	}
	if err != nil {
		m.accountFail(w, r, "Passwort", err)
		return
	}
	if err := core.StartCustomerSession(ctx, w, r, m.d.DB, id, m.now2()); err != nil {
		m.accountFail(w, r, "Session", err)
		return
	}
	http.Redirect(w, r, core.PathAccount, http.StatusSeeOther)
}

// ---- Daten ändern ----

func (m *module) dataPage(w http.ResponseWriter, r *http.Request) {
	cu, _ := core.CurrentCustomer(r.Context())
	v := accountView{CSRF: cu.CSRF, Email: cu.Email}
	if r.URL.Query().Get("hinweis") == "email" {
		v.Notice = "Wir haben einen Bestätigungslink an die neue Adresse geschickt. Er gilt 24 Stunden. Bis dahin bleibt die bisherige Adresse gültig."
	}
	m.render(w, r, http.StatusOK, "data", "Meine Daten", v)
}

func (m *module) checkCurrent(ctx context.Context, cu core.Customer, pw string) (bool, error) {
	return core.CustomerPassword(ctx, m.d.DB, cu.ID, pw)
}

func (m *module) emailSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cu, _ := core.CurrentCustomer(ctx)
	email := strings.TrimSpace(r.PostFormValue("email"))
	v := accountView{CSRF: cu.CSRF, Email: cu.Email, NewEmail: email}
	fail := func(status int, bad, msg string) {
		v.Bad, v.Error = bad, msg
		m.render(w, r, status, "data", "Meine Daten", v)
	}
	if !core.ValidEmail(email) {
		fail(http.StatusUnprocessableEntity, "email", msgBadEmail)
		return
	}
	if core.NormEmail(email) == core.NormEmail(cu.Email) {
		fail(http.StatusUnprocessableEntity, "email", "Das ist schon Ihre E-Mail-Adresse.")
		return
	}
	if !m.mailConfigured(ctx) {
		fail(http.StatusServiceUnavailable, "", msgMailMissing)
		return
	}
	if blocked, err := core.LimitAttempt(ctx, m.d.DB, "konto-pw-", cu.Email, core.ClientIP(r), m.now2()); err != nil {
		m.accountFail(w, r, "Rate-Limit", err)
		return
	} else if blocked {
		fail(http.StatusTooManyRequests, "", msgTooMany)
		return
	}
	ok, err := m.checkCurrent(ctx, cu, r.PostFormValue("current"))
	if err != nil {
		m.accountFail(w, r, "Passwort", err)
		return
	}
	if !ok {
		fail(http.StatusUnprocessableEntity, "current_email", msgPwWrong)
		return
	}
	link, err := core.RequestEmailChange(ctx, m.d.DB, m.d.Settings, cu.ID, email, m.now2())
	if errors.Is(err, core.ErrEmailTaken) {
		// Nichts verraten: gleiche Antwort, keine Mail.
		http.Redirect(w, r, "/konto/daten?hinweis=email", http.StatusSeeOther)
		return
	}
	if err != nil {
		m.accountFail(w, r, "E-Mail ändern", err)
		return
	}
	core.Defer(r, func(ctx context.Context) {
		title, _ := m.d.Settings.Get(ctx, core.KeySiteTitle)
		body := "Guten Tag,\n\nfür Ihr Kundenkonto bei „" + title + "“ soll künftig diese E-Mail-Adresse gelten.\n\n" +
			"Bitte bestätigen Sie das innerhalb von 24 Stunden über diesen Link:\n\n" + link + "\n\n" +
			"Wenn Sie das nicht veranlasst haben, ignorieren Sie diese E-Mail – es wird nichts geändert.\n"
		if err := m.mailer().Send(ctx, email, "Neue E-Mail-Adresse bestätigen", body); err != nil {
			slog.Error("users: Bestätigungsmail nicht gesendet", "err", err)
		}
	})
	http.Redirect(w, r, "/konto/daten?hinweis=email", http.StatusSeeOther)
}

func (m *module) changePassword(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cu, _ := core.CurrentCustomer(ctx)
	v := accountView{CSRF: cu.CSRF, Email: cu.Email}
	fail := func(status int, bad, msg string) {
		v.Bad, v.Error = bad, msg
		m.render(w, r, status, "data", "Meine Daten", v)
	}
	if blocked, err := core.LimitAttempt(ctx, m.d.DB, "konto-pw-", cu.Email, core.ClientIP(r), m.now2()); err != nil {
		m.accountFail(w, r, "Rate-Limit", err)
		return
	} else if blocked {
		fail(http.StatusTooManyRequests, "", msgTooMany)
		return
	}
	ok, err := m.checkCurrent(ctx, cu, r.PostFormValue("current"))
	if err != nil {
		m.accountFail(w, r, "Passwort", err)
		return
	}
	if !ok {
		fail(http.StatusUnprocessableEntity, "current", msgPwWrong)
		return
	}
	pw, pw2 := r.PostFormValue("password"), r.PostFormValue("password2")
	if field, msg := core.ValidatePassword(pw, pw2); field != "" {
		fail(http.StatusUnprocessableEntity, field, msg)
		return
	}
	if err := core.SetCustomerPassword(ctx, m.d.DB, cu.ID, pw, m.cost); err != nil {
		m.accountFail(w, r, "Passwort", err)
		return
	}
	if err := core.StartCustomerSession(ctx, w, r, m.d.DB, cu.ID, m.now2()); err != nil {
		m.accountFail(w, r, "Session", err)
		return
	}
	http.Redirect(w, r, core.PathAccount, http.StatusSeeOther)
}

func (m *module) emailConfirmPage(w http.ResponseWriter, r *http.Request) {
	m.render(w, r, http.StatusOK, "email-confirm", "E-Mail-Adresse bestätigen",
		accountView{CSRF: core.PublicCSRF(w, r), Token: r.URL.Query().Get("token")})
}

func (m *module) emailConfirmSubmit(w http.ResponseWriter, r *http.Request) {
	if !publicForm(w, r) {
		return
	}
	err := core.ConfirmEmailChange(r.Context(), m.d.DB, r.PostFormValue("token"), m.now2())
	switch {
	case errors.Is(err, core.ErrTokenInvalid), errors.Is(err, core.ErrEmailTaken):
		m.render(w, r, http.StatusNotFound, "invalid", "Link ungültig", accountView{})
		return
	case err != nil:
		m.accountFail(w, r, "E-Mail bestätigen", err)
		return
	}
	_ = core.EndCustomerSession(r.Context(), w, r, m.d.DB)
	m.render(w, r, http.StatusOK, "email-done", "E-Mail-Adresse bestätigt", accountView{})
}

// ---- Konto löschen ----

func (m *module) operatorEmail(ctx context.Context) string {
	op, err := core.LoadOperator(ctx, m.d.Settings)
	if err != nil {
		return ""
	}
	return op.Email
}

func (m *module) deletePage(w http.ResponseWriter, r *http.Request) {
	cu, _ := core.CurrentCustomer(r.Context())
	m.render(w, r, http.StatusOK, "delete", "Kundenkonto löschen",
		accountView{CSRF: cu.CSRF, Email: cu.Email, OperatorEmail: m.operatorEmail(r.Context())})
}

func (m *module) deleteSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cu, _ := core.CurrentCustomer(ctx)
	if blocked, err := core.LimitAttempt(ctx, m.d.DB, "konto-pw-", cu.Email, core.ClientIP(r), m.now2()); err != nil {
		m.accountFail(w, r, "Rate-Limit", err)
		return
	} else if blocked {
		m.render(w, r, http.StatusTooManyRequests, "delete", "Kundenkonto löschen",
			accountView{CSRF: cu.CSRF, Email: cu.Email, Error: msgTooMany, OperatorEmail: m.operatorEmail(ctx)})
		return
	}
	ok, err := m.checkCurrent(ctx, cu, r.PostFormValue("current"))
	if err != nil {
		m.accountFail(w, r, "Passwort", err)
		return
	}
	if !ok {
		m.render(w, r, http.StatusUnprocessableEntity, "delete", "Kundenkonto löschen",
			accountView{CSRF: cu.CSRF, Email: cu.Email, Error: msgPwWrong, OperatorEmail: m.operatorEmail(ctx)})
		return
	}
	if err := core.DeleteCustomer(ctx, m.d.DB, cu.ID); err != nil {
		m.accountFail(w, r, "Konto löschen", err)
		return
	}
	_ = core.EndCustomerSession(ctx, w, r, m.d.DB)
	m.render(w, r, http.StatusOK, "deleted", "Kundenkonto gelöscht", accountView{})
}
