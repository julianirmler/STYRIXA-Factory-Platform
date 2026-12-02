package themes

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Prüfung eines Theme-ZIPs (Spezifikation v1, Skill „styrixa-theme“). Alles
// geschieht im Speicher, bevor etwas auf die Platte kommt; nur archive/zip.
// Jede Ablehnung ist ein inputError mit deutscher Meldung.

const (
	maxZipBytes      = 20 << 20 // Upload (komprimiert)
	maxUnpackedBytes = 20 << 20 // Summe entpackt
	maxFiles         = 500
	maxEntries       = 1000 // Dateien + Ordner
	maxRatio         = 100  // Kompressionsverhältnis ab bombMinBytes
	bombMinBytes     = 64 << 10
	maxPathLen       = 200
)

type inputError string

func (e inputError) Error() string { return string(e) }

func fail(format string, a ...any) error { return inputError(fmt.Sprintf(format, a...)) }

// allowedExt: Erlaubnisliste der Spezifikation (§ 7) → Content-Type.
var allowedExt = map[string]string{
	".html":  "text/html; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".json":  "application/json",
	".md":    "text/plain; charset=utf-8",
	".txt":   "text/plain; charset=utf-8",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".webp":  "image/webp",
	".avif":  "image/avif",
	".gif":   "image/gif",
	".ico":   "image/x-icon",
	".woff2": "font/woff2",
	".woff":  "font/woff",
}

var textExt = map[string]bool{".html": true, ".css": true, ".js": true, ".json": true, ".md": true, ".txt": true, ".svg": true}

var (
	segmentRE = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]{0,99}$`)
	idRE      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,40}$`)
	versionRE = regexp.MustCompile(`^(0|[1-9]\d{0,3})\.(0|[1-9]\d{0,3})\.(0|[1-9]\d{0,3})(-[0-9A-Za-z-]{1,12}(\.[0-9A-Za-z-]{1,12}){0,2})?$`)
	cmsReqRE  = regexp.MustCompile(`^>=\s*(\d{1,4})\.(\d{1,4})\.(\d{1,4})$`)
	modIDRE   = regexp.MustCompile(`^[a-z]{2,20}$`)
	familyRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 -]{0,39}$`)
	weightRE  = regexp.MustCompile(`^[1-9]00( [1-9]00)?$`)
	driveRE   = regexp.MustCompile(`^[A-Za-z]:`)
)

// manifest ist theme.json (Spezifikation v1).
type manifest struct {
	Schema      int    `json:"schema"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Author      string `json:"author"`
	License     string `json:"license"`
	Requires    struct {
		CMS     string   `json:"cms"`
		Modules []string `json:"modules"`
	} `json:"requires"`
	Tokens *struct {
		Color map[string]string `json:"color"`
		Font  struct {
			Heading string `json:"heading"`
			Body    string `json:"body"`
		} `json:"font"`
		Radius    string `json:"radius"`
		Space     string `json:"space"`
		Container string `json:"container"`
	} `json:"tokens"`
	Fonts []struct {
		Family string          `json:"family"`
		File   string          `json:"file"`
		Weight json.RawMessage `json:"weight"`
		Style  string          `json:"style"`
	} `json:"fonts"`
}

// pkg ist ein geprüftes Theme (ohne Template-Probelauf, siehe install).
type pkg struct {
	m      manifest
	tokens *core.ThemeTokens
	files  map[string][]byte // Pfad relativ zum Theme-Ordner
	bytes  int64
}

