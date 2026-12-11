package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

// AccountFile: Name der Kontodatei im Daten-Ordner.
const AccountFile = "admin.json"

// ErrNoAccount: Es wurde noch kein Admin-Konto angelegt.
var ErrNoAccount = errors.New("kein Admin-Konto angelegt – zuerst „factory-api admin create“ ausführen")

// Account ist das eine Admin-Konto der Factory. Die Datei liegt mit 0600 im
// Daten-Ordner; sie enthält das TOTP-Geheimnis und darf nie geloggt werden.
type Account struct {
	Name       string `json:"name"`
	Hash       string `json:"hash"`       // argon2id im PHC-Format
	TOTPSecret []byte `json:"totpSecret"` // 160 Bit
}

// Argon2Params: RFC 9106, Abschnitt 4, zweite Empfehlung (64 MiB, t=3, p=4).
type Argon2Params struct {
	Memory  uint32 // KiB
	Time    uint32
	Threads uint8
}

// DefaultArgon2 gilt für neue Passwörter; Tests setzen kleinere Werte.
var DefaultArgon2 = Argon2Params{Memory: 64 * 1024, Time: 3, Threads: 4}

const (
	argonSalt = 16
	argonKey  = 32
)

var b64 = base64.RawStdEncoding

// HashPassword liefert $argon2id$v=19$m=…,t=…,p=…$salt$hash.
func HashPassword(password string, p Argon2Params) string {
	salt := make([]byte, argonSalt)
	if _, err := rand.Read(salt); err != nil {
		panic("factory: crypto/rand: " + err.Error())
	}
	key := argon2.IDKey([]byte(password), salt, p.Time, p.Memory, p.Threads, argonKey)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, p.Memory, p.Time, p.Threads, b64.EncodeToString(salt), b64.EncodeToString(key))
}

// VerifyPassword prüft password gegen einen PHC-String in konstanter Zeit.
func VerifyPassword(encoded, password string) bool {
	p, salt, key, err := parseHash(encoded)
	if err != nil {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, p.Time, p.Memory, p.Threads, uint32(len(key)))
	return subtle.ConstantTimeCompare(got, key) == 1
}

func parseHash(s string) (Argon2Params, []byte, []byte, error) {
	var p Argon2Params
	parts := strings.Split(s, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v="+strconv.Itoa(argon2.Version) {
		return p, nil, nil, errors.New("hash: unbekanntes Format")
	}
	var threads uint32
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.Memory, &p.Time, &threads); err != nil || threads == 0 || threads > 255 || p.Time == 0 || p.Memory == 0 {
		return p, nil, nil, errors.New("hash: ungültige Parameter")
	}
	p.Threads = uint8(threads)
	salt, err1 := b64.DecodeString(parts[4])
	key, err2 := b64.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(salt) < 8 || len(key) < 16 {
		return p, nil, nil, errors.New("hash: ungültige Daten")
	}
	return p, salt, key, nil
}

// LoadAccount liest <dir>/admin.json. Fehlt die Datei → ErrNoAccount. Ist sie
// für Gruppe oder andere lesbar, wird sie abgelehnt.
func LoadAccount(dir string) (*Account, error) {
	path := filepath.Join(dir, AccountFile)
	st, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoAccount
	}
	if err != nil {
		return nil, err
	}
	if st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s hat Rechte %o – erlaubt ist nur 0600 (chmod 600)", path, st.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var a Account
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, fmt.Errorf("%s ist beschädigt", path)
	}
	if a.Name == "" || len(a.TOTPSecret) < 16 {
		return nil, fmt.Errorf("%s ist unvollständig", path)
	}
	if _, _, _, err := parseHash(a.Hash); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	return &a, nil
}

// SaveAccount schreibt atomar (Temp-Datei 0600, Rename).
func SaveAccount(dir string, a *Account) error {
	raw, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, AccountFile), raw)
}

func writeFileAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
