package themes

import (
	"archive/zip"
	"bytes"
	"io"
	"io/fs"
	"regexp"
	"strings"
	"sync"
)

// Gemeinsames, sicheres Lesen eines ZIPs im Speicher für Themes (4.6) und
// Content-Pakete (T.1): Pfade, Links, Verschlüsselung, doppelte Namen,
// Zip-Bombe und Größen. Nur archive/zip.

// zipRules sind Grenzen und Wortlaut für eine Art von ZIP.
type zipRules struct {
	maxZip, maxUnpacked  int64
	maxFiles, maxEntries int
	sizeLabel            string // „20 MB“
	root                 string // Datei, die die Wurzel markiert (theme.json, content.json)
	// Meldungen
	msgNotZip, msgTooMany, msgSymlink, msgRootMissing, folder string
	msgUnpacked, msgFiles                                     string
}

var themeRules = zipRules{
	maxZip: maxZipBytes, maxUnpacked: maxUnpackedBytes, maxFiles: maxFiles, maxEntries: maxEntries,
	sizeLabel: "20 MB", root: "theme.json", folder: "Theme-Ordner",
	msgNotZip:      "Keine gültige ZIP-Datei. Bitte das Theme als .zip hochladen.",
	msgTooMany:     "Das ZIP enthält zu viele Einträge (höchstens %d Dateien).",
	msgSymlink:     "„%s“ ist ein symbolischer Link – Links sind in Themes nicht erlaubt.",
	msgRootMissing: "theme.json fehlt. Sie muss im Theme-Ordner (oder in der Wurzel des ZIPs) liegen.",
	msgUnpacked:    "Das Theme ist entpackt größer als 20 MB.",
	msgFiles:       "Das Theme hat mehr als %d Dateien.",
}

// zipFile ist eine geprüfte, entpackte Datei; rel ohne gemeinsamen Oberordner.
type zipFile struct {
	name, rel string
	data      []byte
}

// unzip entpackt data vollständig nach den Regeln. prefix ist der entfernte
// gemeinsame Oberordner ("" = keiner).
func unzip(data []byte, r zipRules) (files []zipFile, prefix string, err error) {
	if int64(len(data)) > r.maxZip {
		return nil, "", fail("Die ZIP-Datei ist zu groß (höchstens %s).", r.sizeLabel)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, "", fail("%s", r.msgNotZip)
	}
	if len(zr.File) > r.maxEntries {
		return nil, "", fail(r.msgTooMany, r.maxFiles)
	}

	type entry struct {
		f    *zip.File
		name string
	}
	var entries []entry
	seen := map[string]string{}
	var total uint64
	for _, f := range zr.File {
		name := f.Name
		if name == "__MACOSX" || strings.HasPrefix(name, "__MACOSX/") {
			continue // Metadaten des macOS-Finders: nie entpackt (Entscheidung 02.12.2026)
		}
		isDir := strings.HasSuffix(name, "/")
		if err := checkPathIn(strings.TrimSuffix(name, "/"), r.folder); err != nil {
			return nil, "", err
		}
		mode := f.Mode()
		if mode&fs.ModeSymlink != 0 {
			return nil, "", fail(r.msgSymlink, name)
		}
		if isDir != mode.IsDir() || (!isDir && !mode.IsRegular()) {
			return nil, "", fail("„%s“ ist keine normale Datei.", name)
		}
		if f.Flags&0x1 != 0 {
			return nil, "", fail("„%s“ ist verschlüsselt – bitte ein ZIP ohne Passwort hochladen.", name)
		}
		key := strings.ToLower(strings.TrimSuffix(name, "/"))
		if prev, dup := seen[key]; dup {
			return nil, "", fail("„%s“ und „%s“ kommen doppelt vor (Groß-/Kleinschreibung zählt nicht).", prev, name)
		}
		seen[key] = name
		if isDir {
			continue
		}
		if len(entries) == r.maxFiles {
			return nil, "", fail(r.msgFiles, r.maxFiles)
		}
		total += f.UncompressedSize64
		if total > uint64(r.maxUnpacked) {
			return nil, "", fail("%s", r.msgUnpacked)
		}
		if f.UncompressedSize64 > bombMinBytes && f.UncompressedSize64 > maxRatio*f.CompressedSize64 {
			return nil, "", fail("„%s“ ist verdächtig stark komprimiert (mehr als %d : 1) – mögliche Zip-Bombe.", name, maxRatio)
		}
		entries = append(entries, entry{f, name})
	}

	// Ein gemeinsamer Oberordner (zip -r <name>) wird entfernt.
	if _, atRoot := seen[r.root]; !atRoot {
		for _, e := range entries {
			top, _, ok := strings.Cut(e.name, "/")
			if !ok || (prefix != "" && top != prefix) {
				prefix = ""
				break
			}
			prefix = top
		}
		if prefix == "" || seen[strings.ToLower(prefix)+"/"+r.root] == "" {
			return nil, "", fail("%s", r.msgRootMissing)
		}
	}

	var read int64
	for _, e := range entries {
		rel := e.name
		if prefix != "" {
			rel = strings.TrimPrefix(e.name, prefix+"/")
		}
		rc, err := e.f.Open()
		if err != nil {
			return nil, "", fail("„%s“ lässt sich nicht entpacken (beschädigt oder nicht unterstütztes Verfahren).", e.name)
		}
		b, err := io.ReadAll(io.LimitReader(rc, int64(e.f.UncompressedSize64)+1))
		rc.Close()
		if err != nil {
			return nil, "", fail("„%s“ ist beschädigt.", e.name)
		}
		if uint64(len(b)) != e.f.UncompressedSize64 {
			return nil, "", fail("„%s“: Größenangabe im ZIP stimmt nicht (beschädigt oder manipuliert).", e.name)
		}
		read += int64(len(b))
		if read > r.maxUnpacked {
			return nil, "", fail("%s", r.msgUnpacked)
		}
		files = append(files, zipFile{name: e.name, rel: rel, data: b})
	}
	return files, prefix, nil
}

// lazyRE kompiliert einen regulären Ausdruck erst beim ersten Gebrauch. Die
// Prüf-Ausdrücke von Theme- und Content-Upload werden sonst bei jedem Start
// (auch jeder CGI-Anfrage) expandiert und belegen dauerhaft Speicher (M1).
func lazyRE(expr string) func() *regexp.Regexp {
	return sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(expr) })
}
