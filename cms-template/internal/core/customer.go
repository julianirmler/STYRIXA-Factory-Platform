package core

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Kundenkonten (Session 5.9). Die Mechanik liegt im Kern (core_users,
// core_sessions, Rate-Limit), die Seiten unter /konto liefert das Modul, das
// CustomerAccounts implementiert (mod_users). Module mit eigenen Konto-Seiten
// (Shop: Bestellungen) implementieren AccountSection und schützen ihre Routen
// mit RequireCustomer.
//
// Kundensitzungen haben ein eigenes Cookie (stx_konto): Ein Kundenkonto kommt
// nie in den Admin-Bereich (Require), ein Admin-Konto meldet sich nie unter
// /konto an (gleiche Antwort wie bei falschem Passwort).

const (
	CustomerCookie = "stx_konto"

	PathAccount      = "/konto"
	PathAccountLogin = "/konto/anmelden"
	PathAccountReset = "/konto/passwort-neu"
	PathAccountEmail = "/konto/email-bestaetigen"

	emailChangeTTL = 24 * time.Hour
)

var (
	ErrCustomerLogin   = errors.New(msgBadLogin)
	ErrCustomerTooMany = errors.New(msgTooManyLogin)
	ErrTokenInvalid    = errors.New("Der Link ist ungültig oder abgelaufen.")
)

// CustomerAccounts implementiert das Modul, das die Konto-Seiten liefert.
type CustomerAccounts interface {
	CustomerAccounts()
}

// CustomerAccountsOn meldet, ob es im Binary Kundenkonten gibt.
func CustomerAccountsOn(mods []Module) bool {
	for _, m := range mods {
		if _, ok := m.(CustomerAccounts); ok {
			return true
		}
	}
	return false
}

// AccountLink ist ein Bereich der Konto-Übersicht.
type AccountLink struct {
	Title string // z. B. „Bestellungen“
	Text  string // ein Satz Erklärung
	Path  string // unter /konto/
}

// AccountSection implementiert ein Modul mit eigenen Seiten im Kundenkonto.
type AccountSection interface {
	AccountLinks() []AccountLink
}

// AccountLinks sammelt die Bereiche aller Module.
func AccountLinks(mods []Module) []AccountLink {
	var out []AccountLink
	for _, m := range mods {
		if s, ok := m.(AccountSection); ok {
			out = append(out, s.AccountLinks()...)
		}
	}
	return out
}

// ValidEmail prüft eine E-Mail-Adresse (ohne Namen, ohne Zeilenumbruch).
func ValidEmail(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Name == "" && a.Address == s && len(s) <= 254 && !strings.ContainsAny(s, "\r\n")
}

// ValidatePassword prüft die Passwortregeln; liefert Feld und Meldung.
func ValidatePassword(pw, pw2 string) (field, msg string) { return validatePassword(pw, pw2) }

// Customer ist das angemeldete Kundenkonto.
type Customer struct {
	ID    int64
	Email string
	CSRF  string
	hash  string
}

type customerCtxKey struct{}

// WithCustomer hängt ein Kundenkonto an ctx (Tests von Modul-Handlern).
func WithCustomer(ctx context.Context, c Customer) context.Context {
	return context.WithValue(ctx, customerCtxKey{}, &c)
}

// CurrentCustomer liefert das Kundenkonto hinter RequireCustomer.
func CurrentCustomer(ctx context.Context) (Customer, bool) {
	c, ok := ctx.Value(customerCtxKey{}).(*Customer)
	if !ok {
		return Customer{}, false
	}
	return *c, true
}

// CustomerLogin prüft E-Mail und Passwort eines Kundenkontos mit Rate-Limit.
// Unbekannte Adresse, falsches Passwort und Mitarbeiterkonto liefern dieselbe
// Antwort in derselben Zeit.
func CustomerLogin(ctx context.Context, db *sql.DB, email, password, ip string, cost int, now time.Time) (int64, error) {
	keys := limitKeys("konto-", email, ip)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	blocked, err := tooMany(ctx, tx, now, keys)
	if err != nil {
		return 0, err
	}
	if blocked {
		return 0, ErrCustomerTooMany
	}
	if err := recordAttempt(ctx, tx, now, keys); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	var id int64
	var hash []byte
	var role string
	err = db.QueryRowContext(ctx, `SELECT id, password_hash, role FROM core_users WHERE email = ?`, email).Scan(&id, &hash, &role)
	if errors.Is(err, sql.ErrNoRows) {
		id, hash = 0, dummyHash(bcryptCost(cost))
	} else if err != nil {
		return 0, err
	}
	if len(password) > maxPasswordBytes {
		password = ""
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil || id == 0 || role != RoleCustomer {
		return 0, ErrCustomerLogin
	}
	if err := clearAttempts(ctx, db, keys[0].key); err != nil {
		return 0, err
	}
	return id, nil
}

// StartCustomerSession legt eine Session an und setzt das Konto-Cookie.
func StartCustomerSession(ctx context.Context, w http.ResponseWriter, r *http.Request, db *sql.DB, userID int64, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if c, err := r.Cookie(CustomerCookie); err == nil && c.Value != "" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM core_sessions WHERE token_hash = ?`, hashToken(c.Value)); err != nil {
			return err
		}
	}
	n := now.Unix()
	if _, err := tx.ExecContext(ctx, `DELETE FROM core_sessions WHERE user_id = ? AND (expires_at <= ? OR last_seen <= ?)`,
		userID, n, n-int64(sessionIdle/time.Second)); err != nil {
		return err
	}
	token := randomToken()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO core_sessions (token_hash, user_id, created_at, last_seen, expires_at, csrf) VALUES (?, ?, ?, ?, ?, ?)`,
		hashToken(token), userID, n, n, n+int64(sessionMax/time.Second), randomToken()); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	setCustomerCookie(w, r, token, int(sessionMax/time.Second))
	return nil
}

func setCustomerCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: CustomerCookie, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: CookieSecure(r), SameSite: http.SameSiteLaxMode})
}

