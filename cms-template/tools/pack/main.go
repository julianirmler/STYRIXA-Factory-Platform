// pack schreibt ein reproduzierbares tar.gz mit genau einer ausführbaren Datei
// (ADR-015): gleiche Eingabe ergibt byte-gleiche Ausgabe – ohne Zeitstempel,
// Benutzer, Gruppe oder Dateinamen im gzip-Kopf. Ersetzt `tar -czf`, das je
// Lauf und Betriebssystem andere Metadaten schreibt.
//
//	go run ./tools/pack <ausgabe.tar.gz> <binary> [name-im-archiv]
package main

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

func main() {
	if len(os.Args) < 3 || len(os.Args) > 4 {
		fmt.Fprintln(os.Stderr, "Aufruf: pack <ausgabe.tar.gz> <binary> [name-im-archiv]")
		os.Exit(2)
	}
	name := filepath.Base(os.Args[2])
	if len(os.Args) == 4 {
		name = os.Args[3]
	}
	if err := packFile(os.Args[1], os.Args[2], name); err != nil {
		fmt.Fprintln(os.Stderr, "pack:", err)
		os.Exit(1)
	}
}

func packFile(out, bin, name string) error {
	in, err := os.Open(bin)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	if err := pack(f, in, name, st.Size()); err != nil {
		f.Close()
		os.Remove(out)
		return err
	}
	return f.Close()
}

// pack schreibt name (Größe size) aus r als einziges Archivmitglied nach w.
func pack(w io.Writer, r io.Reader, name string, size int64) error {
	zw, err := gzip.NewWriterLevel(w, gzip.BestCompression)
	if err != nil {
		return err
	}
	// gzip-Kopf ohne Name und Zeit (ModTime bleibt Null → 0 im Kopf).
	tw := tar.NewWriter(zw)
	hdr := &tar.Header{
		Typeflag: tar.TypeReg,
		Name:     name,
		Mode:     0o755,
		Size:     size,
		ModTime:  time.Unix(0, 0).UTC(),
		Format:   tar.FormatUSTAR,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	if n, err := io.Copy(tw, r); err != nil {
		return err
	} else if n != size {
		return fmt.Errorf("%s: %d statt %d Bytes gelesen", name, n, size)
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return zw.Close()
}
