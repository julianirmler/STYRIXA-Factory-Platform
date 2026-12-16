// Package users ist Modul 05 (mod_users): Benutzer und Rollen verwalten,
// Zwei-Faktor-Anmeldung (TOTP, RFC 6238) und Aktivitätsprotokoll.
// Rollen und ihre Durchsetzung liegen im Kern (core.RequireRole); dieses
// Modul liefert die Verwaltung und implementiert core.SecondFactor und
// core.ActivityLogger. Es wird nur über cmd/styrixa/mod_users.go
// (//go:build mod_users) importiert.
package users

import (
	"context"
	"embed"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

//go:embed migrations/*.sql
var migrations embed.FS

//go:embed templates/*.html
var templates embed.FS

// Hilfe-Artikel für den Lotsen (Session L.1).
//
//go:embed help/*.html
var help embed.FS

//go:embed static/*.css
var static embed.FS

const (
	PathUsers    = "/admin/users"
	PathActivity = "/admin/users/aktivitaet"
	PathTwoFA    = "/admin/konto/2fa"

	activityRetention = 180 * 24 * time.Hour
	setupTTL          = 15 * time.Minute // unbestätigte Einrichtung verfällt
)

type module struct {
	d    core.Deps
	now  func() time.Time
	mail core.Mailer // nil = SMTP aus den Settings
	cost int         // bcrypt-Kosten der Kundenkonten; 0 = Standard, Tests setzen MinCost
}

func (*module) ID() string         { return "users" }
func (*module) Requires() []string { return nil }
func (*module) Migrations() fs.FS {
	sub, _ := fs.Sub(migrations, "migrations")
	return sub
}

func (*module) Help() fs.FS {
	sub, _ := fs.Sub(help, "help")
	return sub
}

func (*module) HelpCategory() string { return "Benutzer" }

func (*module) Templates() fs.FS {
	sub, _ := fs.Sub(templates, "templates")
	return sub
}

func (*module) Assets() fs.FS {
	sub, _ := fs.Sub(static, "static")
	return sub
}

func (*module) AdminNav() []core.NavItem {
	return []core.NavItem{
		{Label: "Benutzer", Path: PathUsers, Icon: "users", Order: 80},
		{Label: "Anmeldung & 2FA", Path: PathTwoFA, Icon: "shield", Role: core.RoleAuthor, Order: 95},
	}
}

func (m *module) Mount(mux *http.ServeMux, d core.Deps) {
	m.d = d
	if m.now == nil {
		m.now = time.Now
	}
	// Ohne RequireRole gilt Admin (Standard des Kerns). Muster als Literale:
	// cmd/styrixa/roles_test.go liest sie aus dem Quelltext.
	mux.HandleFunc("GET /admin/users", m.list)
	mux.HandleFunc("POST /admin/users", m.invite)
	mux.HandleFunc("POST /admin/users/{id}/role", m.changeRole)
	mux.HandleFunc("POST /admin/users/{id}/invite", m.reinvite)
	mux.HandleFunc("POST /admin/users/{id}/2fa-reset", m.resetTwoFA)
	mux.HandleFunc("POST /admin/users/{id}/delete", m.remove)
	mux.HandleFunc("GET /admin/users/aktivitaet", m.activity)
	// Eigenes Konto: jede Rolle mit Admin-Zugang.
	mux.Handle("GET /admin/konto/2fa", core.RequireRole(core.RoleAuthor, m.twoFA))
	mux.Handle("POST /admin/konto/2fa", core.RequireRole(core.RoleAuthor, m.confirmTwoFA))
	mux.Handle("POST /admin/konto/2fa/codes", core.RequireRole(core.RoleAuthor, m.renewCodes))
	mux.Handle("POST /admin/konto/2fa/aus", core.RequireRole(core.RoleAuthor, m.disableTwoFA))
	// Kundenkonto unter /konto (Session 5.9), nur mit Konto-Bereichen anderer Module.
	m.mountAccount(mux)
}

// ---- core.SecondFactor ----

func (m *module) TwoFactorSetupPath() string { return PathTwoFA }

func (m *module) TwoFactorEnabled(ctx context.Context, userID int64) (bool, error) {
	var n int
	err := m.d.DB.QueryRowContext(ctx,
		`SELECT count(*) FROM users_totp WHERE user_id = ? AND confirmed_at IS NOT NULL`, userID).Scan(&n)
	return n == 1, err
}

// VerifySecondFactor nimmt einen TOTP-Code (6 Ziffern) oder einen
// Wiederherstellungscode an und verbraucht ihn atomar.
func (m *module) VerifySecondFactor(ctx context.Context, userID int64, code string) (bool, error) {
	code = trimCode(code)
	if isDigits(code) {
		return m.useTOTP(ctx, userID, code)
	}
	norm := normalizeRecovery(code)
	if norm == "" {
		return false, nil
	}
	res, err := m.d.DB.ExecContext(ctx,
		`UPDATE users_recovery SET used_at = ? WHERE user_id = ? AND code_hash = ? AND used_at IS NULL
		 AND EXISTS (SELECT 1 FROM users_totp WHERE user_id = ? AND confirmed_at IS NOT NULL)`,
		m.now().Unix(), userID, hashRecovery(norm), userID)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return false, nil
	}
	m.LogActivity(ctx, userID, actRecoveryUsed, "")
	return true, nil
}

// useTOTP prüft den Code gegen den bestätigten Schlüssel; der Zeitschritt
// wird nur gespeichert, wenn er neuer ist (parallele Anfragen: genau eine gewinnt).
func (m *module) useTOTP(ctx context.Context, userID int64, code string) (bool, error) {
	var secret []byte
	var last int64
	err := m.d.DB.QueryRowContext(ctx,
		`SELECT secret, last_step FROM users_totp WHERE user_id = ? AND confirmed_at IS NOT NULL`, userID).Scan(&secret, &last)
	if err != nil {
		return false, ignoreNoRows(err)
	}
	step, ok := matchTOTP(secret, code, m.now(), last)
	if !ok {
		return false, nil
	}
	res, err := m.d.DB.ExecContext(ctx, `UPDATE users_totp SET last_step = ? WHERE user_id = ? AND last_step < ?`, step, userID, step)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// ---- core.ActivityLogger ----

func (m *module) LogActivity(ctx context.Context, userID int64, action, target string) {
	if len(target) > 200 {
		target = target[:200]
	}
	if _, err := m.d.DB.ExecContext(context.WithoutCancel(ctx),
		`INSERT INTO users_activity (at, user_id, action, target) VALUES (?, ?, ?, ?)`,
		m.now().Unix(), userID, action, target); err != nil {
		slog.Error("users: Protokoll", "action", action, "err", err)
	}
}

// cleanup: Protokoll nach 180 Tagen und liegengebliebene Einrichtungen löschen.
func cleanup(ctx context.Context, d core.Deps) error {
	now := time.Now()
	if _, err := d.DB.ExecContext(ctx, `DELETE FROM users_activity WHERE at < ?`, now.Add(-activityRetention).Unix()); err != nil {
		return err
	}
	_, err := d.DB.ExecContext(ctx, `DELETE FROM users_totp WHERE confirmed_at IS NULL AND created_at < ?`, now.Add(-setupTTL).Unix())
	return err
}

func init() {
	core.Register(&module{})
	core.RegisterJob("users.cleanup", 24*time.Hour, cleanup)
}