// EndCustomerSession löscht die Session der Anfrage und das Cookie.
func EndCustomerSession(ctx context.Context, w http.ResponseWriter, r *http.Request, db *sql.DB) error {
	setCustomerCookie(w, r, "", -1)
	c, err := r.Cookie(CustomerCookie)
	if err != nil || c.Value == "" {
		return nil
	}
	_, err = db.ExecContext(ctx, `DELETE FROM core_sessions WHERE token_hash = ?`, hashToken(c.Value))
	return err
}

// LoadCustomer liest die Kundensitzung aus dem Cookie (nil = keine).
func LoadCustomer(r *http.Request, db *sql.DB, now time.Time) (*Customer, error) {
	c, err := r.Cookie(CustomerCookie)
	if err != nil || c.Value == "" {
		return nil, nil
	}
	ctx := r.Context()
	h := hashToken(c.Value)
	var cu Customer
	var role string
	var lastSeen, expires int64
	err = db.QueryRowContext(ctx,
		`SELECT s.user_id, u.email, u.role, s.csrf, s.last_seen, s.expires_at
		 FROM core_sessions s JOIN core_users u ON u.id = s.user_id WHERE s.token_hash = ?`, h).
		Scan(&cu.ID, &cu.Email, &role, &cu.CSRF, &lastSeen, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if role != RoleCustomer {
		return nil, nil
	}
	n := now.Unix()
	if n >= expires || n-lastSeen >= int64(sessionIdle/time.Second) {
		_, err := db.ExecContext(ctx, `DELETE FROM core_sessions WHERE token_hash = ?`, h)
		return nil, err
	}
	if n-lastSeen >= int64(lastSeenInterval/time.Second) {
		if _, err := db.ExecContext(ctx, `UPDATE core_sessions SET last_seen = ? WHERE token_hash = ?`, n, h); err != nil {
			return nil, err
		}
	}
	cu.hash = h
	return &cu, nil
}

// RequireCustomer schützt eine Konto-Seite: ohne Kundensitzung → Anmeldung;
// POST nur mit Origin-Prüfung und dem CSRF-Token der Session (Feld „csrf“).
func RequireCustomer(db *sql.DB, h http.HandlerFunc) http.Handler {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		cu, err := LoadCustomer(r, db, time.Now())
		if err != nil {
			http.Error(w, msgInternal, http.StatusInternalServerError)
			return
		}
		if cu == nil {
			if safeMethod(r.Method) {
				http.Redirect(w, r, PathAccountLogin, http.StatusSeeOther)
				return
			}
			http.Error(w, "Bitte anmelden.", http.StatusUnauthorized)
			return
		}
		if !safeMethod(r.Method) {
			r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
			got := r.PostFormValue(CSRFField)
			if cu.CSRF == "" || subtle.ConstantTimeCompare([]byte(got), []byte(cu.CSRF)) != 1 {
				http.Error(w, msgBadCSRF, http.StatusForbidden)
				return
			}
		}
		h(w, r.WithContext(context.WithValue(r.Context(), customerCtxKey{}, cu)))
	})
	return publicCOP.Handler(inner)
}

