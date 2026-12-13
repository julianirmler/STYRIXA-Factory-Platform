package themes

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	iofs "io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Session T.1: Content-Pakete – Prüfung, Markdown, Ablauf, Rückgängig.

const exampleDir = "../../../../docs/kunden/beispiele/inhaltspaket-beispiel"
const exampleZip = "../../../../docs/kunden/beispiele/inhaltspaket-beispiel.zip"

var jpegBytes = []byte{0xff, 0xd8, 0xff, 0xe0, 0, 0x10, 'J', 'F', 'I', 'F', 0}

// pkgFiles liest das Beispielpaket als Dateiliste (ohne Ordner-Einträge).
func pkgFiles(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(exampleDir, func(p string, d iofs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(exampleDir, p)
		b, err := os.ReadFile(p)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	zs := make([]zf, 0, len(names))
	for _, n := range names {
		zs = append(zs, zf{name: n, data: []byte(files[n])})
	}
	return makeZip(t, zs)
}

func edit(files map[string]string, kv ...string) map[string]string {
	out := map[string]string{}
	for k, v := range files {
		out[k] = v
	}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] == remove {
			delete(out, kv[i])
		} else {
			out[kv[i]] = kv[i+1]
		}
	}
	return out
}

// acceptAll ersetzt die Prüfung durch Content (eigene Tests dort) – bis auf
// Pflichtseiten und Raw-HTML, damit die Meldungen samt Dateiname geprüft werden.
func acceptAll(p core.ImportPage) error {
	if p.Slug == "impressum" {
		return userErr("Pflichtseiten gehören nicht in ein Inhaltspaket.")
	}
	if strings.Contains(p.Body, "<script") || strings.Contains(p.Body, `\u003cscript`) {
		return userErr("HTML-Tag <script> ist nicht erlaubt.")
	}
	return nil
}

type userErr string

func (e userErr) Error() string       { return string(e) }
func (e userErr) UserMessage() string { return string(e) }

func TestExampleZipMatchesFolder(t *testing.T) {
	data, err := os.ReadFile(exampleZip)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	want := pkgFiles(t)
	got := map[string]string{}
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		rc, _ := f.Open()
		var b bytes.Buffer
		b.ReadFrom(rc)
		rc.Close()
		got[f.Name] = b.String()
	}
	if len(got) != len(want) {
		t.Fatalf("ZIP hat %d Dateien, Ordner %d – Beispiel-ZIP neu packen (docs/kunden/INHALTSPAKET.md)", len(got), len(want))
	}
	for n, v := range want {
		if got[n] != v {
			t.Errorf("%s weicht im ZIP vom Ordner ab – Beispiel-ZIP neu packen", n)
		}
	}
	p, err := checkContentZip(data, acceptAll)
	if err != nil {
		t.Fatalf("Beispielpaket abgelehnt: %v", err)
	}
	var order []string
	for _, pg := range p.Pages {
		order = append(order, pg.PkgPath)
	}
	if strings.Join(order, " ") != "start weine weine/sauvignon-blanc weine/welschriesling kontakt" {
		t.Errorf("Reihenfolge %v", order)
	}
	if len(p.Images) != 1 || p.Images[0].Alt == "" || p.Images[0].Folder != "Weingut Muster" || len(p.Warnings) != 0 {
		t.Errorf("Bilder %+v, Hinweise %v", p.Images, p.Warnings)
	}
	// Antwort-Block als erster Block, Bild als Platzhalter.
	if !strings.HasPrefix(p.Pages[0].Body, `{"blocks":[{"type":"answer"`) || !strings.Contains(p.Pages[0].Body, `"url":"/__import__/0"`) {
		t.Errorf("Body der Startseite: %s", p.Pages[0].Body)
	}
	if p.Pages[0].SEOTitle == "" || !p.Pages[0].Home {
		t.Errorf("Startseite: %+v", p.Pages[0])
	}
}

