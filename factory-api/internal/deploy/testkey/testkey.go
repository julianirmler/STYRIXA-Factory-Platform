// Package testkey erzeugt für Tests den festen Deploy-Schlüssel, den die
// Factory-UI (factory-ui/src/lib/sshkey.js) aus dem Test-Seed 1…32 erzeugt.
//
// Der Schlüssel wird bewusst zur Laufzeit gebaut statt als Datei abgelegt:
// Eine Datei im OpenSSH-Format sieht für Secret-Scanner wie ein echter Schlüssel
// aus. Dass Go und JS dieselben Bytes erzeugen, prüfen beide Seiten gegen
// testdata/browser_ed25519.key.sha256. Nur von Tests importiert.
package testkey

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"strings"
)

// Comment ist der Kommentar der UI-Schlüssel.
const Comment = "styrixa-deploy"

// Seed ist das feste Test-Seed 1…32 (kein echter Schlüssel).
func Seed() []byte {
	s := make([]byte, ed25519.SeedSize)
	for i := range s {
		s[i] = byte(i + 1)
	}
	return s
}

func sshString(b []byte) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(len(b)))
	return append(out, b...)
}

// PEM baut den privaten Schlüssel im OpenSSH-Format genau wie sshkey.js.
func PEM(seed []byte, check uint32) []byte {
	pub := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	blob := append(sshString([]byte("ssh-ed25519")), sshString(pub)...)
	var priv bytes.Buffer
	priv.Write(binary.BigEndian.AppendUint32(nil, check))
	priv.Write(binary.BigEndian.AppendUint32(nil, check))
	priv.Write(sshString([]byte("ssh-ed25519")))
	priv.Write(sshString(pub))
	priv.Write(sshString(append(append([]byte{}, seed...), pub...)))
	priv.Write(sshString([]byte(Comment)))
	for i := 1; priv.Len()%8 != 0; i++ {
		priv.WriteByte(byte(i))
	}
	var body bytes.Buffer
	body.WriteString("openssh-key-v1\x00")
	body.Write(sshString([]byte("none")))
	body.Write(sshString([]byte("none")))
	body.Write(sshString(nil))
	body.Write(binary.BigEndian.AppendUint32(nil, 1))
	body.Write(sshString(blob))
	body.Write(sshString(priv.Bytes()))
	enc := base64.StdEncoding.EncodeToString(body.Bytes())
	var lines []string
	for len(enc) > 70 {
		lines = append(lines, enc[:70])
		enc = enc[70:]
	}
	lines = append(lines, enc)
	return []byte("-----BEGIN OPENSSH PRIVATE KEY-----\n" + strings.Join(lines, "\n") + "\n-----END OPENSSH PRIVATE KEY-----\n")
}

// Browser liefert den Schlüssel, den sshkey.test.js mit Prüfwert 0x12345678 erzeugt.
func Browser() []byte { return PEM(Seed(), 0x12345678) }
