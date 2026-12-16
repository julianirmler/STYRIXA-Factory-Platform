//go:build mod_content && mod_dashboard && mod_design && mod_media && mod_seo && mod_shop && mod_users

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Abnahme Session 4.4: Mindestrolle je Admin-Route, serverseitig durchgesetzt.
// Läuft mit allen Modulen („make test“). Jede Route aus dem Quelltext der
// Module muss in der Tabelle stehen – eine neue Route ohne Eintrag lässt den
// Test scheitern.
var routeRoles = map[string]string{
	// Kern
	"GET /admin/website":  core.RoleAdmin,
	"POST /admin/website": core.RoleAdmin,
	// Kern: Rechtliches (Session 5.1)
	"GET /admin/rechtliches":            core.RoleAdmin,
	"POST /admin/rechtliches/betreiber": core.RoleAdmin,
	"POST /admin/rechtliches/register":  core.RoleAdmin,
	"POST /admin/rechtliches/vorlage":   core.RoleAdmin,
	// Kern: Datenschutz – Auskunft, Anonymisierung, Textbausteine (Session 5.9)
	"GET /admin/datenschutz":                core.RoleAdmin,
	"POST /admin/datenschutz/auskunft":      core.RoleAdmin,
	"POST /admin/datenschutz/anonymisieren": core.RoleAdmin,
	// Kern: Lotse – Hilfe-Center und Kontexthilfe (Session L.1)
	"GET /admin/hilfe":      core.RoleAuthor,
	"GET /admin/hilfe/{id}": core.RoleAuthor,
	// Dashboard
	"GET /admin":     core.RoleAuthor,
	"GET /admin/{$}": core.RoleAuthor,
	// Design (Session 4.5): nur Admins
	"GET /admin/design":               core.RoleAdmin,
	"GET /admin/design/{$}":           core.RoleAdmin,
	"POST /admin/design/template":     core.RoleAdmin,
	"POST /admin/design/tokens":       core.RoleAdmin,
	"POST /admin/design/tokens/reset": core.RoleAdmin,

	"GET /admin/themes":                           core.RoleAdmin,
	"GET /admin/themes/{$}":                       core.RoleAdmin,
	"POST /admin/themes/upload":                   core.RoleAdmin,
	"POST /admin/themes/activate":                 core.RoleAdmin,
	"POST /admin/themes/rollback":                 core.RoleAdmin,
	"POST /admin/themes/builtin":                  core.RoleAdmin,
	"POST /admin/themes/delete":                   core.RoleAdmin,
	"GET /admin/themes/{id}/{version}/screenshot": core.RoleAdmin,
	"GET /admin/themes/import":                    core.RoleAdmin,
	"POST /admin/themes/import":                   core.RoleAdmin,
	"GET /admin/themes/import/{id}":               core.RoleAdmin,
	"POST /admin/themes/import/{id}/start":        core.RoleAdmin,
	"POST /admin/themes/import/{id}/discard":      core.RoleAdmin,
	"POST /admin/themes/import/{id}/step":         core.RoleAdmin,
	"GET /admin/themes/import/{id}/image/{seq}":   core.RoleAdmin,
	"POST /admin/themes/import/{id}/image/{seq}":  core.RoleAdmin,
	"POST /admin/themes/import/{id}/undo":         core.RoleAdmin,
	"POST /admin/design/legal":                    core.RoleAdmin,
	"POST /admin/design/fonts":                    core.RoleAdmin,
	"POST /admin/design/fonts/{id}/delete":        core.RoleAdmin,
	"POST /admin/design/logo":                     core.RoleAdmin,
	"POST /admin/design/logo/delete":              core.RoleAdmin,
	// Content
	"GET /admin/content":                                     core.RoleAuthor,
	"GET /admin/content/{$}":                                 core.RoleAuthor,
	"POST /admin/content/pages":                              core.RoleAuthor,
	"GET /admin/content/pages/{id}":                          core.RoleAuthor,
	"POST /admin/content/pages/{id}/draft":                   core.RoleAuthor,
	"POST /admin/content/pages/{id}/settings":                core.RoleAuthor,
	"GET /admin/content/pages/{id}/preview":                  core.RoleAuthor,
	"POST /admin/content/pages/{id}/format":                  core.RoleAuthor,
	"POST /admin/content/pages/{id}/revisions/{rev}/restore": core.RoleAuthor,
	"POST /admin/content/pages/{id}/publish":                 core.RoleEditor,
	"POST /admin/content/pages/{id}/unpublish":               core.RoleEditor,
	"POST /admin/content/pages/{id}/delete":                  core.RoleEditor,
	// Media
	"GET /admin/media/api":                  core.RoleAuthor,
	"POST /admin/media/upload":              core.RoleAuthor,
	"GET /admin/media":                      core.RoleEditor,
	"GET /admin/media/{$}":                  core.RoleEditor,
	"POST /admin/media/folders":             core.RoleEditor,
	"POST /admin/media/folders/{id}/rename": core.RoleEditor,
	"POST /admin/media/folders/{id}/delete": core.RoleEditor,
	"GET /admin/media/files/{id}":           core.RoleEditor,
	"POST /admin/media/files/{id}":          core.RoleEditor,
	"POST /admin/media/files/{id}/delete":   core.RoleAdmin,
	// SEO
	"GET /admin/seo/pages/{id}":        core.RoleEditor,
	"POST /admin/seo/pages/{id}":       core.RoleEditor,
	"GET /admin/seo":                   core.RoleAdmin,
	"GET /admin/seo/{$}":               core.RoleAdmin,
	"POST /admin/seo/google":           core.RoleAdmin,
	"POST /admin/seo/org":              core.RoleAdmin,
	"POST /admin/seo/analytics":        core.RoleAdmin,
	"POST /admin/seo/robots":           core.RoleAdmin,
	"POST /admin/seo/redirects":        core.RoleAdmin,
	"POST /admin/seo/redirects/delete": core.RoleAdmin,
	// Shop
	"GET /admin/shop/orders":                                 core.RoleAdmin,
	"GET /admin/shop/orders/{number}":                        core.RoleAdmin,
	"POST /admin/shop/orders/{number}/paid":                  core.RoleAdmin,
	"POST /admin/shop/orders/{number}/cancel":                core.RoleAdmin,
	"POST /admin/shop/orders/{number}/mail/{id}":             core.RoleAdmin,
	"POST /admin/shop/orders/{number}/downloads":             core.RoleAdmin,
	"GET /admin/shop/orders/{number}/vertragsunterlagen.pdf": core.RoleAdmin,
	"POST /admin/shop/orders/{number}/shipped":               core.RoleAdmin,
	"GET /admin/shop/orders/{number}/beleg/{id}":             core.RoleAdmin,
	"POST /admin/shop/orders/{number}/refund":                core.RoleAdmin,
	"POST /admin/shop/orders/{number}/refund/{id}/retry":     core.RoleAdmin,
	// Shop: Widerrufe (Session 5.7)
	"GET /admin/shop/widerrufe":                    core.RoleAdmin,
	"GET /admin/shop/widerrufe/{id}":               core.RoleAdmin,
	"POST /admin/shop/widerrufe/{id}/status":       core.RoleAdmin,
	"POST /admin/shop/widerrufe/{id}/nachricht":    core.RoleAdmin,
	"POST /admin/shop/widerrufe/{id}/bestellung":   core.RoleAdmin,
	"POST /admin/shop/widerrufe/{id}/bestaetigung": core.RoleAdmin,
	"POST /admin/shop/widerrufe/{id}/mail/{mail}":  core.RoleAdmin,
	// Shop: Produkte und Kategorien (Session 5.2) – Preise, Varianten anlegen und Löschen nur Admin
	"GET /admin/shop/products":                        core.RoleEditor,
	"POST /admin/shop/products":                       core.RoleEditor,
	"GET /admin/shop/products/{id}":                   core.RoleEditor,
	"POST /admin/shop/products/{id}":                  core.RoleEditor,
	"POST /admin/shop/products/{id}/delete":           core.RoleAdmin,
	"POST /admin/shop/products/{id}/variants":         core.RoleAdmin,
	"POST /admin/shop/variants/{id}":                  core.RoleEditor,
	"POST /admin/shop/variants/{id}/delete":           core.RoleAdmin,
	"POST /admin/shop/products/{id}/downloads":        core.RoleEditor,
	"GET /admin/shop/products/{id}/garantielabel.svg": core.RoleEditor,
	"POST /admin/shop/products/{id}/garantielabel":    core.RoleEditor,
	"POST /admin/shop/downloads/{id}/delete":          core.RoleAdmin,
	"GET /admin/shop/taxes":                           core.RoleAdmin,
	"POST /admin/shop/taxes/oss":                      core.RoleAdmin,
	"POST /admin/shop/taxes/rates":                    core.RoleAdmin,
	"POST /admin/shop/taxes/rates/delete":             core.RoleAdmin,
	"GET /admin/shop/taxes/oss.csv":                   core.RoleAdmin,
	"GET /admin/shop/categories":                      core.RoleEditor,
	"POST /admin/shop/categories":                     core.RoleEditor,
	"POST /admin/shop/categories/{id}":                core.RoleEditor,
	"POST /admin/shop/categories/{id}/delete":         core.RoleAdmin,
	"GET /admin/shop/coupons":                         core.RoleAdmin,
	"GET /admin/shop/settings":                        core.RoleAdmin,
	"POST /admin/shop/settings/shipping":              core.RoleAdmin,
	"POST /admin/shop/settings/shipping/{id}":         core.RoleAdmin,
	"POST /admin/shop/settings/shipping/{id}/delete":  core.RoleAdmin,
	"POST /admin/shop/settings/stripe":                core.RoleAdmin,
	"POST /admin/shop/settings/prepayment":            core.RoleAdmin,
	// Users
	"GET /admin/users":                 core.RoleAdmin,
	"POST /admin/users":                core.RoleAdmin,
	"POST /admin/users/{id}/role":      core.RoleAdmin,
	"POST /admin/users/{id}/invite":    core.RoleAdmin,
	"POST /admin/users/{id}/2fa-reset": core.RoleAdmin,
	"POST /admin/users/{id}/delete":    core.RoleAdmin,
	"GET /admin/users/aktivitaet":      core.RoleAdmin,
	"GET /admin/konto/2fa":             core.RoleAuthor,
	"POST /admin/konto/2fa":            core.RoleAuthor,
	"POST /admin/konto/2fa/codes":      core.RoleAuthor,
	"POST /admin/konto/2fa/aus":        core.RoleAuthor,
}