func TestContentZipRejects(t *testing.T) {
	base := pkgFiles(t)
	manifest := func(pages string) string {
		return `{"schema":1,"name":"T","version":"1.0.0","language":"de","pages":[` + pages + `]}`
	}
	var manyPages, manyFiles []string
	many := map[string]string{}
	for i := 0; i < 51; i++ {
		manyPages = append(manyPages, fmt.Sprintf(`{"slug":"s%d","title":"S"}`, i))
		many[fmt.Sprintf("pages/s%d.md", i)] = "x"
	}
	_ = manyFiles
	imgs := map[string]string{}
	for i := 0; i < 61; i++ {
		imgs[fmt.Sprintf("media/b%d.jpg", i)] = string(jpegBytes)
	}

	bomb := map[string]string{"content.json": base["content.json"], "pages/start.md": strings.Repeat("a", 2<<20)}
	cases := []struct {
		name string
		zip  func() []byte
		want string
	}{
		{"kein ZIP", func() []byte { return []byte("kein zip") }, "Keine gültige ZIP-Datei"},
		{"Zip-Slip", func() []byte { return zipOf(t, edit(base, "../evil.md", "x")) }, "Zip-Slip"},
		{"Symlink", func() []byte {
			return makeZip(t, []zf{{name: "content.json", data: []byte(base["content.json"])}, {name: "pages/x.md", data: []byte("/etc/passwd"), mode: iofs.ModeSymlink | 0o777}})
		}, "symbolischer Link"},
		{"Zip-Bombe", func() []byte { return zipOf(t, bomb) }, "Zip-Bombe"},
		{"zu groß", func() []byte { return make([]byte, maxContentZip+1) }, "zu groß (höchstens 50 MB)"},
		{"zu viele Dateien", func() []byte {
			f := edit(base)
			for i := 0; i < 120; i++ {
				f[fmt.Sprintf("pages/x%d.md", i)] = "x"
			}
			return zipOf(t, f)
		}, "mehr als 114 Dateien"},
		{"mehr als 50 Seiten", func() []byte {
			f := edit(many, "content.json", manifest(strings.Join(manyPages, ",")))
			return zipOf(t, f)
		}, "mehr als 50 Seiten"},
		{"mehr als 60 Bilder", func() []byte {
			f := edit(base)
			for k, v := range imgs {
				f[k] = v
			}
			return zipOf(t, f)
		}, "mehr als 60 Bilder"},
		{"content.json fehlt", func() []byte { return zipOf(t, edit(base, "content.json", remove)) }, "content.json fehlt"},
		{"unbekanntes Feld", func() []byte {
			return zipOf(t, edit(base, "content.json", strings.Replace(base["content.json"], `"schema": 1,`, `"schema": 1, "operator": {},`, 1)))
		}, "unbekanntes Feld \"operator\""},
		{"unbekanntes Feld Seite", func() []byte {
			return zipOf(t, edit(base, "content.json", strings.Replace(base["content.json"], `"order": 1 },`, `"order": 1, "price": 5 },`, 1)))
		}, "unbekanntes Feld \"price\""},
		{"unbekanntes Feld media.json", func() []byte {
			return zipOf(t, edit(base, "media/media.json", `{"images":[],"users":[]}`))
		}, "unbekanntes Feld \"users\""},
		{"falsche Sprache", func() []byte {
			return zipOf(t, edit(base, "content.json", strings.Replace(base["content.json"], `"de-AT"`, `"en"`, 1)))
		}, "„language“"},
		{"Pflichtseite", func() []byte {
			return zipOf(t, edit(base, "content.json", manifest(`{"slug":"impressum","title":"Impressum"}`), "pages/impressum.md", "x"))
		}, "„pages/impressum.md“: Pflichtseiten"},
		{"Raw-HTML in Markdown", func() []byte { return zipOf(t, edit(base, "pages/kontakt.md", "Text\n\n<div>roh</div>\n")) }, "„pages/kontakt.md“, Zeile 3: HTML"},
		{"script in Markdown", func() []byte { return zipOf(t, edit(base, "pages/kontakt.md", "Hallo <script>x</script>")) }, "„pages/kontakt.md“, Zeile 1: HTML"},
		{"Raw-Block in JSON", func() []byte {
			return zipOf(t, edit(base, "pages/weine.json", `{"blocks":[{"type":"raw","data":{"html":"<b>x</b>"}}]}`))
		}, "„pages/weine.json“, Block 1: Raw-HTML"},
		{"script in JSON", func() []byte {
			return zipOf(t, edit(base, "pages/weine.json", `{"blocks":[{"type":"paragraph","data":{"text":"<script>x</script>"}}]}`))
		}, "„pages/weine.json“: HTML-Tag <script>"},
		{"javascript-Link in Markdown", func() []byte {
			return zipOf(t, edit(base, "pages/kontakt.md", "[klick](javascript:alert(1))"))
		}, "„pages/kontakt.md“, Zeile 1: Die Link-Adresse"},
		{"externes Bild Markdown", func() []byte {
			return zipOf(t, edit(base, "pages/kontakt.md", "![x](https://cdn.example.com/a.jpg)"))
		}, "„pages/kontakt.md“, Block 1: externe Bild-Adresse"},
		{"externes Bild JSON", func() []byte {
			return zipOf(t, edit(base, "pages/weine.json", `{"blocks":[{"type":"image","data":{"file":{"url":"//cdn.example.com/a.jpg"}}}]}`))
		}, "„pages/weine.json“, Block 1: externe Bild-Adresse"},
		{"Bild fehlt", func() []byte { return zipOf(t, edit(base, "pages/kontakt.md", "![x](media/fehlt.jpg)")) }, "gibt es im Ordner media/ nicht"},
		{"falsche Magic Bytes", func() []byte { return zipOf(t, edit(base, "media/weingarten.jpg", "GIF89a....")) }, "„media/weingarten.jpg“: Inhalt passt nicht"},
		{"falscher Bildtyp", func() []byte { return zipOf(t, edit(base, "media/a.gif", "GIF89a")) }, "„media/a.gif“: Bilder nur als JPEG"},
		{"fremde Datei", func() []byte { return zipOf(t, edit(base, "theme.json", "{}")) }, "„theme.json“ gehört nicht zum Inhaltspaket"},
		{"Seite ohne Datei", func() []byte { return zipOf(t, edit(base, "pages/kontakt.md", remove)) }, "fehlt die Datei pages/kontakt.json"},
		{"Datei ohne Seite", func() []byte { return zipOf(t, edit(base, "pages/extra.md", "x")) }, "„pages/extra.md“ steht nicht in content.json"},
		{"zwei Dateien", func() []byte { return zipOf(t, edit(base, "pages/kontakt.json", `{"blocks":[]}`)) }, "je Seite nur eine Datei"},
		{"Elternseite fehlt", func() []byte {
			return zipOf(t, edit(base, "content.json", manifest(`{"slug":"a","title":"A","parent":"b"}`), "pages/a.md", "x"))
		}, "Elternseite „b“ steht nicht im Paket"},
		{"Kreis", func() []byte {
			return zipOf(t, edit(map[string]string{}, "content.json", manifest(`{"slug":"a","title":"A","parent":"b"},{"slug":"b","title":"B","parent":"a"}`), "pages/a.md", "x", "pages/b.md", "x"))
		}, "Kreis"},
		{"Tabelle", func() []byte { return zipOf(t, edit(base, "pages/kontakt.md", "| a | b |\n|---|---|")) }, "Tabellen"},
		{"Code-Block", func() []byte { return zipOf(t, edit(base, "pages/kontakt.md", "```\ncode\n```")) }, "Code-Blöcke"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := checkContentZip(c.zip(), acceptAll)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Fehler %v, erwartet „%s“", err, c.want)
			}
			if _, ok := err.(inputError); !ok {
				t.Errorf("keine Kundenmeldung: %T", err)
			}
		})
	}
}

