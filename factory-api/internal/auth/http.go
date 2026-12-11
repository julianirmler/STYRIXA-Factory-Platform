package auth

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
)

// CookieName der Sitzung. Der Wert ist nur eine zufällige ID; gespeichert
// wird serverseitig ihr SHA-256.
const CookieName = "factory_session"

const (
	msgUnauthorized = "Bitte melde dich an."
	msgLoginFailed  = "Anmeldung fehlgeschlagen. Benutzername, Passwort oder Code stimmen nicht."
	msgLocked       = "Zu viele Fehlversuche. Bitte in 15 Minuten erneut versuchen."
)

// Öffentliche Pfade unter /api/ – alles andere braucht in test/prod eine Sitzung.
const (
	PathLogin   = "/api/auth/login"
	PathLogout  = "/api/auth/logout"
	PathSession = "/api/session"
)

// Routes:
//
//	POST /api/auth/login  {name, password, code} → {env, user}, setzt das Cookie
//	POST /api/auth/logout                        → 204, löscht Sitzung und Cookie
//	GET  /api/session                            → {env, user} (local: {env})
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("POST "+PathLogin, s.handleLogin)
	mux.HandleFunc("POST "+PathLogout, s.handleLogout)
	mux.HandleFunc("GET "+PathSession, s.handleSession)
}

// Required: Anmeldung nötig (test, prod).
func (s *Service) Required() bool { return s.Env == EnvTest || s.Env == EnvProd }

// Require lässt /api/* in test/prod nur mit gültiger Sitzung durch;
// ausgenommen sind Anmelden und Abmelden. Andere Pfade (UI, /healthz,
// /robots.txt) sind nicht betroffen – das UI enthält keine Daten.
func (s *Service) Require(next http.Handler) http.Handler {
	if !s.Required() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if (p == "/api" || strings.HasPrefix(p, "/api/")) && p != PathLogin && p != PathLogout && !s.Valid(cookieValue(r)) {
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": msgUnauthorized, "env": s.Env})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func cookieValue(r *http.Request) string {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

func (s *Service) handleSession(w http.ResponseWriter, r *http.Request) {
	out := map[string]string{"env": s.Env}
	if s.Required() {
		out["user"] = s.Account.Name // Require hat die Sitzung schon geprüft
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

func (s *Service) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.Required() {
		http.Error(w, "Anmeldung ist hier nicht nötig", http.StatusNotFound)
		return
	}
	var req struct {
		Name     string `json:"name"`
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		http.Error(w, "Ungültige Anfrage", http.StatusBadRequest)
		return
	}
	ip := ClientIP(r)
	release, err := s.reserve(ip)
	if err != nil {
		slog.Warn("factory login blocked", "ip", ip)
		w.Header().Set("Retry-After", "900")
		http.Error(w, msgLocked, http.StatusTooManyRequests)
		return
	}
	// argon2id braucht 64 MiB je Rechnung – höchstens zwei gleichzeitig.
	select {
	case s.argon <- struct{}{}:
	case <-r.Context().Done():
		return
	}
	ok := s.check(req.Name, req.Password, req.Code)
	<-s.argon
	release(ok)
	if !ok {
		slog.Warn("factory login failed", "ip", ip)
		http.Error(w, msgLoginFailed, http.StatusUnauthorized)
		return
	}
	id := s.newSession()
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    id,
		Path:     "/",
		MaxAge:   int(SessionTTL.Seconds()),
		HttpOnly: true,
		// Online immer Secure (HTTPS über nginx); lokal nur, wenn die Anfrage
		// per HTTPS kam (direkt oder laut Proxy auf 127.0.0.1).
		Secure:   s.Required() || IsHTTPS(r),
		SameSite: http.SameSiteStrictMode,
	})
	slog.Info("factory login", "ip", ip)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"env": s.Env, "user": s.Account.Name})
}

func (s *Service) handleLogout(w http.ResponseWriter, r *http.Request) {
	if id := cookieValue(r); id != "" {
		s.endSession(id)
	}
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		Secure: s.Required() || IsHTTPS(r), SameSite: http.SameSiteStrictMode})
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
