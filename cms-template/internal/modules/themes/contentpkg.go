package themes

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Prüfung eines Content-Pakets (Session T.1, „STYRIXA Content-Paket v1“).
// Alles geschieht im Speicher, bevor etwas geschrieben wird. Jede Ablehnung
// ist ein inputError mit deutscher Meldung und Dateiname.

const (
	maxContentZip   = 50 << 20
	maxContentPages = 50
	maxContentImgs  = 60
	maxImageBytes   = 20 << 20
	maxManifest     = 1 << 20
	maxPageFile     = 1 << 20
	maxSEOTitle     = 70
	maxSEODesc      = 160
	maxAnswer       = 1000

	// imgPlaceholder ist der Bildpfad im gespeicherten Body bis zum Import:
	// /__import__/<Nummer des Bilds>. Beim Import wird er ersetzt.
	imgPlaceholder = "/__import__/"
)

var contentRules = zipRules{
	maxZip: maxContentZip, maxUnpacked: maxContentZip, maxFiles: maxContentPages + maxContentImgs + 4, maxEntries: 400,
	sizeLabel: "50 MB", root: "content.json", folder: "Paket-Ordner",
	msgNotZip:      "Keine gültige ZIP-Datei. Bitte das Inhaltspaket als .zip hochladen.",
	msgTooMany:     "Das ZIP enthält zu viele Einträge (höchstens %d Dateien).",
	msgSymlink:     "„%s“ ist ein symbolischer Link – Links sind in Inhaltspaketen nicht erlaubt.",
	msgRootMissing: "content.json fehlt. Sie muss in der Wurzel des ZIPs (oder in einem gemeinsamen Oberordner) liegen.",
	msgUnpacked:    "Das Paket ist entpackt größer als 50 MB.",
	msgFiles:       "Das Paket hat mehr als %d Dateien (höchstens 50 Seiten und 60 Bilder).",
}

var (
	pkgSlugRE  = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	languages  = map[string]bool{"de": true, "de-AT": true, "de-DE": true, "de-CH": true}
	imageTypes = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true}
)

type contentManifest struct {
	Schema   int         `json:"schema"`
	Name     string      `json:"name"`
	Version  string      `json:"version"`
	Language string      `json:"language"`
	Pages    []pageEntry `json:"pages"`
}

type pageEntry struct {
	Slug   string `json:"slug"`
	Title  string `json:"title"`
	Parent string `json:"parent"`
	Order  int    `json:"order"`
	Home   bool   `json:"home"`
	SEO    *struct {
		Title       string `json:"title"`
		Description string `json:"description"`
	} `json:"seo"`
	Answer *struct {
		Question string `json:"question"`
		Answer   string `json:"answer"`
	} `json:"answer"`
}

type mediaManifest struct {
	Images []struct {
		File       string `json:"file"`
		Alt        string `json:"alt"`
		Decorative bool   `json:"decorative"`
		Folder     string `json:"folder"`
	} `json:"images"`
}

// cPage ist eine geprüfte Seite in Anlage-Reihenfolge (Eltern vor Kindern,
// Geschwister nach order).
type cPage struct {
	Slug, Title, File string
	Parent            int    // Index in cpkg.pages, -1 = oberste Ebene
	PkgPath           string // Pfad im Paket (a/b), für Vorschau und Tiefe
	Home              bool
	Body              string // Editor.js mit Platzhaltern für Bilder
	SEOTitle, SEODesc string
}

// cImage ist ein Bild aus media/.
type cImage struct {
	File, Name, Alt, Folder string
	Decorative              bool
	Data                    []byte
}

type cpkg struct {
	Name, Version, Language string
	Pages                   []cPage
	Images                  []cImage
	Warnings                []string
}

// pageCheck prüft eine Seite (core.PageImporter.CheckImportPage).
type pageCheck func(core.ImportPage) error

