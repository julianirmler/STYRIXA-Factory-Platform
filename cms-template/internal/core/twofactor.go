package core

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Zweiter Faktor und Aktivitätsprotokoll (Session 4.4). Der Kern kennt nur
// diese Schnittstellen; TOTP und Protokoll liegen im Users-Modul. Ohne ein
// Modul, das sie implementiert, bleibt der Login wie bisher.

// SecondFactor implementiert höchstens ein Modul (Users).
type SecondFactor interface {
	// TwoFactorEnabled meldet, ob das Konto einen zweiten Faktor eingerichtet hat.
	TwoFactorEnabled(ctx context.Context, userID int64) (bool, error)
	// VerifySecondFactor prüft einen Code (TOTP oder Wiederherstellungscode) und
	// verbraucht ihn. Ein Code darf nie zweimal gelten.
	VerifySecondFactor(ctx context.Context, userID int64, code string) (bool, error)
	// TwoFactorSetupPath ist die Admin-Seite zum Einrichten (Rolle Autor).
	// Admins ohne zweiten Faktor landen dort, bevor sie weiterarbeiten dürfen.
	TwoFactorSetupPath() string
}

// ActivityLogger implementiert ein Modul, das Ereignisse protokolliert
// (Users). Fehler behandelt das Modul selbst – ein Protokollfehler darf keine
// Anmeldung verhindern. target ist ein kurzer lesbarer Text (z. B. E-Mail),
// nie ein Geheimnis.
type ActivityLogger interface {
	LogActivity(ctx context.Context, userID int64, action, target string)
}

// Aktionen, die der Kern protokolliert.
const (
	ActLogin         = "login"
	ActLogout        = "logout"
	ActLoginFailed2F = "login_2fa_failed"
	ActPasswordReset = "password_reset"
)

// LogActivity gibt ein Ereignis an alle ActivityLogger unter mods weiter.
func LogActivity(ctx context.Context, mods []Module, userID int64, action, target string) {
	for _, m := range mods {
		if l, ok := m.(ActivityLogger); ok {
			l.LogActivity(ctx, userID, action, target)
		}
	}
}

func secondFactor(mods []Module) SecondFactor {
	for _, m := range mods {
		if sf, ok := m.(SecondFactor); ok {
			return sf
		}
	}
	return nil
}

const (
	PathLoginCode = "/admin/login/code"
	pendingCookie = "styrixa_pending"
	pendingTTL    = 5 * time.Minute
	maxCodeTries  = 5

	msgBadCode       = "Der Code ist falsch oder abgelaufen."
	msgPendingGone   = "Die Anmeldung ist abgelaufen. Bitte erneut mit E-Mail und Passwort anmelden."
	msgSetup2FAFirst = "Bitte zuerst die Zwei-Faktor-Anmeldung einrichten."
)

func (a *Auth) setPendingCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: pendingCookie, Value: value, Path: PathLoginCode, MaxAge: maxAge,
		HttpOnly: true, Secure: !isLocalHost(r.Host), SameSite: http.SameSiteStrictMode,
	})
}

