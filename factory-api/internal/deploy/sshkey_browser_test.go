package deploy

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/julianirmler/styrixa-factory-platform/factory-api/internal/deploy/testkey"
)

// D.3: Die Factory-UI erzeugt Deploy-Schlüssel im Browser (factory-ui/src/lib/sshkey.js).
// testkey.Browser() baut denselben Schlüssel (festes Test-Seed 1…32) zur Laufzeit;
// Go und sshkey.test.js prüfen beide gegen testdata/browser_ed25519.key.sha256,
// dass sie Byte für Byte dasselbe erzeugen (keine Schlüsseldatei im Repo).
// Hier: sshAuth liest das Format, und ein SSH-Server nimmt die Anmeldung an.
func TestBrowserGeneratedKey(t *testing.T) {
	pem := testkey.Browser()
	sum, err := os.ReadFile("testdata/browser_ed25519.key.sha256")
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(pem)); got != strings.TrimSpace(string(sum)) {
		t.Fatalf("Go-Nachbau weicht vom JS-Format ab: SHA-256 %s", got)
	}
	line, err := os.ReadFile("testdata/browser_ed25519.key.pub")
	if err != nil {
		t.Fatal(err)
	}
	want, comment, _, _, err := ssh.ParseAuthorizedKey(line)
	if err != nil || comment != "styrixa-deploy" || want.Type() != ssh.KeyAlgoED25519 {
		t.Fatalf("öffentliche Zeile: %v, Kommentar %q", err, comment)
	}
	signer, err := ssh.ParsePrivateKey(pem)
	if err != nil {
		t.Fatalf("ParsePrivateKey: %v", err)
	}
	if !bytes.Equal(signer.PublicKey().Marshal(), want.Marshal()) {
		t.Fatal("privater und öffentlicher Schlüssel passen nicht zusammen")
	}

	// Server, der nur diesen Schlüssel annimmt (wie authorized_keys).
	_, hk, _ := ed25519.GenerateKey(rand.Reader)
	hostSigner, _ := ssh.NewSignerFromKey(hk)
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if bytes.Equal(k.Marshal(), want.Marshal()) {
			return nil, nil
		}
		return nil, errors.New("unbekannter Schlüssel")
	}}
	cfg.AddHostKey(hostSigner)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		nc, err := ln.Accept()
		if err != nil {
			return
		}
		defer nc.Close()
		if _, chans, reqs, err := ssh.NewServerConn(nc, cfg); err == nil {
			go ssh.DiscardRequests(reqs)
			for range chans {
			}
		}
	}()

	auth, err := sshAuth(Credentials{PrivateKeyPEM: pem})
	if err != nil {
		t.Fatalf("sshAuth: %v", err)
	}
	c, err := ssh.Dial("tcp", ln.Addr().String(), &ssh.ClientConfig{User: "deploy", Auth: auth,
		HostKeyCallback: ssh.FixedHostKey(hostSigner.PublicKey()), Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("Anmeldung mit Browser-Schlüssel: %v", err)
	}
	c.Close()
}