// CustomerPassword prüft das Passwort eines Kontos (Konto löschen, E-Mail ändern).
func CustomerPassword(ctx context.Context, db *sql.DB, userID int64, password string) (bool, error) {
	var hash []byte
	if err := db.QueryRowContext(ctx, `SELECT password_hash FROM core_users WHERE id = ?`, userID).Scan(&hash); err != nil {
		return false, err
	}
	if len(password) > maxPasswordBytes {
		return false, nil
	}
	return bcrypt.CompareHashAndPassword(hash, []byte(password)) == nil, nil
}

// SetCustomerPassword setzt ein neues Passwort und beendet alle Sessions.
func SetCustomerPassword(ctx context.Context, db *sql.DB, userID int64, password string, cost int) error {
	if field, msg := validatePassword(password, password); field != "" {
		return errors.New(msg)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost(cost))
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := setPasswordTx(ctx, tx, userID, string(hash)); err != nil {
		return err
	}
	return tx.Commit()
}

// CustomerByEmail liefert ID und Rolle eines Kontos (ok = false: keines).
func CustomerByEmail(ctx context.Context, db *sql.DB, email string) (id int64, role string, ok bool, err error) {
	err = db.QueryRowContext(ctx, `SELECT id, role FROM core_users WHERE email = ?`, email).Scan(&id, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", false, nil
	}
	return id, role, err == nil, err
}

// NewAccountPasswordLink erzeugt einen einmaligen Link zum Festlegen des
// Passworts eines Kundenkontos unter /konto/passwort-neu.
func NewAccountPasswordLink(ctx context.Context, db *sql.DB, settings Settings, userID int64, ttl time.Duration) (string, error) {
	return newPasswordLink(ctx, db, settings, userID, ttl, PathAccountReset)
}