func TestMarkdownBlocks(t *testing.T) {
	cases := []struct{ in, want string }{
		{"# Titel", `[{"type":"header","data":{"level":2,"text":"Titel"}}]`},
		{"### Klein", `[{"type":"header","data":{"level":4,"text":"Klein"}}]`},
		{"Zeile eins\nZeile zwei\n\nNeu", `[{"type":"paragraph","data":{"text":"Zeile eins Zeile zwei"}},{"type":"paragraph","data":{"text":"Neu"}}]`},
		{"**fett** und *kursiv* & mehr", `[{"type":"paragraph","data":{"text":"<b>fett</b> und <i>kursiv</i> &amp; mehr"}}]`},
		{"[Kontakt](/kontakt)", `[{"type":"paragraph","data":{"text":"<a href=\"/kontakt\">Kontakt</a>"}}]`},
		{"- a\n- b", `[{"type":"list","data":{"items":[{"content":"a","items":[]},{"content":"b","items":[]}],"style":"unordered"}}]`},
		{"1. a\n2. b", `[{"type":"list","data":{"items":[{"content":"a","items":[]},{"content":"b","items":[]}],"style":"ordered"}}]`},
		{"> Zitat\n> weiter", `[{"type":"quote","data":{"caption":"","text":"Zitat<br>weiter"}}]`},
		{"---", `[{"type":"delimiter","data":{}}]`},
		{"![Alt](media/a.jpg)", `[{"type":"image","data":{"alt":"Alt","caption":"","url":"media/a.jpg"}}]`},
		{"3 < 5", `[{"type":"paragraph","data":{"text":"3 &lt; 5"}}]`},
	}
	for _, c := range cases {
		blocks, err := markdownBlocks(c.in)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		b, _ := json.Marshal(blocks)
		var got, want any
		json.Unmarshal(b, &got)
		if err := json.Unmarshal([]byte(c.want), &want); err != nil {
			t.Fatalf("%q: Testdaten: %v", c.in, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q\n got:  %s\n want: %s", c.in, b, c.want)
		}
	}
	bad := []struct{ in, want string }{
		{"#### Tief", "Zeile 1: Überschriften gibt es nur"},
		{"Text\n\n    eingerückt", "Zeile 3: Eingerückte"},
		{"- a\n  - b", "Zeile 2: Eingerückte"},
		{"* a", "Aufzählungen bitte"},
		{"Code `x`", "Code (`…`)"},
		{"Text ![x](media/a.jpg) Text", "eigene Zeile"},
		{"<!-- Kommentar -->", "HTML"},
		{"***", "Trennlinien"},
		{"[a](ftp://x)", "Link-Adresse"},
	}
	for _, c := range bad {
		if _, err := markdownBlocks(c.in); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: %v, erwartet „%s“", c.in, err, c.want)
		}
	}
}

