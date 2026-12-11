// Package auth: vorläufige Anmeldung der Factory (Session F.1, ADR-017) –
// ein Admin-Konto mit argon2id-Passwort und Pflicht-2FA (TOTP), serverseitige
// Sitzungen, Sperre nach Fehlversuchen und Rate-Limit je IP.
package auth

// Kopiert, nicht importiert, aus cms-template/internal/modules/users/totp.go
// (anderes Go-Modul). Ohne die Wiederherstellungscodes: Das Admin-Konto wird
// am Server mit „factory-api admin create --replace“ zurückgesetzt.

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// TOTP nach RFC 6238 (HOTP nach RFC 4226) mit der Standardbibliothek:
// HMAC-SHA-1, 6 Stellen, 30 s, ±1 Zeitschritt, Schlüssel 160 Bit.

const (
	totpDigits  = 6
	totpPeriod  = 30
	totpSkew    = 1
	secretBytes = 20
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// hotp liefert den Code für counter mit digits Stellen (RFC 4226, 5.3).
func hotp(key []byte, counter uint64, digits int) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	bin := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	mod := uint32(1)
	for i := 0; i < digits; i++ {
		mod *= 10
	}
	s := strconv.FormatUint(uint64(bin%mod), 10)
	return strings.Repeat("0", digits-len(s)) + s
}

func totpStep(t time.Time) int64 { return t.Unix() / totpPeriod }

// matchTOTP prüft code gegen die Zeitschritte um now. Angenommen wird nur ein
// Schritt nach lastStep (kein Code zweimal); geliefert wird der Schritt.
func matchTOTP(key []byte, code string, now time.Time, lastStep int64) (int64, bool) {
	if len(code) != totpDigits {
		return 0, false
	}
	cur := totpStep(now)
	var found int64
	for s := cur - totpSkew; s <= cur+totpSkew; s++ {
		// Alle Schritte rechnen und vergleichen – gleiche Zeit für Treffer und Fehlschlag.
		if subtle.ConstantTimeCompare([]byte(hotp(key, uint64(s), totpDigits)), []byte(code)) == 1 && s > lastStep {
			found = s
		}
	}
	return found, found != 0
}

func newSecret() []byte {
	b := make([]byte, secretBytes)
	if _, err := rand.Read(b); err != nil {
		panic("styrixa: crypto/rand: " + err.Error())
	}
	return b
}

// otpauthURI für Authenticator-Apps (Key-Uri-Format): Aussteller und Konto
// erscheinen in der App, das Geheimnis als Base32 ohne Padding.
func otpauthURI(issuer, account string, secret []byte) string {
	label := url.PathEscape(issuer) + ":" + url.PathEscape(account)
	q := url.Values{}
	q.Set("secret", b32.EncodeToString(secret))
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", strconv.Itoa(totpDigits))
	q.Set("period", strconv.Itoa(totpPeriod))
	return "otpauth://totp/" + label + "?" + q.Encode()
}