// checkZip prüft data vollständig bis auf die Templates (core.CheckTheme).
func checkZip(data []byte, has func(string) bool, cmsVersion string) (*pkg, error) {
	if len(data) > maxZipBytes {
		return nil, fail("Die ZIP-Datei ist zu groß (höchstens 20 MB).")
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fail("Keine gültige ZIP-Datei. Bitte das Theme als .zip hochladen.")
	}
	if len(zr.File) > maxEntries {
		return nil, fail("Das ZIP enthält zu viele Einträge (höchstens %d Dateien).", maxFiles)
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
		if err := checkPath(strings.TrimSuffix(name, "/")); err != nil {
			return nil, err
		}
		mode := f.Mode()
		if mode&fs.ModeSymlink != 0 {
			return nil, fail("„%s“ ist ein symbolischer Link – Links sind in Themes nicht erlaubt.", name)
		}
		if isDir != mode.IsDir() || (!isDir && !mode.IsRegular()) {
			return nil, fail("„%s“ ist keine normale Datei.", name)
		}
		if f.Flags&0x1 != 0 {
			return nil, fail("„%s“ ist verschlüsselt – bitte ein ZIP ohne Passwort hochladen.", name)
		}
		key := strings.ToLower(strings.TrimSuffix(name, "/"))
		if prev, dup := seen[key]; dup {
			return nil, fail("„%s“ und „%s“ kommen doppelt vor (Groß-/Kleinschreibung zählt nicht).", prev, name)
		}
		seen[key] = name
		if isDir {
			continue
		}
		if len(entries) == maxFiles {
			return nil, fail("Das Theme hat mehr als %d Dateien.", maxFiles)
		}
		total += f.UncompressedSize64
		if total > maxUnpackedBytes {
			return nil, fail("Das Theme ist entpackt größer als 20 MB.")
		}
		if f.UncompressedSize64 > bombMinBytes && f.UncompressedSize64 > maxRatio*f.CompressedSize64 {
			return nil, fail("„%s“ ist verdächtig stark komprimiert (mehr als %d : 1) – mögliche Zip-Bombe.", name, maxRatio)
		}
		entries = append(entries, entry{f, name})
	}

	// Ein gemeinsamer Oberordner (zip -r <id>) wird entfernt.
	prefix := ""
	if _, root := seen["theme.json"]; !root {
		for _, e := range entries {
			top, _, ok := strings.Cut(e.name, "/")
			if !ok || (prefix != "" && top != prefix) {
				prefix = ""
				break
			}
			prefix = top
		}
		if prefix == "" || seen[strings.ToLower(prefix)+"/theme.json"] == "" {
			return nil, fail("theme.json fehlt. Sie muss im Theme-Ordner (oder in der Wurzel des ZIPs) liegen.")
		}
	}

	p := &pkg{files: map[string][]byte{}}
	var read int64
	for _, e := range entries {
		rel := strings.TrimPrefix(e.name, prefix+"/")
		if prefix == "" {
			rel = e.name
		}
		if err := checkPlace(rel); err != nil {
			return nil, err
		}
		rc, err := e.f.Open()
		if err != nil {
			return nil, fail("„%s“ lässt sich nicht entpacken (beschädigt oder nicht unterstütztes Verfahren).", e.name)
		}
		b, err := io.ReadAll(io.LimitReader(rc, int64(e.f.UncompressedSize64)+1))
		rc.Close()
		if err != nil {
			return nil, fail("„%s“ ist beschädigt.", e.name)
		}
		if uint64(len(b)) != e.f.UncompressedSize64 {
			return nil, fail("„%s“: Größenangabe im ZIP stimmt nicht (beschädigt oder manipuliert).", e.name)
		}
		read += int64(len(b))
		if read > maxUnpackedBytes {
			return nil, fail("Das Theme ist entpackt größer als 20 MB.")
		}
		if err := checkContent(rel, b); err != nil {
			return nil, err
		}
		p.files[rel] = b
	}
	p.bytes = read

	if err := p.checkManifest(prefix, has, cmsVersion); err != nil {
		return nil, err
	}
	return p, nil
}

// checkPath lehnt alles ab, was den Theme-Ordner verlassen oder etwas
// verstecken kann.
func checkPath(name string) error {
	switch {
	case name == "":
		return fail("Das ZIP enthält einen Eintrag ohne Namen.")
	case strings.ContainsRune(name, '\\'):
		return fail("„%s“: Pfade mit Backslash sind nicht erlaubt.", name)
	case strings.HasPrefix(name, "/") || driveRE.MatchString(name):
		return fail("„%s“: absolute Pfade sind nicht erlaubt.", name)
	case len(name) > maxPathLen:
		return fail("„%s…“: Pfad zu lang.", name[:40])
	}
	for _, seg := range strings.Split(name, "/") {
		switch {
		case seg == ".." || seg == ".":
			return fail("„%s“: Pfad verlässt den Theme-Ordner (Zip-Slip) – nicht erlaubt.", name)
		case strings.HasPrefix(seg, "."):
			return fail("„%s“: versteckte Dateien und Ordner (z. B. .git, .DS_Store, .htaccess) sind nicht erlaubt.", name)
		case !segmentRE.MatchString(seg):
			return fail("„%s“: Datei- und Ordnernamen nur mit Buchstaben, Ziffern, Punkt, Bindestrich und Unterstrich.", name)
		}
	}
	if !fs.ValidPath(name) {
		return fail("„%s“: ungültiger Pfad.", name)
	}
	return nil
}