// ---------- Ablauf mit Attrappen für Content, Media und SEO ----------

type fakeSite struct {
	taken   map[string]bool
	pages   []core.ImportPage // in Anlage-Reihenfolge
	ids     map[int64]string
	edited  map[int64]bool
	deleted map[int64]bool
	nextID  int64
	meta    map[int64]string
}

type fakePages struct{ s *fakeSite }

func (fakePages) ID() string                                                   { return "fakepages" }
func (fakePages) Requires() []string                                           { return nil }
func (fakePages) Migrations() iofs.FS                                          { return nil }
func (fakePages) Mount(*http.ServeMux, core.Deps)                              {}
func (fakePages) AdminNav() []core.NavItem                                     { return nil }
func (f fakePages) CheckImportPage(_ context.Context, p core.ImportPage) error { return acceptAll(p) }
func (f fakePages) PlanImportPath(_ context.Context, parent, slug string) (string, error) {
	p := strings.TrimPrefix(parent+"/"+slug, "/")
	if f.s.taken[p] {
		return p + "-2", nil
	}
	return p, nil
}
func (f fakePages) ImportPage(ctx context.Context, p core.ImportPage, _ int64) (core.ImportedPage, error) {
	parent := ""
	if p.ParentID != 0 {
		parent = f.s.ids[p.ParentID]
	}
	path, _ := f.PlanImportPath(ctx, parent, p.Slug)
	f.s.nextID++
	f.s.ids[f.s.nextID] = path
	f.s.taken[path] = true
	f.s.pages = append(f.s.pages, p)
	return core.ImportedPage{ID: f.s.nextID, RevisionID: f.s.nextID * 10, Path: path, Home: p.Home}, nil
}
func (f fakePages) ImportedPageState(_ context.Context, id, _ int64) (core.ImportedPageState, error) {
	return core.ImportedPageState{Exists: !f.s.deleted[id], Edited: f.s.edited[id], Title: f.s.ids[id]}, nil
}
func (f fakePages) DeleteImportedPage(_ context.Context, id int64) error {
	f.s.deleted[id] = true
	return nil
}

