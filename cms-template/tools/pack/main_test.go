package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPackReproducible(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "styrixa")
	data := bytes.Repeat([]byte("styrixa\x00"), 4096)
	if err := os.WriteFile(bin, data, 0o700); err != nil {
		t.Fatal(err)
	}
	a, b := filepath.Join(dir, "a.tar.gz"), filepath.Join(dir, "b.tar.gz")
	if err := packFile(a, bin, "styrixa"); err != nil {
		t.Fatal(err)
	}
	// andere Änderungszeit und Rechte der Eingabe dürfen nichts ändern
	os.Chtimes(bin, time.Now().Add(time.Hour), time.Now().Add(time.Hour))
	os.Chmod(bin, 0o755)
	if err := packFile(b, bin, "styrixa"); err != nil {
		t.Fatal(err)
	}
	ab, _ := os.ReadFile(a)
	bb, _ := os.ReadFile(b)
	if !bytes.Equal(ab, bb) {
		t.Fatal("zwei Läufe ergeben unterschiedliche Archive")
	}

	// Inhalt: genau eine reguläre Datei, ausführbar, Zeit 0, Daten unverändert
	zr, err := gzip.NewReader(bytes.NewReader(ab))
	if err != nil {
		t.Fatal(err)
	}
	if zr.Name != "" || !zr.ModTime.IsZero() {
		t.Fatalf("gzip-Kopf enthält Name %q / Zeit %v", zr.Name, zr.ModTime)
	}
	tr := tar.NewReader(zr)
	hdr, err := tr.Next()
	if err != nil {
		t.Fatal(err)
	}
	if hdr.Name != "styrixa" || hdr.Typeflag != tar.TypeReg || hdr.Mode != 0o755 || hdr.ModTime.Unix() != 0 || hdr.Uid != 0 || hdr.Uname != "" {
		t.Fatalf("unerwarteter Kopf: %+v", hdr)
	}
	got, _ := io.ReadAll(tr)
	if !bytes.Equal(got, data) {
		t.Fatal("Inhalt verändert")
	}
	if _, err := tr.Next(); err != io.EOF {
		t.Fatal("mehr als ein Eintrag")
	}
}