// checkPlace prüft Ordnerstruktur und Endung (Spezifikation § 2 und § 7).
func checkPlace(rel string) error {
	ext := strings.ToLower(path.Ext(rel))
	if _, ok := allowedExt[ext]; !ok {
		return fail("„%s“: Dateityp nicht erlaubt. Erlaubt sind .html .css .js .json .md .txt .svg .png .jpg .jpeg .webp .avif .gif .ico .woff2 .woff.", rel)
	}
	dir, _, nested := strings.Cut(rel, "/")
	switch {
	case !nested:
		if rel == "theme.json" || ext == ".md" || ext == ".txt" || rel == "screenshot.webp" || rel == "screenshot.png" || rel == "screenshot.jpg" {
			return nil
		}
	case dir == "templates":
		if ext == ".html" {
			return nil
		}
		return fail("„%s“: unter templates/ sind nur .html-Dateien erlaubt.", rel)
	case dir == "assets":
		if ext != ".html" {
			return nil
		}
		return fail("„%s“: HTML gehört nach templates/, nicht nach assets/.", rel)
	}
	return fail("„%s“ gehört nicht zur Theme-Struktur (erlaubt: theme.json, screenshot.webp, README.md, templates/, assets/).", rel)
}

var (
	// externe Adressen: http(s)://host …
	extURLRE = regexp.MustCompile(`(?i)\bhttps?://([a-z0-9.-]*)`)
	// … und protokoll-relative Adressen in Attributen, url(), @import, Strings.
	relURLRE    = regexp.MustCompile(`(?i)(?:(?:src|href|action|srcset|poster|data|xlink:href)\s*=\s*["']?|url\(\s*["']?|@import\s+["']|["'` + "`" + `])\s*//[a-z0-9]`)
	handlerRE   = regexp.MustCompile(`(?i)<[^>]*\s(on[a-z]+)\s*=`)
	jsURLRE     = regexp.MustCompile(`(?i)javascript\s*:`)
	scriptTagRE = regexp.MustCompile(`(?i)<script\b[^>]*>`)
	svgBadRE    = regexp.MustCompile(`(?i)<(script|foreignObject)\b`)
)

// checkContent: Textdateien UTF-8 ohne externe Ressourcen und ohne
// Inline-Handler; Binärdateien mit passenden Magic Bytes; nichts Ausführbares.
func checkContent(rel string, b []byte) error {
	for _, magic := range [][]byte{[]byte("\x7fELF"), []byte("MZ"), []byte("#!"), {0xca, 0xfe, 0xba, 0xbe}, {0xcf, 0xfa, 0xed, 0xfe}, {0xce, 0xfa, 0xed, 0xfe}} {
		if bytes.HasPrefix(b, magic) {
			return fail("„%s“ ist eine ausführbare Datei – nicht erlaubt.", rel)
		}
	}
	ext := strings.ToLower(path.Ext(rel))
	if !textExt[ext] {
		if !magicOK(ext, b) {
			return fail("„%s“: Inhalt passt nicht zur Endung %s.", rel, ext)
		}
		return nil
	}
	if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return fail("„%s“: Textdateien müssen UTF-8 sein.", rel)
	}
	s := string(b)
	switch ext {
	case ".html", ".css", ".js", ".svg":
		for _, m := range extURLRE.FindAllStringSubmatch(s, -1) {
			host := strings.ToLower(m[1])
			if host == "schema.org" || host == "www.schema.org" || ((ext == ".svg" || ext == ".html") && host == "www.w3.org") {
				continue
			}
			return fail("„%s“: externe Adresse „%s“ – Themes dürfen nichts von fremden Servern laden (DSGVO). Dateien bitte unter assets/ mitliefern.", rel, shorten(m[0]+"…"))
		}
		if m := relURLRE.FindString(s); m != "" {
			return fail("„%s“: externe Adresse („//…“) – Themes dürfen nichts von fremden Servern laden.", rel)
		}
	}
	switch ext {
	case ".html", ".svg":
		if m := handlerRE.FindStringSubmatch(s); m != nil {
			return fail("„%s“: Inline-Event-Handler „%s=“ sind nicht erlaubt (Skripte nur als Datei unter assets/js/).", rel, m[1])
		}
		if jsURLRE.MatchString(s) {
			return fail("„%s“: „javascript:“-Adressen sind nicht erlaubt.", rel)
		}
	case ".css":
		if jsURLRE.MatchString(s) {
			return fail("„%s“: „javascript:“-Adressen sind nicht erlaubt.", rel)
		}
	}
	switch ext {
	case ".svg":
		if m := svgBadRE.FindStringSubmatch(s); m != nil {
			return fail("„%s“: <%s> in SVG-Dateien ist nicht erlaubt.", rel, m[1])
		}
	case ".html":
		for _, tag := range scriptTagRE.FindAllString(s, -1) {
			l := strings.ToLower(tag)
			if !strings.Contains(l, "src=") && !strings.Contains(l, "application/ld+json") {
				return fail("„%s“: Inline-Skripte sind nicht erlaubt – bitte als Datei unter assets/js/ mit <script src=\"{{ asset \"js/…\" }}\" defer>.", rel)
			}
		}
	}
	return nil
}