type fakeMedia struct{ s *fakeSite }

func (fakeMedia) ID() string                      { return "fakemedia" }
func (fakeMedia) Requires() []string              { return nil }
func (fakeMedia) Migrations() iofs.FS             { return nil }
func (fakeMedia) Mount(*http.ServeMux, core.Deps) {}
func (fakeMedia) AdminNav() []core.NavItem        { return nil }
func (f fakeMedia) ImportImage(_ context.Context, img core.ImportImage, _ int64) (core.MediaImage, error) {
	if len(img.Variants) == 0 {
		return core.MediaImage{}, userErr("keine Varianten")
	}
	return core.MediaImage{ID: 77, URL: "/media/abc-960.webp", Alt: img.Alt, Width: 960, Height: 640,
		Variants: []core.MediaVariant{{URL: "/media/abc-480.webp", Width: 480}, {URL: "/media/abc-960.webp", Width: 960}}}, nil
}
func (f fakeMedia) ImportedImageState(context.Context, int64) (core.ImportedImageState, error) {
	return core.ImportedImageState{Exists: true, Name: "weingarten", Refs: []string{"Unsere Weine"}}, nil
}
func (f fakeMedia) DeleteImportedImage(context.Context, int64) error { return nil }
func (f fakeMedia) ImportPageMeta(_ context.Context, id int64, title, desc string) error {
	f.s.meta[id] = title + "|" + desc
	return nil
}

type importEnv struct {
	t    *testing.T
	db   *sql.DB
	h    http.Handler
	site *fakeSite
	dir  string
}

func newImportEnv(t *testing.T, withMedia bool) *importEnv {
	t.Helper()
	dir := t.TempDir()
	db, err := core.OpenDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	site := &fakeSite{taken: map[string]bool{"kontakt": true}, ids: map[int64]string{}, edited: map[int64]bool{},
		deleted: map[int64]bool{}, meta: map[int64]string{}}
	m := &module{has: allHas}
	mods := []core.Module{m, fakePages{site}}
	if withMedia {
		mods = append(mods, fakeMedia{site})
	}
	ctx := context.Background()
	if err := core.Migrate(ctx, db, mods); err != nil {
		t.Fatal(err)
	}
	set := core.SettingsStore{DB: db}
	if _, err := db.Exec(`INSERT INTO core_users (email, password_hash, role) VALUES ('a@example.at', 'x', 'admin')`); err != nil {
		t.Fatal(err)
	}
	admin, err := core.NewAdmin(db, set, mods)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	admin.Mount(mux)
	m.Mount(mux, core.Deps{DB: db, Settings: set, Admin: admin, DataDir: dir, Modules: mods})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		role := r.Header.Get("X-Test-Role")
		if role == "" {
			role = core.RoleAdmin
		}
		mux.ServeHTTP(w, r.WithContext(core.WithUser(r.Context(), 1, role)))
	})
	return &importEnv{t: t, db: db, h: core.SecurityHeaders(h), site: site, dir: dir}
}

