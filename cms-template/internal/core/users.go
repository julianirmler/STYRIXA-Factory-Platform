package core

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Konten anlegen, Rollen ändern, löschen (Session 4.4, für das Users-Modul).
// core_users gehört dem Kern; Module ändern sie nur über diese Funktionen.

// InviteTTL: so lange gilt der Link einer Einladung.
const InviteTTL = 7 * 24 * time.Hour

var (
	ErrLastAdmin  = errors.New("Das letzte Administrator-Konto kann nicht entfernt oder herabgestuft werden.")
	ErrEmailTaken = errors.New("Für diese E-Mail-Adresse gibt es schon ein Konto.")
	ErrBadRole    = errors.New("Unbekannte Rolle.")
	ErrNoUser     = errors.New("Das Konto gibt es nicht.")
)

// CreateInvitedUser legt ein Konto ohne nutzbares Passwort an. Der Hash
// gehört zu einem verworfenen Zufallspasswort und hat dieselben Kosten wie
// echte – die Antwortzeit beim Login verrät nichts über offene Einladungen.
func CreateInvitedUser(ctx context.Context, db *sql.DB, email, role string) (int64, error) {
	if !ValidRole(role) {
		return 0, ErrBadRole
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(randomToken()[:40]), defaultBcryptCost)
	if err != nil {
		return 0, err
	}
	res, err := db.ExecContext(ctx, `INSERT INTO core_users (email, password_hash, role) VALUES (?, ?, ?)
		ON CONFLICT (email) DO NOTHING`, email, string(hash), role)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrEmailTaken
	}
	return res.LastInsertId()
}

// NewPasswordLink erzeugt einen einmaligen Link zum Festlegen des Passworts
// (Einladung, ttl = InviteTTL) auf Basis von site.url. Ältere offene Links des
// Kontos verfallen.
func NewPasswordLink(ctx context.Context, db *sql.DB, settings Settings, userID int64, ttl time.Duration) (string, error) {
	return newPasswordLink(ctx, db, settings, userID, ttl, PathReset)
}

func newPasswordLink(ctx context.Context, db *sql.DB, settings Settings, userID int64, ttl time.Duration, path string) (string, error) {
	base, err := settings.Get(ctx, KeySiteURL)
	if err != nil {
		return "", err
	}
	if base == "" {
		return "", errors.New("Die Adresse der Website fehlt (Admin → Website).")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	if _, err := tx.ExecContext(ctx, `DELETE FROM core_password_resets WHERE user_id = ? OR expires_at <= ?`, userID, now); err != nil {
		return "", err
	}
	token := randomToken()
	if _, err := tx.ExecContext(ctx, `INSERT INTO core_password_resets (token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
		hashToken(token), userID, now+int64(ttl/time.Second)); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return strings.TrimRight(base, "/") + path + "?token=" + url.QueryEscape(token), nil
}

// SetUserRole ändert die Rolle und beendet alle Sessions des Kontos (die
// Rechte gelten sofort, auch für offene Tabs).
func SetUserRole(ctx context.Context, db *sql.DB, userID int64, role string) error {
	if !ValidRole(role) {
		return ErrBadRole
	}
	return userChange(ctx, db, userID, role != RoleAdmin, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE core_users SET role = ? WHERE id = ?`, role, userID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM core_sessions WHERE user_id = ?`, userID)
		return err
	})
}

// DeleteUser löscht ein Konto samt Sessions (ON DELETE CASCADE).
func DeleteUser(ctx context.Context, db *sql.DB, userID int64) error {
	return userChange(ctx, db, userID, true, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM core_users WHERE id = ?`, userID)
		return err
	})
}

// EndSessions meldet ein Konto überall ab (z. B. nach Zurücksetzen der 2FA).
func EndSessions(ctx context.Context, db *sql.DB, userID int64) error {
	_, err := db.ExecContext(ctx, `DELETE FROM core_sessions WHERE user_id = ?`, userID)
	return err
}

// userChange prüft in einer Transaktion, dass es das Konto gibt und – wenn es
// seine Admin-Rolle verliert – danach noch ein anderes Admin-Konto bleibt.
func userChange(ctx context.Context, db *sql.DB, userID int64, losesAdmin bool, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil) // IMMEDIATE: parallele Änderungen warten
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var role string
	err = tx.QueryRowContext(ctx, `SELECT role FROM core_users WHERE id = ?`, userID).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNoUser
	}
	if err != nil {
		return err
	}
	if losesAdmin && role == RoleAdmin {
		var others int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM core_users WHERE role = 'admin' AND id != ?`, userID).Scan(&others); err != nil {
			return err
		}
		if others == 0 {
			return ErrLastAdmin
		}
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