// checkContentZip prüft ein Content-Paket vollständig.
func checkContentZip(data []byte, check pageCheck) (*cpkg, error) {
	files, _, err := unzip(data, contentRules)
	if err != nil {
		return nil, err
	}
	byName := map[string][]byte{}
	var pageFiles, imageFiles []string
	for _, f := range files {
		rel, ext := f.rel, strings.ToLower(path.Ext(f.rel))
		dir, base, nested := strings.Cut(rel, "/")
		switch {
		case rel == "content.json":
		case !nested && (ext == ".md" || ext == ".txt"): // README u. Ä., wird ignoriert
			continue
		case nested && dir == "pages" && !strings.Contains(base, "/") && (ext == ".json" || ext == ".md"):
			pageFiles = append(pageFiles, rel)
		case rel == "media/media.json":
		case nested && dir == "media" && !strings.Contains(base, "/") && imageTypes[ext]:
			imageFiles = append(imageFiles, rel)
		case nested && dir == "media" && !strings.Contains(base, "/"):
			return nil, fail("„%s“: Bilder nur als JPEG, PNG oder WebP.", rel)
		default:
			return nil, fail("„%s“ gehört nicht zum Inhaltspaket (erlaubt: content.json, pages/<adresse>.json oder .md, media/ mit Bildern und media.json).", rel)
		}
		byName[rel] = f.data
	}
	if len(pageFiles) > maxContentPages {
		return nil, fail("Das Paket enthält mehr als %d Seiten.", maxContentPages)
	}
	if len(imageFiles) > maxContentImgs {
		return nil, fail("Das Paket enthält mehr als %d Bilder.", maxContentImgs)
	}

	var man contentManifest
	if err := decodeStrict("content.json", byName["content.json"], maxManifest, &man); err != nil {
		return nil, err
	}
	p := &cpkg{Name: strings.TrimSpace(man.Name), Version: man.Version, Language: man.Language}
	if err := checkManifestHead(man); err != nil {
		return nil, err
	}

	// Bilder
	imgIndex := map[string]int{} // „media/x.jpg“ → Index
	sort.Strings(imageFiles)
	for _, rel := range imageFiles {
		b := byName[rel]
		ext := strings.ToLower(path.Ext(rel))
		if ext == ".jpeg" {
			ext = ".jpg"
		}
		if len(b) > maxImageBytes {
			return nil, fail("„%s“ ist zu groß (höchstens 20 MB je Bild).", rel)
		}
		if !magicOK(ext, b) {
			return nil, fail("„%s“: Inhalt passt nicht zur Endung – die Datei ist kein %s-Bild.", rel, strings.ToUpper(strings.TrimPrefix(ext, ".")))
		}
		name := strings.TrimSuffix(path.Base(rel), path.Ext(rel))
		imgIndex[rel] = len(p.Images)
		p.Images = append(p.Images, cImage{File: rel, Name: name, Folder: cleanFolder(p.Name)})
		p.Images[len(p.Images)-1].Data = b
	}
	if raw, ok := byName["media/media.json"]; ok {
		var mm mediaManifest
		if err := decodeStrict("media/media.json", raw, maxManifest, &mm); err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for _, e := range mm.Images {
			rel := "media/" + e.File
			i, ok := imgIndex[rel]
			if !ok || strings.Contains(e.File, "/") {
				return nil, fail("media/media.json: Bild „%s“ gibt es im Ordner media/ nicht.", shorten(e.File))
			}
			if seen[rel] {
				return nil, fail("media/media.json: „%s“ ist doppelt eingetragen.", e.File)
			}
			seen[rel] = true
			if err := checkText("media/media.json", "alt", e.Alt, 0, 250); err != nil {
				return nil, err
			}
			p.Images[i].Alt, p.Images[i].Decorative = strings.TrimSpace(e.Alt), e.Decorative
			if e.Folder != "" {
				f, err := checkFolder(e.Folder)
				if err != nil {
					return nil, fail("media/media.json, „%s“: %s", e.File, err)
				}
				p.Images[i].Folder = f
			}
		}
	}

	// Seiten: Reihenfolge, Eltern, Dateien
	order, err := pageOrder(man.Pages)
	if err != nil {
		return nil, err
	}
	fileOf := map[string]string{}
	for _, rel := range pageFiles {
		slug := strings.TrimSuffix(path.Base(rel), path.Ext(rel))
		if prev, dup := fileOf[slug]; dup {
			return nil, fail("„%s“ und „%s“: je Seite nur eine Datei (.json oder .md).", prev, rel)
		}
		fileOf[slug] = rel
	}
	idx := map[string]int{}
	for _, i := range order {
		e := man.Pages[i]
		rel, ok := fileOf[e.Slug]
		if !ok {
			return nil, fail("content.json: Zur Seite „%s“ fehlt die Datei pages/%s.json oder pages/%s.md.", e.Slug, e.Slug, e.Slug)
		}
		delete(fileOf, e.Slug)
		cp := cPage{Slug: e.Slug, Title: strings.TrimSpace(e.Title), File: rel, Parent: -1, Home: e.Home, PkgPath: e.Slug}
		if e.Parent != "" {
			cp.Parent = idx[e.Parent]
			cp.PkgPath = p.Pages[cp.Parent].PkgPath + "/" + e.Slug
		}
		blocks, err := pageBlocks(rel, byName[rel])
		if err != nil {
			return nil, err
		}
		if e.Answer != nil {
			blocks = append([]mdBlock{{Type: "answer", Data: map[string]any{
				"question": escapeText(e.Answer.Question), "answer": escapeText(e.Answer.Answer), "details": ""}}}, blocks...)
		}
		if err := p.linkImages(rel, blocks, imgIndex); err != nil {
			return nil, err
		}
		if cp.Body, err = blocksJSON(blocks); err != nil {
			return nil, err
		}
		if e.SEO != nil {
			cp.SEOTitle, cp.SEODesc = strings.TrimSpace(e.SEO.Title), strings.TrimSpace(e.SEO.Description)
		}
		parentPath := ""
		if cp.Parent >= 0 {
			parentPath = p.Pages[cp.Parent].PkgPath
		}
		if err := check(core.ImportPage{Title: cp.Title, Slug: cp.Slug, ParentPath: parentPath, Body: cp.Body}); err != nil {
			return nil, fail("„%s“: %s", rel, userMsg(err))
		}
		idx[e.Slug] = len(p.Pages)
		p.Pages = append(p.Pages, cp)
	}
	for _, rel := range fileOf {
		return nil, fail("„%s“ steht nicht in content.json.", rel)
	}
	for _, img := range p.Images {
		if img.Alt == "" && !img.Decorative {
			p.Warnings = append(p.Warnings, fmt.Sprintf("„%s“ hat keinen Alt-Text – es wird als dekoratives Bild importiert. Bitte den Alt-Text danach in den Medien nachtragen.", img.File))
		}
	}
	return p, nil
}