// startPending legt nach richtigem Passwort eine ausstehende Anmeldung an.
func (a *Auth) startPending(ctx context.Context, userID int64) (string, error) {
	now := a.now().Unix()
	if _, err := a.DB.ExecContext(ctx, `DELETE FROM core_login_pending WHERE expires_at <= ?`, now); err != nil {
		return "", err
	}
	token := randomToken()
	_, err := a.DB.ExecContext(ctx, `INSERT INTO core_login_pending (token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
		hashToken(token), userID, now+int64(pendingTTL/time.Second))
	return token, err
}

// pending liefert Benutzer und Token-Hash der ausstehenden Anmeldung (0 = keine).
func (a *Auth) pending(r *http.Request) (userID int64, hash string, err error) {
	c, err := r.Cookie(pendingCookie)
	if err != nil || c.Value == "" {
		return 0, "", nil
	}
	hash = hashToken(c.Value)
	err = a.DB.QueryRowContext(r.Context(),
		`SELECT user_id FROM core_login_pending WHERE token_hash = ? AND expires_at > ? AND attempts < ?`,
		hash, a.now().Unix(), maxCodeTries).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", nil
	}
	return userID, hash, err
}

func (a *Auth) codeForm(w http.ResponseWriter, r *http.Request) {
	uid, _, err := a.pending(r)
	if err != nil {
		slog.Error("auth: ausstehende Anmeldung", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	if uid == 0 {
		http.Redirect(w, r, PathLogin, http.StatusSeeOther)
		return
	}
	a.render(w, http.StatusOK, "code", authPage{})
}

func (a *Auth) code(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Ungültiges Formular.", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	sf := secondFactor(a.Mods)
	uid, hash, err := a.pending(r)
	if err != nil {
		slog.Error("auth: ausstehende Anmeldung", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	if uid == 0 || sf == nil {
		a.setPendingCookie(w, r, "", -1)
		a.render(w, http.StatusUnauthorized, "login", authPage{Error: msgPendingGone})
		return
	}
	// Versuch vor der Prüfung zählen (pro ausstehender Anmeldung und pro Konto).
	keys := []limitKey{{"totp:" + strconv.FormatInt(uid, 10), maxPerEmail}, {"ip:" + ClientIP(r), maxPerIP}}
	_, blocked, err := a.reserveAttempt(ctx, keys)
	if err == nil {
		_, err = a.DB.ExecContext(ctx, `UPDATE core_login_pending SET attempts = attempts + 1 WHERE token_hash = ?`, hash)
	}
	if err != nil {
		slog.Error("auth: Rate-Limit", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	if blocked {
		a.render(w, http.StatusTooManyRequests, "code", authPage{Error: msgTooManyLogin})
		return
	}
	code := strings.TrimSpace(r.PostFormValue("code"))
	ok, err := sf.VerifySecondFactor(ctx, uid, code)
	if err != nil {
		slog.Error("auth: zweiter Faktor", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	if !ok {
		LogActivity(ctx, a.Mods, uid, ActLoginFailed2F, "")
		a.render(w, http.StatusUnauthorized, "code", authPage{Error: msgBadCode})
		return
	}
	if _, err := a.DB.ExecContext(ctx, `DELETE FROM core_login_pending WHERE user_id = ?`, uid); err != nil {
		slog.Warn("auth: ausstehende Anmeldung nicht gelöscht", "err", err)
	}
	if err := clearAttempts(ctx, a.DB, keys[0].key); err != nil {
		slog.Warn("auth: Fehlversuche nicht gelöscht", "err", err)
	}
	a.setPendingCookie(w, r, "", -1)
	a.finishLogin(w, r, uid)
}

// finishLogin legt die Session an (Passwort und ggf. zweiter Faktor geprüft).
func (a *Auth) finishLogin(w http.ResponseWriter, r *http.Request, userID int64) {
	// Session-Fixation: immer ein neues Token, ein mitgebrachtes wird verworfen.
	token, err := a.newSession(r.Context(), r, userID)
	if err != nil {
		slog.Error("auth: Session nicht anlegbar", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	a.setCookie(w, r, token, int(sessionMax/time.Second))
	slog.Info("auth: Login", "user", userID)
	LogActivity(r.Context(), a.Mods, userID, ActLogin, "")
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

// needsSetup: Admins müssen einen zweiten Faktor haben, sobald ein Modul ihn
// anbietet. Bis dahin ist nur die Einrichtungsseite (und Abmelden) erreichbar.
func (a *Auth) needsSetup(r *http.Request, s *session) (setupPath string, need bool, err error) {
	sf := secondFactor(a.Mods)
	if sf == nil || s.Role != RoleAdmin {
		return "", false, nil
	}
	setupPath = sf.TwoFactorSetupPath()
	p := r.URL.Path
	if p == PathLogout || p == setupPath || strings.HasPrefix(p, setupPath+"/") {
		return "", false, nil
	}
	ok, err := sf.TwoFactorEnabled(r.Context(), s.UserID)
	return setupPath, !ok, err
}