var (
	routeLiteral = regexp.MustCompile(`"((?:GET|POST|PUT|PATCH|DELETE) /admin[^"]*)"`)
	// Muster aus Konstanten wären für den Abgleich unsichtbar.
	routeComputed = regexp.MustCompile(`mux\.Handle(?:Func)?\("[A-Z]+ "\s*\+`)
)

func TestRouteTableComplete(t *testing.T) {
	seen := map[string]bool{}
	err := filepath.WalkDir("../../internal/modules", func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range routeLiteral.FindAllStringSubmatch(string(src), -1) {
			seen[m[1]] = true
			if _, ok := routeRoles[m[1]]; !ok {
				t.Errorf("%s: Route %q fehlt in routeRoles (Mindestrolle festlegen)", p, m[1])
			}
		}
		for _, loc := range routeComputed.FindAllStringIndex(string(src), -1) {
			line := string(src[loc[0]:min(len(src), loc[1]+40)])
			if !strings.Contains(line, "llmsPath") { // öffentlich: /llms.txt
				t.Errorf("%s: Route aus Konstante (%s…) – bitte als Literal schreiben", p, line)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for r := range routeRoles {
		_, path, _ := strings.Cut(r, " ")
		core := strings.HasPrefix(path, "/admin/website") || strings.HasPrefix(path, "/admin/rechtliches") || strings.HasPrefix(path, "/admin/datenschutz") || strings.HasPrefix(path, "/admin/hilfe") // Routen des Kerns
		if !seen[r] && !core {
			t.Errorf("Route %q steht in der Tabelle, aber in keinem Modul", r)
		}
	}
}

func sha(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// roleDenied: 403 der Rollenprüfung (Kern oder RequireRole) – nicht ein 403
// aus der Fachlogik eines Handlers (z. B. „Admins können 2FA nicht abschalten“).
func roleDenied(w *httptest.ResponseRecorder) bool {
	b := w.Body.String()
	return w.Code == http.StatusForbidden &&
		(strings.Contains(b, "Dafür fehlt die Berechtigung.") || strings.Contains(b, "keinen Zugang zum Admin-Bereich"))
}

// TestRolesPerRoute: jede Route × jede Rolle über den echten Handler (Login,
// CSRF und Mindestrolle wie im Betrieb). Gesperrt = 403 der Rollenprüfung;
// alles andere (200, 303 zur Seite, 400, 404 …) = Rollenprüfung bestanden.
func TestRolesPerRoute(t *testing.T) {
	dataDir := t.TempDir()
	db, err := core.OpenDB(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	mods, err := core.Modules()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := core.Migrate(ctx, db, mods); err != nil {
		t.Fatal(err)
	}
	st := core.SettingsStore{DB: db}
	_ = st.Set(ctx, core.KeyInstalledAt, time.Now().UTC().Format(time.RFC3339))
	_ = st.Set(ctx, core.KeySiteURL, "https://example.at")
	h, _, err := newHandler(db, dataDir, mods)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().Unix()
	tokens := map[string]string{}
	for i, role := range core.Roles {
		res, err := db.Exec(`INSERT INTO core_users (email, password_hash, role) VALUES (?, 'x', ?)`, role+"@example.at", role)
		if err != nil {
			t.Fatal(err)
		}
		uid, _ := res.LastInsertId()
		tok := strings.Repeat(string(rune('a'+i)), 43)
		if _, err := db.Exec(`INSERT INTO core_sessions (token_hash, user_id, created_at, last_seen, expires_at, csrf) VALUES (?, ?, ?, ?, ?, ?)`,
			sha(tok), uid, now, now, now+3600, "csrf-"+role); err != nil {
			t.Fatal(err)
		}
		// Admins brauchen eine eingerichtete 2FA, sonst landet jede Anfrage auf der Einrichtung.
		if _, err := db.Exec(`INSERT INTO users_totp (user_id, secret, confirmed_at, created_at) VALUES (?, zeroblob(20), ?, ?)`, uid, now, now); err != nil {
			t.Fatal(err)
		}
		tokens[role] = tok
	}

	fill := strings.NewReplacer("{$}", "", "{id}", "1", "{rev}", "1", "{number}", "1")
	for pattern, min := range routeRoles {
		method, path, _ := strings.Cut(pattern, " ")
		path = fill.Replace(path)
		for _, role := range append([]string{""}, core.Roles...) {
			r := httptest.NewRequest(method, path, strings.NewReader(""))
			r.Host = "example.at"
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if role != "" {
				r.AddCookie(&http.Cookie{Name: core.SessionCookie, Value: tokens[role]})
				r.Header.Set(core.CSRFHeader, "csrf-"+role)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			switch {
			case role == "":
				if w.Code != http.StatusSeeOther && w.Code != http.StatusUnauthorized {
					t.Errorf("%s ohne Login: %d", pattern, w.Code)
				}
			case role != core.RoleCustomer && core.RoleAtLeast(role, min):
				if roleDenied(w) || w.Code == http.StatusUnauthorized || w.Header().Get("Location") == core.PathLogin {
					t.Errorf("%s als %s: %d, erwartet Zugriff (Mindestrolle %s)\n%s", pattern, role, w.Code, min, w.Body)
				}
			default:
				if !roleDenied(w) {
					t.Errorf("%s als %s: %d, erwartet 403 (Mindestrolle %s)", pattern, role, w.Code, min)
				}
			}
		}
	}
}