func checkManifestHead(m contentManifest) error {
	switch {
	case m.Schema != 1:
		return fail("content.json: „schema“ muss 1 sein (STYRIXA Content-Paket v1).")
	case !versionRE.MatchString(m.Version):
		return fail("content.json: „version“ muss eine Version wie 1.0.0 sein.")
	case !languages[m.Language]:
		return fail("content.json: „language“ muss de, de-AT, de-DE oder de-CH sein (mehrsprachige Pakete folgen später).")
	case len(m.Pages) == 0:
		return fail("content.json: „pages“ enthält keine Seite.")
	case len(m.Pages) > maxContentPages:
		return fail("content.json: höchstens %d Seiten je Paket.", maxContentPages)
	}
	if err := checkText("content.json", "name", m.Name, 1, 80); err != nil {
		return err
	}
	homes := 0
	for _, e := range m.Pages {
		label := "content.json, Seite „" + shorten(e.Slug) + "“"
		if !pkgSlugRE.MatchString(e.Slug) || len(e.Slug) > 80 {
			return fail("%s: „slug“ nur Kleinbuchstaben, Ziffern und einzelne Bindestriche (höchstens 80 Zeichen).", label)
		}
		if err := checkText(label, "title", e.Title, 1, 200); err != nil {
			return err
		}
		if e.Order < 0 || e.Order > 9999 {
			return fail("%s: „order“ muss zwischen 0 und 9999 liegen.", label)
		}
		if e.Home {
			homes++
		}
		if e.SEO != nil {
			if err := checkText(label, "seo.title", e.SEO.Title, 0, maxSEOTitle); err != nil {
				return err
			}
			if err := checkText(label, "seo.description", e.SEO.Description, 0, maxSEODesc); err != nil {
				return err
			}
		}
		if e.Answer != nil {
			if err := checkText(label, "answer.question", e.Answer.Question, 1, 300); err != nil {
				return err
			}
			if err := checkText(label, "answer.answer", e.Answer.Answer, 1, maxAnswer); err != nil {
				return err
			}
		}
	}
	if homes > 1 {
		return fail("content.json: Nur eine Seite darf „home“: true haben.")
	}
	return nil
}

