package auth

import (
	"net"
	"net/http"
	"strings"
)

// Die factory-api lauscht nur auf 127.0.0.1; online steht der nginx-Proxy von
// Plesk davor (ADR-017). X-Forwarded-For/-Proto werden darum nur ausgewertet,
// wenn die Verbindung selbst von einer Loopback-Adresse kommt – sonst könnte
// jeder Client seine IP für das Rate-Limit frei wählen.

func fromLoopback(r *http.Request) (string, bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return host, ip != nil && ip.IsLoopback()
}

// ClientIP: Adresse des Besuchers. Hinter dem Proxy zählt der rechte Eintrag
// von X-Forwarded-For – den hat nginx selbst angehängt, alles links davon kann
// der Client mitgeschickt haben.
func ClientIP(r *http.Request) string {
	host, loop := fromLoopback(r)
	if !loop {
		return host
	}
	xff := r.Header.Values("X-Forwarded-For")
	if len(xff) == 0 {
		return host
	}
	parts := strings.Split(xff[len(xff)-1], ",")
	last := strings.TrimSpace(parts[len(parts)-1])
	if ip := net.ParseIP(last); ip != nil {
		return ip.String()
	}
	return host
}

// IsHTTPS: Anfrage kam per TLS an – direkt oder laut Proxy auf 127.0.0.1.
func IsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	_, loop := fromLoopback(r)
	return loop && strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

// IsDirect: Anfrage direkt am Server (Loopback) und nicht über den Proxy –
// nginx setzt immer X-Forwarded-For.
func IsDirect(r *http.Request) bool {
	_, loop := fromLoopback(r)
	return loop && len(r.Header.Values("X-Forwarded-For")) == 0
}