// PasswordTokenValid prüft ein Token, ohne es zu verbrauchen.
func PasswordTokenValid(ctx context.Context, db *sql.DB, token string, now time.Time) (bool, error) {
	if token == "" {
		return false, nil
	}
	var n int
	err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM core_password_resets r JOIN core_users u ON u.id = r.user_id
		 WHERE r.token_hash = ? AND r.used_at IS NULL AND r.expires_at > ? AND u.role = ?`,
		hashToken(token), now.Unix(), RoleCustomer).Scan(&n)
	return n == 1, err
}

// RedeemAccountPassword verbraucht das Token und setzt das Passwort eines
// Kundenkontos. Fehler ErrTokenInvalid oder eine Meldung der Passwortregeln.
func RedeemAccountPassword(ctx context.Context, db *sql.DB, token, password string, cost int, now time.Time) (int64, error) {
	if field, msg := validatePassword(password, password); field != "" {
		return 0, errors.New(msg)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost(cost))
	if err != nil {
		return 0, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var userID int64
	err = tx.QueryRowContext(ctx,
		`UPDATE core_password_resets SET used_at = ? WHERE token_hash = ? AND used_at IS NULL AND expires_at > ?
		 AND user_id IN (SELECT id FROM core_users WHERE role = ?) RETURNING user_id`,
		now.Unix(), hashToken(token), now.Unix(), RoleCustomer).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrTokenInvalid
	}
	if err != nil {
		return 0, err
	}
	if err := setPasswordTx(ctx, tx, userID, string(hash)); err != nil {
		return 0, err
	}
	return userID, tx.Commit()
}

// RequestEmailChange legt einen Bestätigungslink für eine neue Adresse an.
// Ältere offene Änderungen des Kontos verfallen. ErrEmailTaken, wenn es für
// die Adresse schon ein Konto gibt.
func RequestEmailChange(ctx context.Context, db *sql.DB, settings Settings, userID int64, newEmail string, now time.Time) (string, error) {
	base, err := settings.Get(ctx, KeySiteURL)
	if err != nil {
		return "", err
	}
	if base == "" {
		return "", errors.New("Die Adresse der Website fehlt (Admin → Website).")
	}
	if _, _, taken, err := CustomerByEmail(ctx, db, newEmail); err != nil {
		return "", err
	} else if taken {
		return "", ErrEmailTaken
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM core_email_changes WHERE user_id = ? OR expires_at <= ?`, userID, now.Unix()); err != nil {
		return "", err
	}
	token := randomToken()
	if _, err := tx.ExecContext(ctx, `INSERT INTO core_email_changes (token_hash, user_id, new_email, expires_at) VALUES (?, ?, ?, ?)`,
		hashToken(token), userID, newEmail, now.Add(emailChangeTTL).Unix()); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return strings.TrimRight(base, "/") + PathAccountEmail + "?token=" + url.QueryEscape(token), nil
}

// ConfirmEmailChange übernimmt die neue Adresse. Alle Sessions des Kontos
// enden (die alte Adresse meldet sich nirgends mehr an).
func ConfirmEmailChange(ctx context.Context, db *sql.DB, token string, now time.Time) error {
	if token == "" {
		return ErrTokenInvalid
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var userID int64
	var email string
	err = tx.QueryRowContext(ctx, `DELETE FROM core_email_changes WHERE token_hash = ? AND expires_at > ? RETURNING user_id, new_email`,
		hashToken(token), now.Unix()).Scan(&userID, &email)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrTokenInvalid
	}
	if err != nil {
		return err
	}
	var taken int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM core_users WHERE email = ? AND id != ?`, email, userID).Scan(&taken); err != nil {
		return err
	}
	if taken > 0 {
		return ErrEmailTaken
	}
	res, err := tx.ExecContext(ctx, `UPDATE core_users SET email = ? WHERE id = ? AND role = ?`, email, userID, RoleCustomer)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrTokenInvalid
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM core_sessions WHERE user_id = ?`, userID); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteCustomer löscht ein Kundenkonto samt Sessions und offenen Links.
// Andere Rollen löscht es nie.
func DeleteCustomer(ctx context.Context, db *sql.DB, userID int64) error {
	res, err := db.ExecContext(ctx, `DELETE FROM core_users WHERE id = ? AND role = ?`, userID, RoleCustomer)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrNoUser
	}
	return nil
}

// LimitAttempt zählt eine Anfrage (z. B. Registrierung, Passwort vergessen)
// für E-Mail und IP und meldet, ob das Limit erreicht ist (15 Minuten,
// 5 je Adresse, 20 je IP). prefix trennt die Zähler („konto-reg-“).
func LimitAttempt(ctx context.Context, db *sql.DB, prefix, email, ip string, now time.Time) (bool, error) {
	keys := limitKeys(prefix, email, ip)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	blocked, err := tooMany(ctx, tx, now, keys)
	if err != nil || blocked {
		return blocked, err
	}
	if err := recordAttempt(ctx, tx, now, keys); err != nil {
		return false, err
	}
	return false, tx.Commit()
}

// MinPasswordLen ist die Mindestlänge eines Passworts (Zeichen).
const MinPasswordLen = minPasswordRunes