// pageOrder liefert die Indizes der Seiten: Eltern vor Kindern, Geschwister
// nach order (bei Gleichstand wie in der Datei).
func pageOrder(pages []pageEntry) ([]int, error) {
	bySlug := map[string]int{}
	for i, e := range pages {
		if _, dup := bySlug[e.Slug]; dup {
			return nil, fail("content.json: Die Seite „%s“ kommt doppelt vor.", e.Slug)
		}
		bySlug[e.Slug] = i
	}
	children := map[string][]int{}
	for i, e := range pages {
		if e.Parent != "" {
			if _, ok := bySlug[e.Parent]; !ok {
				return nil, fail("content.json, Seite „%s“: Elternseite „%s“ steht nicht im Paket.", e.Slug, shorten(e.Parent))
			}
			if e.Parent == e.Slug {
				return nil, fail("content.json, Seite „%s“: Eine Seite kann nicht ihre eigene Elternseite sein.", e.Slug)
			}
		}
		children[e.Parent] = append(children[e.Parent], i)
	}
	for _, list := range children {
		sort.SliceStable(list, func(a, b int) bool { return pages[list[a]].Order < pages[list[b]].Order })
	}
	var out []int
	var walk func(parent string)
	walk = func(parent string) {
		for _, i := range children[parent] {
			out = append(out, i)
			walk(pages[i].Slug)
		}
	}
	walk("")
	if len(out) != len(pages) {
		return nil, fail("content.json: Die Elternseiten bilden einen Kreis – bitte „parent“ prüfen.")
	}
	return out, nil
}

// pageBlocks liest pages/<slug>.json oder .md.
func pageBlocks(rel string, b []byte) ([]mdBlock, error) {
	if len(b) > maxPageFile {
		return nil, fail("„%s“ ist zu groß (höchstens 1 MB).", rel)
	}
	if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return nil, fail("„%s“: Textdateien müssen UTF-8 sein.", rel)
	}
	if strings.HasSuffix(rel, ".md") {
		blocks, err := markdownBlocks(string(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))))
		if err != nil {
			return nil, fail("„%s“, %s", rel, err)
		}
		return blocks, nil
	}
	var doc struct {
		Time    int64     `json:"time"`
		Blocks  []mdBlock `json:"blocks"`
		Version string    `json:"version"`
	}
	if err := decodeStrict(rel, b, maxPageFile, &doc); err != nil {
		return nil, err
	}
	for i, bl := range doc.Blocks {
		if bl.Type == "raw" {
			return nil, fail("„%s“, Block %d: Raw-HTML-Blöcke sind in Inhaltspaketen nicht erlaubt.", rel, i+1)
		}
		if bl.Data == nil {
			doc.Blocks[i].Data = map[string]any{}
		}
	}
	return doc.Blocks, nil
}

