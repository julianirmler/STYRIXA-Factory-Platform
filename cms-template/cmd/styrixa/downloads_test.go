//go:build mod_shop

package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Abnahme 5.2: Download-Dateien des Shops sind weder im Server- noch im
// CGI-Modus öffentlich abrufbar. Sie liegen unter <data>/shop-downloads/ –
// keine Route liefert sie aus (signierte Links erst ab 5.6). Im CGI-Betrieb
// sperrt zusätzlich die .htaccess des Datenordners den direkten Webzugriff
// (factory-api, DenyAllHtaccess).
func TestShopDownloadsNotPublic(t *testing.T) {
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
	if err := (core.SettingsStore{DB: db}).Set(ctx, core.KeyInstalledAt, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	const key = "0123456789abcdef0123456789abcdef"
	secret := []byte("GEHEIMER-DOWNLOAD-INHALT")
	dir := filepath.Join(dataDir, "shop-downloads")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, key), secret, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO shop_products (id, slug, title, product_type) VALUES (1, 'buch', 'Buch', 'digital');
		INSERT INTO shop_downloads (id, product_id, file_key, name, size_bytes, sha256) VALUES (1, 1, ?, 'buch.pdf', 24, 'x')`, key); err != nil {
		t.Fatal(err)
	}
	paths := []string{
		"/" + key, "/shop-downloads/" + key, "/styrixa-data/shop-downloads/" + key, "/data/shop-downloads/" + key,
		"/media/" + key, "/shop/" + key, "/shop/download/" + key, "/shop/downloads/1", "/admin/shop/downloads/1",
		"/admin/static/" + key, "/../shop-downloads/" + key,
	}
	check := func(t *testing.T, base string, get func(string) (*http.Response, error)) {
		for _, p := range paths {
			res, err := get(base + p)
			if err != nil {
				t.Fatalf("%s: %v", p, err)
			}
			b, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if bytes.Contains(b, secret) {
				t.Errorf("GET %s (%d) liefert die Download-Datei", p, res.StatusCode)
			}
			if res.StatusCode >= 500 { // sonst prüft der Test nichts
				t.Errorf("GET %s: %d", p, res.StatusCode)
			}
		}
	}

	t.Run("Server", func(t *testing.T) {
		h, _, err := newHandler(db, dataDir, mods)
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		check(t, srv.URL, http.Get)
	})

	t.Run("CGI", func(t *testing.T) {
		if testing.Short() {
			t.Skip("baut ein Binary")
		}
		bin := filepath.Join(t.TempDir(), "styrixa")
		build := exec.Command("go", "build", "-trimpath", "-tags", buildTags(), "-o", bin, ".")
		build.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("go build: %v\n%s", err, out)
		}
		srv := httptest.NewServer(&cgi.Handler{Path: bin, Env: []string{"STYRIXA_DATA=" + dataDir}})
		t.Cleanup(srv.Close)
		check(t, srv.URL, http.Get)
	})
}