func shorten(s string) string {
	if len(s) > 60 {
		return s[:60] + "…"
	}
	return s
}

func magicOK(ext string, b []byte) bool {
	switch ext {
	case ".png":
		return bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n"))
	case ".jpg", ".jpeg":
		return bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff})
	case ".webp":
		return len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP"
	case ".gif":
		return bytes.HasPrefix(b, []byte("GIF87a")) || bytes.HasPrefix(b, []byte("GIF89a"))
	case ".ico":
		return bytes.HasPrefix(b, []byte{0, 0, 1, 0})
	case ".avif":
		return len(b) >= 12 && string(b[4:8]) == "ftyp"
	case ".woff2":
		return bytes.HasPrefix(b, []byte("wOF2"))
	case ".woff":
		return bytes.HasPrefix(b, []byte("wOFF"))
	}
	return false
}

// checkManifest prüft theme.json und die Pflichtdateien.
func (p *pkg) checkManifest(prefix string, has func(string) bool, cmsVersion string) error {
	raw, ok := p.files["theme.json"]
	if !ok {
		return fail("theme.json fehlt.")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var m manifest
	if err := dec.Decode(&m); err != nil {
		return fail("theme.json ist ungültig: %s", jsonErr(err))
	}
	if dec.More() {
		return fail("theme.json ist ungültig: nach dem Objekt folgen weitere Daten.")
	}
	switch {
	case m.Schema != 1:
		return fail("theme.json: „schema“ muss 1 sein (Theme-Spezifikation v1).")
	case !idRE.MatchString(m.ID):
		return fail("theme.json: „id“ nur Kleinbuchstaben, Ziffern und Bindestrich, 2–41 Zeichen (z. B. weingut-klassik).")
	case prefix != "" && prefix != m.ID:
		return fail("theme.json: „id“ (%s) muss dem Ordnernamen im ZIP (%s) entsprechen.", m.ID, prefix)
	case !versionRE.MatchString(m.Version):
		return fail("theme.json: „version“ muss eine SemVer-Version sein (z. B. 1.0.0).")
	case m.Type != "website" && m.Type != "shop":
		return fail("theme.json: „type“ muss „website“ oder „shop“ sein.")
	}
	for _, f := range []struct {
		label, v string
		min, max int
	}{{"name", m.Name, 1, 80}, {"description", m.Description, 0, 300}, {"author", m.Author, 0, 120}, {"license", m.License, 0, 60}} {
		n := utf8.RuneCountInString(strings.TrimSpace(f.v))
		if n < f.min || n > f.max || strings.ContainsAny(f.v, "\x00\r\n\t<>") {
			return fail("theme.json: „%s“ muss %d bis %d Zeichen ohne Zeilenumbrüche und spitze Klammern haben.", f.label, f.min, f.max)
		}
	}
	m.Name = strings.TrimSpace(m.Name)

	// Abhängigkeiten
	if m.Requires.CMS != "" {
		req := cmsReqRE.FindStringSubmatch(m.Requires.CMS)
		if req == nil {
			return fail("theme.json: „requires.cms“ bitte als „>=x.y.z“ angeben.")
		}
		if cur, ok := parseVersion(cmsVersion); ok && less(cur, [3]int{atoi(req[1]), atoi(req[2]), atoi(req[3])}) {
			return fail("Das Theme braucht STYRIXA CMS %s oder neuer (installiert: %s). Bitte zuerst das CMS aktualisieren.", strings.TrimSpace(strings.TrimPrefix(m.Requires.CMS, ">=")), cmsVersion)
		}
	}
	mods := map[string]bool{}
	for _, id := range m.Requires.Modules {
		if !modIDRE.MatchString(id) {
			return fail("theme.json: unbekanntes Modul „%s“ in „requires.modules“.", shorten(id))
		}
		mods[id] = true
		if !has(id) {
			return fail("Das Theme braucht das Modul „%s“, das in diesem CMS nicht enthalten ist.", id)
		}
	}
	if m.Type == "shop" {
		if !mods["shop"] || !mods["media"] {
			return fail("theme.json: Ein Shop-Theme muss in „requires.modules“ „shop“ und „media“ nennen.")
		}
		for _, f := range []string{"catalog.html", "product.html", "cart.html"} {
			if _, ok := p.files["templates/shop/"+f]; !ok {
				return fail("Shop-Theme: templates/shop/%s fehlt.", f)
			}
		}
	}

	// Pflichtdateien
	for _, f := range []string{"templates/layout.html", "templates/page.html", "assets/css/theme.css"} {
		if _, ok := p.files[f]; !ok {
			return fail("Pflichtdatei %s fehlt.", f)
		}
	}

	// Tokens
	if m.Tokens != nil {
		t, err := core.CheckThemeTokens(core.ThemeTokens{Colors: m.Tokens.Color, FontHeading: m.Tokens.Font.Heading, FontBody: m.Tokens.Font.Body,
			Radius: m.Tokens.Radius, Space: m.Tokens.Space, Container: m.Tokens.Container})
		if err != nil {
			return fail("theme.json, Tokens: %s", err)
		}
		p.tokens = &t
	}

	// Schriften
	if len(m.Fonts) > 20 {
		return fail("theme.json: höchstens 20 Schriften.")
	}
	for i, f := range m.Fonts {
		ext := path.Ext(f.File)
		switch {
		case !familyRE.MatchString(f.Family):
			return fail("theme.json, Schrift %d: „family“ nur Buchstaben, Ziffern, Leerzeichen und Bindestrich (höchstens 40 Zeichen).", i+1)
		case !strings.HasPrefix(f.File, "assets/fonts/") || (ext != ".woff2" && ext != ".woff"):
			return fail("theme.json, Schrift „%s“: „file“ muss eine .woff2- oder .woff-Datei unter assets/fonts/ sein.", f.Family)
		case p.files[f.File] == nil:
			return fail("theme.json, Schrift „%s“: Datei %s fehlt im ZIP.", f.Family, shorten(f.File))
		case !validWeight(f.Weight):
			return fail("theme.json, Schrift „%s“: „weight“ wie 400 oder \"100 900\".", f.Family)
		case f.Style != "" && f.Style != "normal" && f.Style != "italic":
			return fail("theme.json, Schrift „%s“: „style“ muss normal oder italic sein.", f.Family)
		}
	}
	p.m = m
	return nil
}

func validWeight(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return true
	}
	var n int
	if json.Unmarshal(raw, &n) == nil {
		return weightRE.MatchString(strconv.Itoa(n))
	}
	var s string
	return json.Unmarshal(raw, &s) == nil && weightRE.MatchString(s)
}

