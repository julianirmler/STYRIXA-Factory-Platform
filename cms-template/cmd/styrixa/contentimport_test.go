//go:build mod_themes

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Abnahme T.1: Das Beispielpaket (Markdown + Editor-JSON) wird mit den echten
// Modulen importiert. Danach sind alle Seiten Entwürfe; nach dem
// Veröffentlichen steht das Menü in der Reihenfolge des Pakets. Mit mod_media
// laufen die Bilder durch die Mediathek, ohne werden sie übersprungen.
func TestContentImportExamplePackage(t *testing.T) {
	data, err := os.ReadFile("../../../docs/kunden/beispiele/inhaltspaket-beispiel.zip")
	if err != nil {
		t.Fatal(err)
	}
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
	settings := core.SettingsStore{DB: db}
	_ = settings.Set(ctx, core.KeyInstalledAt, time.Now().UTC().Format(time.RFC3339))
	if _, err := db.Exec(`INSERT INTO core_users (email, password_hash, role) VALUES ('a@example.at', 'x', 'admin')`); err != nil {
		t.Fatal(err)
	}
	admin, err := core.NewAdmin(db, settings, mods)
	if err != nil {
		t.Fatal(err)
	}
	public, err := core.NewPublic(settings, mods)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	admin.Mount(mux)
	public.Mount(mux)
	deps := core.Deps{DB: db, Settings: settings, Admin: admin, Public: public, Site: public, DataDir: dataDir, Modules: mods}
	for _, m := range mods {
		m.Mount(mux, deps)
	}
	h := core.SecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(core.WithUser(r.Context(), 1, core.RoleAdmin)))
	}))
	do := func(method, path, ctype string, body *bytes.Buffer) *httptest.ResponseRecorder {
		if body == nil {
			body = &bytes.Buffer{}
		}
		r := httptest.NewRequest(method, path, body)
		if ctype != "" {
			r.Header.Set("Content-Type", ctype)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	parts := func(field string, files ...[]byte) (*bytes.Buffer, string) {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		for i, f := range files {
			fw, _ := mw.CreateFormFile(field, fmt.Sprintf("%d.jpg", i))
			fw.Write(f)
		}
		mw.Close()
		return &b, mw.FormDataContentType()
	}
	form := func(path string) *httptest.ResponseRecorder {
		return do("POST", path, "application/x-www-form-urlencoded", bytes.NewBufferString(url.Values{"x": {"1"}}.Encode()))
	}

	// Eine bestehende Seite „kontakt“: der Import bekommt kontakt-2.
	if w := do("POST", "/admin/content/pages", "application/x-www-form-urlencoded", bytes.NewBufferString("title=Kontakt&parent_id=0")); w.Code != http.StatusSeeOther {
		t.Fatalf("Seite anlegen: %d %s", w.Code, w.Body)
	}

	body, ctype := parts("file", data)
	w := do("POST", "/admin/themes/import", ctype, body)
	var res map[string]string
	if json.Unmarshal(w.Body.Bytes(), &res); w.Code != http.StatusCreated {
		t.Fatalf("Upload: %d %s", w.Code, w.Body)
	}
	base := res["url"]
	if w := form(base + "/start"); w.Code != http.StatusSeeOther {
		t.Fatalf("Start: %d %s", w.Code, w.Body)
	}
	page := do("GET", base, "", nil).Body.String()
	if m := regexp.MustCompile(`data-images="([0-9,]*)"`).FindStringSubmatch(page); m != nil && m[1] != "" {
		if !core.Has("media") {
			t.Fatal("Bilder ohne Mediathek angeboten")
		}
		for _, seq := range strings.Split(m[1], ",") {
			orig := do("GET", base+"/image/"+seq, "", nil)
			b, ct := parts("variant", browserVariants(t, orig.Body.Bytes())...)
			if w := do("POST", base+"/image/"+seq, ct, b); w.Code != http.StatusCreated {
				t.Fatalf("Bild %s: %d %s", seq, w.Code, w.Body)
			}
		}
	}
	for i := 0; ; i++ {
		w := do("POST", base+"/step", "", nil)
		if w.Code != 200 || strings.Contains(w.Body.String(), `class="err"`) {
			t.Fatalf("Schritt: %d %s", w.Code, w.Body)
		}
		if !strings.Contains(w.Body.String(), `hx-trigger="load`) {
			break
		}
		if i > 20 {
			t.Fatal("Import endet nicht")
		}
	}

	type row struct {
		id             int64
		path, status   string
		imported, home bool
	}
	rows, err := db.Query(`SELECT id, path, status, imported, is_home FROM content_pages ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var pages []row
	for rows.Next() {
		var r row
		rows.Scan(&r.id, &r.path, &r.status, &r.imported, &r.home)
		pages = append(pages, r)
	}
	rows.Close()
	var paths []string
	for _, p := range pages[1:] {
		paths = append(paths, p.path)
		if p.status != "draft" || !p.imported {
			t.Errorf("%s: Status %s, Import %v", p.path, p.status, p.imported)
		}
	}
	if want := "start weine weine/sauvignon-blanc weine/welschriesling kontakt-2"; strings.Join(paths, " ") != want {
		t.Fatalf("Seiten %v, erwartet %s", paths, want)
	}
	if !pages[1].home {
		t.Error("Startseite aus dem Paket nicht gesetzt")
	}
	var bodyStart string
	db.QueryRow(`SELECT body FROM content_revisions WHERE page_id = ?`, pages[1].id).Scan(&bodyStart)
	if core.Has("media") != strings.Contains(bodyStart, `"/media/`) || strings.Contains(bodyStart, "__import__") {
		t.Errorf("Bild im Body (Mediathek %v): %s", core.Has("media"), bodyStart)
	}

	// Veröffentlichen → Menü in Paket-Reihenfolge (Startseite nicht im Menü).
	for _, p := range pages[1:] {
		if w := form(fmt.Sprintf("/admin/content/pages/%d/publish", p.id)); w.Code != http.StatusSeeOther {
			t.Fatalf("Veröffentlichen %s: %d", p.path, w.Code)
		}
	}
	var menu []core.MenuItem
	for _, m := range mods {
		if ms, ok := m.(core.MenuSource); ok {
			if menu, err = ms.Menu(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := []core.MenuItem{
		{Title: "Unsere Weine", URL: "/weine", Children: []core.MenuItem{
			{Title: "Sauvignon Blanc", URL: "/weine/sauvignon-blanc"}, {Title: "Welschriesling", URL: "/weine/welschriesling"}}},
		{Title: "Kontakt & Anfahrt", URL: "/kontakt-2"},
	}
	if !reflect.DeepEqual(menu, want) {
		t.Errorf("Menü\n got:  %+v\n want: %+v", menu, want)
	}
	if r := do("GET", "/", "", nil); r.Code != 200 || !strings.Contains(r.Body.String(), "Wein mit Herkunft") {
		t.Errorf("Startseite: %d", r.Code)
	}
}

// browserVariants macht, was media-upload.js im Browser tut: Breiten 480/960/1920
// bis zur Originalbreite, gleiches Seitenverhältnis (hier JPEG statt WebP).
func browserVariants(t *testing.T, orig []byte) [][]byte {
	t.Helper()
	src, err := jpeg.Decode(bytes.NewReader(orig))
	if err != nil {
		t.Fatal(err)
	}
	b := src.Bounds()
	var out [][]byte
	for _, w := range []int{480, 960, 1920} {
		if w > b.Dx() {
			break
		}
		h := (b.Dy()*w + b.Dx()/2) / b.Dx()
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(x, y, src.At(b.Min.X+x*b.Dx()/w, b.Min.Y+y*b.Dy()/h))
			}
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 80}); err != nil {
			t.Fatal(err)
		}
		out = append(out, buf.Bytes())
	}
	return out
}
