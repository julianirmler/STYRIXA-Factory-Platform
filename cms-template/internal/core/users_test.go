package core

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestUserManagement(t *testing.T) {
	e := newAuthEnv(t)
	ctx := context.Background()
	st := SettingsStore{DB: e.db}

	id, err := CreateInvitedUser(ctx, e.db, "autor@example.at", RoleAuthor)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CreateInvitedUser(ctx, e.db, "AUTOR@example.at", RoleAuthor); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("doppelte E-Mail: %v", err)
	}
	if _, err := CreateInvitedUser(ctx, e.db, "x@example.at", "chef"); !errors.Is(err, ErrBadRole) {
		t.Fatalf("unbekannte Rolle: %v", err)
	}
	// Eingeladenes Konto kann sich vor dem Festlegen nicht anmelden.
	if w := e.req("POST", PathLogin, url.Values{"email": {"autor@example.at"}, "password": {""}}, reqOpt{}); w.Code != 401 {
		t.Fatalf("Login ohne Passwort: %d", w.Code)
	}

	link, err := NewPasswordLink(ctx, e.db, st, id, InviteTTL)
	if err != nil || !strings.HasPrefix(link, "https://example.at"+PathReset+"?token=") {
		t.Fatalf("Link %q: %v", link, err)
	}
	tok := strings.TrimPrefix(link, "https://example.at"+PathReset+"?token=")
	e.advance(6 * 24 * time.Hour) // Link gilt nach echter Uhr 7 Tage; die Test-Uhr liegt davor
	w := e.req("POST", PathReset, url.Values{"token": {tok}, "password": {"neues-passwort-123"}, "password2": {"neues-passwort-123"}}, reqOpt{})
	if w.Code != 200 {
		t.Fatalf("Einladung einlösen: %d", w.Code)
	}

	// Letzter Admin bleibt geschützt.
	if err := SetUserRole(ctx, e.db, e.user, RoleEditor); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("letzter Admin herabgestuft: %v", err)
	}
	if err := DeleteUser(ctx, e.db, e.user); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("letzter Admin gelöscht: %v", err)
	}
	if err := SetUserRole(ctx, e.db, id, RoleAdmin); err != nil {
		t.Fatal(err)
	}
	session := e.login(t, reqOpt{})
	if err := SetUserRole(ctx, e.db, e.user, RoleEditor); err != nil {
		t.Fatalf("Admin herabstufen, obwohl ein anderer bleibt: %v", err)
	}
	if w := e.req("GET", "/admin", nil, reqOpt{cookie: session}); w.Code != 303 {
		t.Fatalf("Session nach Rollenänderung noch gültig: %d", w.Code)
	}
	if err := DeleteUser(ctx, e.db, 9999); !errors.Is(err, ErrNoUser) {
		t.Fatalf("unbekanntes Konto: %v", err)
	}
	if err := DeleteUser(ctx, e.db, e.user); err != nil {
		t.Fatal(err)
	}
}
