package core

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
)

// Öffentliche Formulare (Session 5.5, Warenkorb und Kasse): Schutz vor
// Cross-Site-Request-Forgery ohne Anmeldung, in zwei Schichten:
//
//  1. PublicPOST prüft Sec-Fetch-Site bzw. Origin (http.CrossOriginProtection
//     der Standardbibliothek) – fremde Seiten können kein Formular absenden.
//  2. Double-Submit-Token: PublicCSRF setzt ein Zufallstoken als Cookie und
//     liefert es fürs Formular (.CSRF); CheckPublicCSRF vergleicht beides.
//
// Das Cookie ist technisch notwendig (§ 165 Abs. 3 TKG) und entsteht erst, wenn
// ein Formular es braucht – nie beim bloßen Ansehen einer Seite (R-DSG-1).

// PublicCSRFCookie ist der Name des Cookies.
const PublicCSRFCookie = "stx_csrf"

var publicCOP = http.NewCrossOriginProtection()

// PublicPOST umschließt einen öffentlichen Handler mit der Origin-Prüfung.
// Abgelehnte Anfragen bekommen 403 ohne Details.
func PublicPOST(h http.HandlerFunc) http.Handler { return publicCOP.Handler(h) }

// CookieSecure: Cookies sind immer Secure, außer lokal ohne TLS (wie die
// Admin-Session).
func CookieSecure(r *http.Request) bool { return !isLocalHost(r.Host) }

// PublicCSRF liefert das Token der Anfrage und setzt das Cookie, falls es fehlt.
func PublicCSRF(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie(PublicCSRFCookie); err == nil && validPublicToken(c.Value) {
		return c.Value
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	tok := hex.EncodeToString(b)
	http.SetCookie(w, &http.Cookie{Name: PublicCSRFCookie, Value: tok, Path: "/", HttpOnly: true,
		Secure: CookieSecure(r), SameSite: http.SameSiteStrictMode})
	// Damit ein zweiter Aufruf in derselben Anfrage dasselbe Token liefert.
	r.AddCookie(&http.Cookie{Name: PublicCSRFCookie, Value: tok})
	return tok
}

// CheckPublicCSRF vergleicht Formularfeld „csrf“ und Cookie (zeitkonstant).
func CheckPublicCSRF(r *http.Request) bool {
	c, err := r.Cookie(PublicCSRFCookie)
	if err != nil || !validPublicToken(c.Value) {
		return false
	}
	got := r.PostFormValue(CSRFField)
	return len(got) == len(c.Value) && subtle.ConstantTimeCompare([]byte(got), []byte(c.Value)) == 1
}

func validPublicToken(s string) bool {
	if len(s) != 32 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}
