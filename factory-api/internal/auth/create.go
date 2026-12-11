package auth

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// MinPasswordLen: Mindestlänge des Admin-Passworts.
const MinPasswordLen = 12

// ErrAccountExists: Es gibt schon ein Konto und --replace fehlt.
var ErrAccountExists = errors.New("es gibt bereits ein Admin-Konto – zum Zurücksetzen „--replace“ angeben")

var validName = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)

// CreateOptions steuert „factory-api admin create“.
type CreateOptions struct {
	Dir     string // Daten-Ordner
	Name    string // Benutzername
	Issuer  string // Name in der Authenticator-App
	Replace bool   // bestehendes Konto ersetzen (Passwort/2FA zurücksetzen)
	Params  Argon2Params

	In  io.Reader // sichtbare Eingaben (Bestätigungscode)
	Out io.Writer // Anleitung, QR-Code, Schlüssel – nur fürs Terminal, nie ins Log
	// ReadSecret liest eine verdeckte Eingabe (Passwort). Nie als Argument
	// oder Umgebungsvariable.
	ReadSecret func(prompt string) (string, error)
	Now        func() time.Time
}

// CreateAdmin legt das Admin-Konto an: Passwort zweimal verdeckt, dann
// TOTP-Geheimnis als QR-Code und Text, Bestätigung mit einem Code. Erst danach
// wird <Dir>/admin.json (0600) geschrieben.
func CreateAdmin(o CreateOptions) error {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Issuer == "" {
		o.Issuer = "STYRIXA Factory"
	}
	if !validName.MatchString(o.Name) {
		return errors.New("Benutzername: 1–64 Zeichen aus Buchstaben, Ziffern und . _ @ -")
	}
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(o.Dir, AccountFile)); err == nil && !o.Replace {
		return ErrAccountExists
	}

	pw, err := o.ReadSecret("Passwort (mind. 12 Zeichen): ")
	if err != nil {
		return err
	}
	if len([]rune(pw)) < MinPasswordLen {
		return fmt.Errorf("Passwort zu kurz (mindestens %d Zeichen)", MinPasswordLen)
	}
	pw2, err := o.ReadSecret("Passwort wiederholen: ")
	if err != nil {
		return err
	}
	if pw != pw2 {
		return errors.New("Passwörter stimmen nicht überein")
	}

	secret := newSecretFn()
	uri := otpauthURI(o.Issuer, o.Name, secret)
	fmt.Fprintln(o.Out, "\nZwei-Faktor-Anmeldung (Pflicht): Code mit einer Authenticator-App scannen")
	if q, err := qrEncode([]byte(uri), -1); err == nil {
		fmt.Fprint(o.Out, q.Terminal())
	}
	fmt.Fprintf(o.Out, "Oder Schlüssel von Hand eingeben: %s\n(TOTP, SHA1, 6 Stellen, 30 Sekunden)\n\n", groupSecret(b32.EncodeToString(secret)))

	in := bufio.NewReader(o.In)
	for try := 0; ; try++ {
		fmt.Fprint(o.Out, "Code aus der App zur Bestätigung: ")
		line, err := in.ReadString('\n')
		if err != nil && line == "" {
			return errors.New("keine Bestätigung – Konto nicht angelegt")
		}
		if _, ok := matchTOTP(secret, normalizeCode(line), o.Now(), 0); ok {
			break
		}
		if try == 2 {
			return errors.New("Code dreimal falsch – Konto nicht angelegt (Uhrzeit des Geräts prüfen)")
		}
		fmt.Fprintln(o.Out, "Code passt nicht, bitte erneut.")
	}

	a := &Account{Name: o.Name, Hash: HashPassword(pw, o.Params), TOTPSecret: secret}
	if err := SaveAccount(o.Dir, a); err != nil {
		return err
	}
	// Bestehende Sitzungen gelten nach dem Zurücksetzen nicht mehr.
	if err := os.Remove(filepath.Join(o.Dir, SessionFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	fmt.Fprintf(o.Out, "Admin-Konto „%s“ gespeichert. Ein laufender Dienst übernimmt es nach einem Neustart.\n", o.Name)
	return nil
}

var newSecretFn = newSecret // Tests setzen ein festes Geheimnis

// CodeAt liefert den gültigen TOTP-Code zum Zeitpunkt t – für Tests und die
// Prüfung im Browser, nie in einer Antwort an Clients.
func CodeAt(secret []byte, t time.Time) string {
	return hotp(secret, uint64(totpStep(t)), totpDigits)
}

// groupSecret: Vierergruppen zum Abtippen.
func groupSecret(s string) string {
	var b strings.Builder
	for i, r := range s {
		if i > 0 && i%4 == 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// normalizeCode entfernt Leer- und Trennzeichen aus einem eingegebenen Code.
func normalizeCode(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}
