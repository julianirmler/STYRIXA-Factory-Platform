package core

import (
	"context"
	"net/http"
)

// Rollen und Mindestrolle je Admin-Route (Session 4.4).
//
// Jede Route unter /admin/ verlangt standardmäßig die Rolle Admin. Module
// öffnen eine Route für weitere Rollen, indem sie sie mit RequireRole
// registrieren:
//
//	mux.Handle("GET /admin/content", core.RequireRole(core.RoleAuthor, m.list))
//
// Auth.Require sieht vor dem Aufruf im Mux nach, welcher Handler die Anfrage
// bekommt; ist es keiner aus RequireRole, gilt Admin. Ein vergessenes
// RequireRole sperrt also aus, statt zu öffnen.

// Rollen der Konten (core_users.role), aufsteigend nach Rechten.
const (
	RoleCustomer = "customer" // Kundenkonto (Phase 5) – kein Admin-Zugang
	RoleAuthor   = "author"   // nur eigene Seiten, kein Veröffentlichen
	RoleEditor   = "editor"   // alle Inhalte bearbeiten und veröffentlichen, kein Raw-HTML
	RoleAdmin    = "admin"    // alles, inkl. Raw-HTML und Einstellungen
)

// Roles sind die Rollen, die ein Admin vergeben kann, absteigend nach Rechten.
var Roles = []string{RoleAdmin, RoleEditor, RoleAuthor, RoleCustomer}

// RoleLabel ist die deutsche Bezeichnung einer Rolle.
func RoleLabel(role string) string {
	switch role {
	case RoleAdmin:
		return "Administrator"
	case RoleEditor:
		return "Redakteur"
	case RoleAuthor:
		return "Autor"
	case RoleCustomer:
		return "Kunde"
	}
	return role
}

// roleRank: 0 = unbekannt/niemand.
func roleRank(role string) int {
	switch role {
	case RoleCustomer:
		return 1
	case RoleAuthor:
		return 2
	case RoleEditor:
		return 3
	case RoleAdmin:
		return 4
	}
	return 0
}

// ValidRole meldet, ob role eine bekannte Rolle ist.
func ValidRole(role string) bool { return roleRank(role) > 0 }

// RoleAtLeast meldet, ob role mindestens die Rechte von min hat.
// Leeres min bedeutet Admin.
func RoleAtLeast(role, min string) bool {
	if min == "" {
		min = RoleAdmin
	}
	return roleRank(role) > 0 && roleRank(role) >= roleRank(min)
}

// HasRole meldet, ob der angemeldete Benutzer mindestens die Rolle min hat.
func HasRole(ctx context.Context, min string) bool { return RoleAtLeast(CurrentRole(ctx), min) }

// hasAdminAccess: Kundenkonten kommen nie in den Admin-Bereich.
func hasAdminAccess(role string) bool { return RoleAtLeast(role, RoleAuthor) }

const msgForbidden = "Dafür fehlt die Berechtigung."

// roleHandler ist ein Handler mit Mindestrolle (siehe RequireRole).
type roleHandler struct {
	min string
	h   http.HandlerFunc
}

// RequireRole öffnet eine Admin-Route für alle Rollen ab min. Der Handler
// prüft selbst noch einmal (auch wenn er direkt aufgerufen wird, z. B. in Tests).
func RequireRole(min string, h http.HandlerFunc) http.Handler {
	if roleRank(min) < roleRank(RoleAuthor) {
		panic("styrixa: RequireRole mit unbekannter Rolle oder ohne Admin-Zugang: " + min)
	}
	return roleHandler{min: min, h: h}
}

func (rh roleHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !HasRole(r.Context(), rh.min) {
		http.Error(w, msgForbidden, http.StatusForbidden)
		return
	}
	rh.h(w, r)
}

// minRole liefert die Mindestrolle der Route, die r im Mux trifft.
func minRole(mux *http.ServeMux, r *http.Request) string {
	if mux == nil {
		return RoleAdmin
	}
	if rh, ok := routeHandler(mux, r).(roleHandler); ok {
		return rh.min
	}
	return RoleAdmin
}

func routeHandler(mux *http.ServeMux, r *http.Request) http.Handler {
	h, _ := mux.Handler(r)
	return h
}