func jsonErr(err error) string {
	var se *json.SyntaxError
	if errors.As(err, &se) {
		return fmt.Sprintf("Syntaxfehler an Stelle %d.", se.Offset)
	}
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) {
		return fmt.Sprintf("„%s“ hat den falschen Typ.", te.Field)
	}
	if s, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return "unbekanntes Feld " + s + "."
	}
	return "kein gültiges JSON-Objekt."
}

// parseVersion liest „v1.2.3“ oder „1.2.3-…“; „dev“ → ok = false.
func parseVersion(v string) ([3]int, bool) {
	v = strings.TrimPrefix(v, "v")
	parts := strings.SplitN(v, ".", 3)
	if len(parts) != 3 {
		return [3]int{}, false
	}
	var out [3]int
	for i, s := range parts {
		end := 0
		for end < len(s) && s[end] >= '0' && s[end] <= '9' {
			end++
		}
		if end == 0 || end > 4 {
			return [3]int{}, false
		}
		out[i] = atoi(s[:end])
	}
	return out, true
}

func less(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// assetNames liefert die Dateien unter assets/ (für asset im Probelauf).
func (p *pkg) assetNames() []string {
	var out []string
	for f := range p.files {
		if rest, ok := strings.CutPrefix(f, "assets/"); ok {
			out = append(out, rest)
		}
	}
	sort.Strings(out)
	return out
}