// linkImages ersetzt Bildadressen (media/…) durch Platzhalter und übernimmt
// fehlende Alt-Texte aus dem Text.
func (p *cpkg) linkImages(rel string, blocks []mdBlock, imgIndex map[string]int) error {
	for i, bl := range blocks {
		if bl.Type != "image" {
			continue
		}
		u, _ := bl.Data["url"].(string)
		if f, ok := bl.Data["file"].(map[string]any); ok {
			if fu, _ := f["url"].(string); fu != "" {
				u = fu
			}
		}
		l := strings.ToLower(u)
		if strings.HasPrefix(l, "http:") || strings.HasPrefix(l, "https:") || strings.HasPrefix(u, "//") {
			return fail("„%s“, Block %d: externe Bild-Adresse „%s“ – Bilder müssen im Paket unter media/ liegen (DSGVO).", rel, i+1, shorten(u))
		}
		n, ok := imgIndex[strings.TrimPrefix(u, "./")]
		if !ok {
			return fail("„%s“, Block %d: Bild „%s“ gibt es im Ordner media/ nicht.", rel, i+1, shorten(u))
		}
		alt, _ := bl.Data["alt"].(string)
		if p.Images[n].Alt == "" && strings.TrimSpace(alt) != "" {
			p.Images[n].Alt = strings.TrimSpace(alt)
		}
		caption, _ := bl.Data["caption"].(string)
		blocks[i].Data = map[string]any{"url": fmt.Sprintf("%s%d", imgPlaceholder, n), "alt": alt, "caption": caption}
	}
	return nil
}

// decodeStrict liest genau ein JSON-Objekt ohne unbekannte Felder.
func decodeStrict(name string, raw []byte, max int, v any) error {
	if raw == nil {
		return fail("%s fehlt.", name)
	}
	if len(raw) > max {
		return fail("%s ist zu groß.", name)
	}
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fail("%s ist ungültig: %s", name, jsonErr(err))
	}
	if dec.More() {
		return fail("%s ist ungültig: nach dem Objekt folgen weitere Daten.", name)
	}
	return nil
}

func checkText(where, field, v string, min, max int) error {
	n := utf8.RuneCountInString(strings.TrimSpace(v))
	if n < min || n > max || strings.ContainsAny(v, "\x00\r\n\t<>") {
		if min > 0 {
			return fail("%s: „%s“ muss %d bis %d Zeichen ohne Zeilenumbrüche und spitze Klammern haben.", where, field, min, max)
		}
		return fail("%s: „%s“ darf höchstens %d Zeichen ohne Zeilenumbrüche und spitze Klammern haben.", where, field, max)
	}
	return nil
}

// checkFolder: höchstens 3 Ebenen „a/b/c“, je höchstens 80 Zeichen.
func checkFolder(f string) (string, error) {
	segs := strings.Split(strings.Trim(f, "/"), "/")
	if len(segs) > 3 {
		return "", errors.New("Ordner höchstens 3 Ebenen tief.")
	}
	for i, s := range segs {
		s = strings.TrimSpace(s)
		if s == "" || utf8.RuneCountInString(s) > 80 || strings.ContainsAny(s, "\x00\r\n\t<>") {
			return "", errors.New("ungültiger Ordnername.")
		}
		segs[i] = s
	}
	return strings.Join(segs, "/"), nil
}

// cleanFolder: Standardordner für Bilder = Paketname.
func cleanFolder(name string) string {
	f, err := checkFolder(strings.ReplaceAll(name, "/", "-"))
	if err != nil {
		return ""
	}
	return f
}

func escapeText(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return r.Replace(strings.TrimSpace(s))
}

// userMsg liefert die Kundenmeldung eines Fehlers.
func userMsg(err error) string {
	var um core.UserMessager
	if errors.As(err, &um) {
		return err.Error() // Kette aus Kundentexten, z. B. „Block 3: …“
	}
	var ie inputError
	if errors.As(err, &ie) {
		return ie.Error()
	}
	return "Die Seite ist ungültig."
}