func (e *importEnv) req(method, path string, body *bytes.Buffer, ctype string, hdr ...string) *httptest.ResponseRecorder {
	if body == nil {
		body = &bytes.Buffer{}
	}
	r := httptest.NewRequest(method, path, body)
	if ctype != "" {
		r.Header.Set("Content-Type", ctype)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e *importEnv) multipart(path, field string, parts ...[]byte) *httptest.ResponseRecorder {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for i, p := range parts {
		fw, _ := mw.CreateFormFile(field, fmt.Sprintf("f%d", i))
		fw.Write(p)
	}
	mw.Close()
	return e.req("POST", path, &b, mw.FormDataContentType())
}

func (e *importEnv) post(path string) *httptest.ResponseRecorder {
	return e.req("POST", path, bytes.NewBufferString("x=1"), "application/x-www-form-urlencoded")
}

// run lädt hoch, startet und arbeitet alle Schritte ab wie der Browser.
func (e *importEnv) run(data []byte) (base string) {
	e.t.Helper()
	w := e.multipart(importBase, "file", data)
	var res map[string]string
	if json.Unmarshal(w.Body.Bytes(), &res); w.Code != http.StatusCreated || res["url"] == "" {
		e.t.Fatalf("Upload: %d %s", w.Code, w.Body)
	}
	base = res["url"]
	if w := e.req("GET", base, nil, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "Import starten") {
		e.t.Fatalf("Vorschau: %d %s", w.Code, w.Body)
	}
	if w := e.post(base + "/start"); w.Code != http.StatusSeeOther {
		e.t.Fatalf("Start: %d %s", w.Code, w.Body)
	}
	page := e.req("GET", base, nil, "").Body.String()
	if i := strings.Index(page, `data-images="`); i >= 0 {
		list := page[i+len(`data-images="`):]
		list = list[:strings.IndexByte(list, '"')]
		for _, seq := range strings.Split(list, ",") {
			if seq == "" {
				continue
			}
			if w := e.req("GET", base+"/image/"+seq, nil, ""); w.Code != 200 || !bytes.HasPrefix(w.Body.Bytes(), []byte{0xff, 0xd8}) {
				e.t.Fatalf("Original %s: %d", seq, w.Code)
			}
			if w := e.multipart(base+"/image/"+seq, "variant", jpegBytes); w.Code != http.StatusCreated {
				e.t.Fatalf("Bild %s: %d %s", seq, w.Code, w.Body)
			}
		}
	}
	for i := 0; i < 20; i++ {
		w := e.req("POST", base+"/step", nil, "", "HX-Request", "true")
		if w.Code != 200 {
			e.t.Fatalf("Schritt: %d %s", w.Code, w.Body)
		}
		if strings.Contains(w.Body.String(), `class="err"`) {
			e.t.Fatalf("Schritt mit Fehler: %s", w.Body)
		}
		if !strings.Contains(w.Body.String(), `hx-trigger="load`) {
			return base
		}
	}
	e.t.Fatal("Import endet nicht")
	return ""
}

func TestContentImportFlow(t *testing.T) {
	data, err := os.ReadFile(exampleZip)
	if err != nil {
		t.Fatal(err)
	}
	e := newImportEnv(t, true)
	if w := e.req("GET", "/admin/themes", nil, ""); !strings.Contains(w.Body.String(), `href="/admin/themes/import"`) {
		t.Error("Themes-Seite ohne Link zum Content-Import")
	}
	// Nur Admins
	if w := e.req("GET", importBase, nil, "", "X-Test-Role", core.RoleEditor); w.Code != http.StatusForbidden {
		t.Errorf("Redakteur: %d", w.Code)
	}
	// Ablehnung kommt als deutsche Meldung mit Dateiname
	bad := zipOf(t, edit(pkgFiles(t), "pages/kontakt.md", "<div>x</div>"))
	if w := e.multipart(importBase, "file", bad); w.Code != 400 || !strings.Contains(w.Body.String(), "pages/kontakt.md") {
		t.Errorf("ungültiges Paket: %d %s", w.Code, w.Body)
	}

	// Vorschau nennt die belegte Adresse
	w := e.multipart(importBase, "file", data)
	var res map[string]string
	json.Unmarshal(w.Body.Bytes(), &res)
	prev := e.req("GET", res["url"], nil, "").Body.String()
	for _, want := range []string{"/kontakt-2", "Kontakt &amp; Anfahrt", "/weine/sauvignon-blanc", "weingarten.jpg", "neue Nummer"} {
		if !strings.Contains(prev, want) {
			t.Errorf("Vorschau ohne %q", want)
		}
	}
	if len(e.site.pages) != 0 {
		t.Fatal("Vorschau hat Seiten angelegt")
	}
	if w := e.post(res["url"] + "/discard"); w.Code != http.StatusSeeOther {
		t.Fatalf("Verwerfen: %d", w.Code)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "content-import", strings.TrimPrefix(res["url"], importBase+"/"))); !os.IsNotExist(err) {
		t.Error("Bild-Originale nach dem Verwerfen noch da")
	}

	base := e.run(data)
	var order []string
	for _, p := range e.site.pages {
		order = append(order, p.Slug)
		if p.Note != "Importiert aus Weingut Muster 1.0.0" {
			t.Errorf("Vermerk %q", p.Note)
		}
	}
	if strings.Join(order, " ") != "start weine sauvignon-blanc welschriesling kontakt" {
		t.Errorf("Anlage-Reihenfolge %v", order)
	}
	start := e.site.pages[0]
	if strings.Contains(start.Body, "__import__") || !strings.Contains(start.Body, `"/media/abc-960.webp"`) || !strings.Contains(start.Body, `"variants"`) {
		t.Errorf("Bild nicht umgeschrieben: %s", start.Body)
	}
	if !start.Home || e.site.meta[1] == "" {
		t.Errorf("Startseite %v, SEO %q", start.Home, e.site.meta[1])
	}
	if e.site.pages[2].ParentID == 0 {
		t.Error("Unterseite ohne Elternseite angelegt")
	}
	if _, err := os.Stat(filepath.Join(e.dir, "content-import", strings.TrimPrefix(base, importBase+"/"))); !os.IsNotExist(err) {
		t.Error("Bild-Originale nach dem Import noch da")
	}
	done := e.req("GET", base, nil, "").Body.String()
	if !strings.Contains(done, "Import rückgängig machen") || !strings.Contains(done, "/admin/content/pages/1") {
		t.Errorf("Ergebnis: %s", done)
	}

	// Rückgängig: bearbeitete Seite und verwendetes Bild bleiben und werden genannt.
	e.site.edited[5] = true
	if w := e.post(base + "/undo"); w.Code != http.StatusSeeOther {
		t.Fatalf("Rückgängig: %d %s", w.Code, w.Body)
	}
	for id := int64(1); id <= 4; id++ {
		if !e.site.deleted[id] {
			t.Errorf("Seite %d nicht gelöscht", id)
		}
	}
	if e.site.deleted[5] {
		t.Error("bearbeitete Seite gelöscht")
	}
	after := e.req("GET", base, nil, "").Body.String()
	for _, want := range []string{"4 Seiten und Bilder gelöscht", "Seite „kontakt-2“ bleibt: seit dem Import bearbeitet", "Bild „weingarten“ bleibt: wird verwendet auf: Unsere Weine"} {
		if !strings.Contains(after, want) {
			t.Errorf("Ergebnis ohne %q", want)
		}
	}
	if w := e.post(base + "/undo"); w.Code != http.StatusConflict {
		t.Errorf("zweites Rückgängig: %d", w.Code)
	}
}

// Isolation: ohne Mediathek (mod_media) werden Bilder übersprungen, Bild-Blöcke entfallen.
func TestContentImportWithoutMedia(t *testing.T) {
	data, err := os.ReadFile(exampleZip)
	if err != nil {
		t.Fatal(err)
	}
	e := newImportEnv(t, false)
	w := e.multipart(importBase, "file", data)
	var res map[string]string
	json.Unmarshal(w.Body.Bytes(), &res)
	if prev := e.req("GET", res["url"], nil, "").Body.String(); !strings.Contains(prev, "keine Mediathek") {
		t.Error("Vorschau ohne Hinweis auf fehlende Mediathek")
	}
	e.post(res["url"] + "/discard")
	base := e.run(data)
	for _, p := range e.site.pages {
		if strings.Contains(p.Body, `"image"`) {
			t.Errorf("Bild-Block ohne Mediathek: %s", p.Body)
		}
	}
	if len(e.site.pages) != 5 {
		t.Errorf("%d Seiten", len(e.site.pages))
	}
	if after := e.req("GET", base, nil, "").Body.String(); !strings.Contains(after, "1 Bilder übersprungen") {
		t.Errorf("Ergebnis ohne Hinweis: %s", after)
	}
}
