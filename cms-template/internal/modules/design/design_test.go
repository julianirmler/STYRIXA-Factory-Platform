package design

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	iofs "io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// ---------- Prüfungen (tabellengetrieben) ----------

func validTokens() Tokens { return defaultTokens() }

func TestCheckTokens(t *testing.T) {
	fams := []string{"Inter"}
	for _, tc := range []struct {
		name string
		edit func(*Tokens)
		msg  string // "" = gültig
	}{
		{"Standard", func(*Tokens) {}, ""},
		{"Großbuchstaben", func(t *Tokens) { t.Colors["accent"] = "#B45309" }, ""},
		{"Farbe kurz", func(t *Tokens) { t.Colors["border"] = "#fff" }, "Rahmen: bitte eine Farbe"},
		{"Farbe mit CSS", func(t *Tokens) { t.Colors["accent"] = "red;}body{x" }, "Akzent: bitte eine Farbe"},
		{"Farbe fehlt", func(t *Tokens) { delete(t.Colors, "muted") }, "Gedämpfter Text"},
		{"Kontrast Primär zu schwach", func(t *Tokens) { t.Colors["primary"] = "#7aa2ff" }, "„Text auf Primärfarbe“ auf „Primärfarbe“"},
		{"Kontrast Text zu schwach", func(t *Tokens) { t.Colors["on-surface"] = "#999999" }, "„Text“ auf „Hintergrund“"},
		{"Kontrast gedämpft zu schwach", func(t *Tokens) { t.Colors["muted"] = "#aaaaaa" }, "„Gedämpfter Text“"},
		// #767676 auf Weiß = 4,54 : 1 (knapp gültig), #777777 = 4,478 : 1 (abgerundet angezeigt, nie aufgerundet).
		{"Grenzfall gültig", func(t *Tokens) { t.Colors["surface"] = "#ffffff"; t.Colors["muted"] = "#767676" }, ""},
		{"Grenzfall ungültig", func(t *Tokens) { t.Colors["surface"] = "#ffffff"; t.Colors["muted"] = "#777777" }, "4,47 : 1"},
		{"hochgeladene Schrift", func(t *Tokens) { t.Heading = "Inter" }, ""},
		{"unbekannte Schrift", func(t *Tokens) { t.Body = "Comic Sans" }, "Schrift für Fließtext"},
		{"Schrift mit Anführungszeichen", func(t *Tokens) { t.Heading = "Inter'" }, "Schrift für Überschriften"},
		{"Radius rem", func(t *Tokens) { t.Radius = "0.5rem" }, ""},
		{"Radius 0", func(t *Tokens) { t.Radius = "0px" }, ""},
		{"Radius zu groß", func(t *Tokens) { t.Radius = "65px" }, "Eckenradius: erlaubt"},
		{"Radius Einheit", func(t *Tokens) { t.Radius = "6em" }, "Eckenradius: bitte"},
		{"Radius negativ", func(t *Tokens) { t.Radius = "-1px" }, "Eckenradius: bitte"},
		{"Radius calc", func(t *Tokens) { t.Radius = "calc(1px)" }, "Eckenradius: bitte"},
		{"Abstand zu klein", func(t *Tokens) { t.Space = "0.1rem" }, "Abstand: erlaubt"},
		{"Container zu schmal", func(t *Tokens) { t.Container = "10rem" }, "Containerbreite: erlaubt"},
		{"Container max", func(t *Tokens) { t.Container = "120rem" }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tok := validTokens()
			tok.Colors = map[string]string{}
			for k, v := range defaultTokens().Colors {
				tok.Colors[k] = v
			}
			tc.edit(&tok)
			_, err := checkTokens(tok, fams, themeCtx{})
			if tc.msg == "" && err != nil {
				t.Fatalf("unerwarteter Fehler: %v", err)
			}
			if tc.msg != "" && (err == nil || !strings.Contains(err.Error(), tc.msg)) {
				t.Fatalf("Fehler %v, erwartet %q", err, tc.msg)
			}
		})
	}
}

func TestContrast(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want float64
	}{{"#000000", "#ffffff", 21}, {"#ffffff", "#ffffff", 1}, {"#767676", "#ffffff", 4.54}} {
		if got := contrast(tc.a, tc.b); got < tc.want-0.01 || got > tc.want+0.01 {
			t.Errorf("contrast(%s, %s) = %.3f, erwartet %.2f", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestCheckFontMeta(t *testing.T) {
	for _, tc := range []struct {
		family, weight, style string
		ok                    bool
	}{
		{"Inter", "", "", true},
		{"  Source   Sans 3 ", "100 900", "italic", true},
		{"Inter", "450", "normal", false},
		{"Inter", "900 100", "normal", false},
		{"Inter", "400", "oblique", false},
		{"Ünter", "400", "normal", false},
		{"In'ter", "400", "normal", false},
		{"In</style>", "400", "normal", false},
		{"system-sans", "400", "normal", false},
		{strings.Repeat("a", 41), "400", "normal", false},
	} {
		_, _, _, err := checkFontMeta(tc.family, tc.weight, tc.style)
		if (err == nil) != tc.ok {
			t.Errorf("%q %q %q: %v", tc.family, tc.weight, tc.style, err)
		}
	}
}

func TestCheckLegal(t *testing.T) {
	ok, err := checkLegal("Impressum | /impressum\r\n\n  Datenschutz  |  /datenschutz \nAGB | https://example.at/agb")
	if err != nil || len(ok) != 3 || ok[1] != (legalLink{"Datenschutz", "/datenschutz"}) {
		t.Fatalf("%+v %v", ok, err)
	}
	for _, in := range []string{
		"Impressum", "| /x", "X | javascript:alert(1)", "X | //evil.example", "X | http://example.at",
		"X | /a b", "X | https://user@example.at", `X | /"onmouseover`, "X | /\\evil",
		"X | " + "/" + strings.Repeat("a", 300), strings.Repeat("T", 61) + " | /x",
		strings.Repeat("A | /a\n", 11),
	} {
		if _, err := checkLegal(in); err == nil {
			t.Errorf("%q ohne Fehler", in)
		}
	}
	if got := parseLegal(`[{"title":"A","url":"javascript:x"},{"title":"B","url":"/b"}]`); len(got) != 1 || got[0].URL != "/b" {
		t.Errorf("parseLegal prüft nicht erneut: %+v", got)
	}
}

// ---------- Handler ----------

type env struct {
	t   *testing.T
	db  *sql.DB
	h   http.Handler
	m   *module
	set core.Settings
	dir string
}

// page ist eine neutrale Seitenquelle (statt Content).
type page struct{}

func (page) ID() string                      { return "page" }
func (page) Requires() []string              { return nil }
func (page) Migrations() iofs.FS             { return nil }
func (page) Mount(*http.ServeMux, core.Deps) {}
func (page) AdminNav() []core.NavItem        { return nil }
func (page) Menu(context.Context) ([]core.MenuItem, error) {
	return []core.MenuItem{{Title: "Kontakt", URL: "/kontakt"}}, nil
}
func (page) PublicPage(_ context.Context, path string) (core.PublicPage, bool, error) {
	if path != "kontakt" {
		return core.PublicPage{}, false, nil
	}
	return core.PublicPage{View: core.PublicView{Title: "Kontakt", Body: `<p class="stx-paragraph">Hallo</p>`, Path: "/kontakt"}}, true, nil
}

func newEnv(t *testing.T, extra ...core.Module) *env {
	t.Helper()
	dir := t.TempDir()
	db, err := core.OpenDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	m := &module{}
	mods := append([]core.Module{m, page{}}, extra...)
	ctx := context.Background()
	if err := core.Migrate(ctx, db, mods); err != nil {
		t.Fatal(err)
	}
	set := core.SettingsStore{DB: db}
	_ = set.Set(ctx, core.KeySiteTitle, "Tischlerei Holz")
	if _, err := db.Exec(`INSERT INTO core_users (email, password_hash, role) VALUES ('a@example.at', 'x', 'admin'), ('e@example.at', 'x', 'editor')`); err != nil {
		t.Fatal(err)
	}
	admin, err := core.NewAdmin(db, set, mods)
	if err != nil {
		t.Fatal(err)
	}
	public, err := core.NewPublic(set, mods)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	admin.Mount(mux)
	public.Mount(mux)
	m.Mount(mux, core.Deps{DB: db, Settings: set, Admin: admin, Public: public, DataDir: dir, Modules: mods})
	e := &env{t: t, db: db, m: m, set: set, dir: filepath.Join(dir, "design")}
	e.h = core.SecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/admin") {
			role := r.Header.Get("X-Test-Role")
			if role == "" {
				role = core.RoleAdmin
			}
			r = r.WithContext(core.WithUser(r.Context(), 1, role))
		}
		mux.ServeHTTP(w, r)
	}))
	return e
}

func (e *env) do(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e *env) get(path string) *httptest.ResponseRecorder {
	return e.do(httptest.NewRequest("GET", path, nil))
}

func (e *env) form(path string, kv ...string) *httptest.ResponseRecorder {
	v := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	r := httptest.NewRequest("POST", path, strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return e.do(r)
}

func (e *env) upload(path string, file []byte, fields ...string) *httptest.ResponseRecorder {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for i := 0; i+1 < len(fields); i += 2 {
		mw.WriteField(fields[i], fields[i+1])
	}
	if file != nil {
		fw, _ := mw.CreateFormFile("file", "../../etc/passwd")
		fw.Write(file)
	}
	mw.Close()
	r := httptest.NewRequest("POST", path, &b)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	return e.do(r)
}

func woff2(n int) []byte { return append([]byte("wOF2"), bytes.Repeat([]byte{0}, n-4)...) }

func pngFile(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.NRGBA{200, 0, 0, 128})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

var keyInURL = regexp.MustCompile(`/design/(?:fonts|logo)/([a-z2-7]{26})\.(?:woff2|png)`)

func TestTokensInHead(t *testing.T) {
	e := newEnv(t)
	// Standard ohne Einstellungen
	body := e.get("/kontakt").Body.String()
	for _, want := range []string{
		"--stx-color-primary:#1d4ed8;", "--stx-font-body:system-ui", "--stx-container:72rem;", "--stx-header-direction:column;",
		`<html lang="de-AT">`, `<a href="/kontakt" aria-current="page">Kontakt</a>`, `<p class="stx-paragraph">Hallo</p>`,
		"Zum Inhalt springen", "/design/static/base.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("fehlt %q in\n%s", want, body)
		}
	}

	// Schrift hochladen, Tokens und Vorlage speichern
	w := e.upload("/admin/design/fonts", woff2(100), "family", "Source Sans 3", "weight", "200 900")
	if w.Code != 201 {
		t.Fatalf("Upload %d %s", w.Code, w.Body)
	}
	kv := []string{"heading", "Source Sans 3", "body", "system-serif", "radius", "0.5rem", "space", "1.25rem", "container", "80rem"}
	for k, v := range defaultTokens().Colors {
		kv = append(kv, "color-"+k, v)
	}
	kv = append(kv, "color-primary", "#5B1A2E")
	if w := e.form("/admin/design/tokens", kv...); w.Code != 303 {
		t.Fatalf("Tokens %d %s", w.Code, w.Body)
	}
	if w := e.form("/admin/design/template", "template", "breit"); w.Code != 303 {
		t.Fatalf("Vorlage %d", w.Code)
	}
	body = e.get("/kontakt").Body.String()
	key := keyInURL.FindStringSubmatch(body)
	if key == nil {
		t.Fatalf("keine Schrift-URL im Head:\n%s", body)
	}
	for _, want := range []string{
		"--stx-color-primary:#5b1a2e;", "--stx-font-heading:'Source Sans 3', system-ui", "--stx-font-body:Iowan Old Style",
		"--stx-radius:0.5rem;", "--stx-container:80rem;", "--stx-header-direction:row;",
		"@font-face{font-family:'Source Sans 3';src:url(/design/fonts/" + key[1] + ".woff2) format('woff2');font-weight:200 900;font-style:normal;font-display:swap}",
		`<link rel="preload" href="/design/fonts/` + key[1] + `.woff2" as="font" type="font/woff2" crossorigin>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("fehlt %q in\n%s", want, body)
		}
	}
	// Abnahme: Fonts nur vom eigenen Server – keine fremde URL im Head.
	head := body[:strings.Index(body, "</head>")]
	if regexp.MustCompile(`(?i)https?://|//[a-z]`).MatchString(strings.ReplaceAll(head, "//www.w3.org", "")) {
		t.Errorf("fremde URL im Head:\n%s", head)
	}

	// Zu schwacher Kontrast → 400, gespeicherte Werte bleiben.
	kv = append(kv, "color-on-primary", "#6b2a3e")
	w = e.form("/admin/design/tokens", kv...)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "Kontrast zu gering") || !strings.Contains(w.Body.String(), `value="#6b2a3e"`) {
		t.Errorf("schwacher Kontrast: %d\n%s", w.Code, w.Body)
	}
	if b := e.get("/kontakt").Body.String(); !strings.Contains(b, "--stx-color-on-primary:#ffffff;") {
		t.Error("ungültige Tokens wurden übernommen")
	}

	// Verwendete Schrift lässt sich nicht löschen.
	var id string
	e.db.QueryRow(`SELECT id FROM design_fonts`).Scan(&id)
	if w := e.form("/admin/design/fonts/" + id + "/delete"); w.Code != 400 || !strings.Contains(w.Body.String(), "ist als Schrift ausgewählt") {
		t.Errorf("Löschen verwendeter Schrift: %d", w.Code)
	}

	// Ungültiger Wert direkt in der DB → Standard statt ungeprüftem CSS.
	_ = e.set.Set(context.Background(), keyTokens, `{"color":{"primary":"red}</style><script>"}}`)
	if b := e.get("/kontakt").Body.String(); strings.Contains(b, "<script>") || !strings.Contains(b, "--stx-color-primary:#1d4ed8;") {
		t.Errorf("ungeprüfter Wert im Head:\n%s", b)
	}
}

func TestFontUploadAndServe(t *testing.T) {
	e := newEnv(t)
	for _, tc := range []struct {
		name   string
		file   []byte
		fields []string
		msg    string
	}{
		{"keine Datei", nil, []string{"family", "Inter"}, "Bitte eine Datei auswählen"},
		{"WOFF1", append([]byte("wOFF"), make([]byte, 60)...), []string{"family", "Inter"}, "Nur WOFF2"},
		{"TTF", append([]byte{0, 1, 0, 0}, make([]byte, 60)...), []string{"family", "Inter"}, "Nur WOFF2"},
		{"zu klein", []byte("wOF2"), []string{"family", "Inter"}, "Nur WOFF2"},
		{"zu groß", woff2(maxFontBytes + 1), []string{"family", "Inter"}, "zu groß"},
		{"Name ungültig", woff2(64), []string{"family", "<b>"}, "Name der Schrift"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := e.upload("/admin/design/fonts", tc.file, tc.fields...)
			if w.Code != 400 || !strings.Contains(w.Body.String(), tc.msg) {
				t.Errorf("%d %s", w.Code, w.Body)
			}
		})
	}
	w := e.upload("/admin/design/fonts", woff2(64), "family", "Inter")
	var res struct{ URL string }
	json.Unmarshal(w.Body.Bytes(), &res)
	if w.Code != 201 || !keyInURL.MatchString(res.URL) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	// Zufallsname, nicht der Name aus dem Browser („../../etc/passwd“).
	files, _ := os.ReadDir(filepath.Join(e.dir, "fonts"))
	if len(files) != 1 || !fontRE.MatchString(files[0].Name()) {
		t.Fatalf("Dateien: %v", files)
	}
	if st, _ := os.Stat(filepath.Join(e.dir, "fonts", files[0].Name())); st.Mode().Perm() != 0o600 {
		t.Errorf("Rechte %v", st.Mode().Perm())
	}
	got := e.get(res.URL)
	h := got.Header()
	if got.Code != 200 || h.Get("Content-Type") != "font/woff2" || h.Get("X-Content-Type-Options") != "nosniff" ||
		h.Get("Content-Security-Policy") != "default-src 'none'; sandbox" || !strings.Contains(h.Get("Cache-Control"), "immutable") {
		t.Errorf("%d %v", got.Code, h)
	}
	for _, p := range []string{"/design/fonts/" + strings.Repeat("a", 26) + ".woff2", "/design/fonts/x.woff2", "/design/fonts/..%2Fdesign.db"} {
		if w := e.get(p); w.Code != 404 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	// Löschen (nicht verwendet) entfernt Zeile und Datei.
	if w := e.form("/admin/design/fonts/1/delete"); w.Code != 303 {
		t.Fatalf("Löschen %d %s", w.Code, w.Body)
	}
	if files, _ := os.ReadDir(filepath.Join(e.dir, "fonts")); len(files) != 0 {
		t.Errorf("Datei bleibt: %v", files)
	}
	if w := e.get(res.URL); w.Code != 404 {
		t.Errorf("gelöschte Schrift: %d", w.Code)
	}
}

func TestLogo(t *testing.T) {
	e := newEnv(t)
	for _, tc := range []struct {
		name string
		file []byte
		msg  string
	}{
		{"SVG", []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`), "Nur PNG"},
		{"JPEG", []byte{0xff, 0xd8, 0xff, 0xe0, 0, 0}, "Nur PNG"},
		{"PNG kaputt", []byte("\x89PNG\r\n\x1a\nkaputt"), "beschädigt"},
		{"zu breit", pngFile(t, maxLogoSide+1, 1), "höchstens 2048"},
		{"zu groß", append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, maxLogoBytes)...), "zu groß"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if w := e.upload("/admin/design/logo", tc.file); w.Code != 400 || !strings.Contains(w.Body.String(), tc.msg) {
				t.Errorf("%d %s", w.Code, w.Body)
			}
		})
	}
	first := e.upload("/admin/design/logo", pngFile(t, 400, 160))
	if first.Code != 201 {
		t.Fatalf("%d %s", first.Code, first.Body)
	}
	body := e.get("/kontakt").Body.String()
	m := regexp.MustCompile(`<img src="(/design/logo/[a-z2-7]{26}\.png)" width="400" height="160" alt="Tischlerei Holz">`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("Logo fehlt:\n%s", body)
	}
	if w := e.get(m[1]); w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("Content-Security-Policy") != "default-src 'none'; sandbox" {
		t.Errorf("%d %v", w.Code, w.Header())
	}
	// Neues Logo ersetzt das alte: alte Datei weg, alte URL 404.
	if w := e.upload("/admin/design/logo", pngFile(t, 10, 10)); w.Code != 201 {
		t.Fatal(w.Code)
	}
	if w := e.get(m[1]); w.Code != 404 {
		t.Errorf("altes Logo: %d", w.Code)
	}
	if files, _ := os.ReadDir(filepath.Join(e.dir, "logo")); len(files) != 1 {
		t.Errorf("Dateien: %v", files)
	}
	if w := e.form("/admin/design/logo/delete"); w.Code != 303 {
		t.Fatal(w.Code)
	}
	if files, _ := os.ReadDir(filepath.Join(e.dir, "logo")); len(files) != 0 {
		t.Errorf("Logo bleibt: %v", files)
	}
	if b := e.get("/kontakt").Body.String(); strings.Contains(b, "/design/logo/") || !strings.Contains(b, `class="stx-brand" href="/">Tischlerei Holz</a>`) {
		t.Errorf("ohne Logo:\n%s", b)
	}
}

func TestLegalLinksAndAdmin(t *testing.T) {
	e := newEnv(t)
	if w := e.form("/admin/design/legal", "legal", "Impressum | /impressum\nX | javascript:alert(1)"); w.Code != 400 || !strings.Contains(w.Body.String(), "Zeile 2") {
		t.Errorf("%d", w.Code)
	}
	if w := e.form("/admin/design/legal", "legal", "Impressum | /impressum\nDatenschutz | /datenschutz"); w.Code != 303 {
		t.Fatal(w.Code)
	}
	// Das Impressum steht seit 5.1 im Pflicht-Hook stx:foot – die Liste lässt es weg (sonst doppelt).
	if b := e.get("/kontakt").Body.String(); !strings.Contains(b, `<ul><li><a href="/datenschutz">Datenschutz</a></li></ul>`) ||
		strings.Count(b, `href="/impressum"`) != 1 {
		t.Errorf("Footer:\n%s", b)
	}
	if w := e.form("/admin/design/template", "template", "bunt"); w.Code != 400 {
		t.Errorf("unbekannte Vorlage: %d", w.Code)
	}
	w := e.get("/admin/design")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `data-styrixa-template="design-home"`) || !strings.Contains(w.Body.String(), "Impressum | /impressum") {
		t.Errorf("Admin %d", w.Code)
	}
	r := httptest.NewRequest("GET", "/admin/design", nil)
	r.Header.Set("X-Test-Role", core.RoleEditor)
	if w := e.do(r); w.Code != 403 {
		t.Errorf("Redakteur: %d", w.Code)
	}
}

func TestStaticAsset(t *testing.T) {
	e := newEnv(t)
	u, err := e.m.ThemeAsset("css/base.css")
	if err != nil || !regexp.MustCompile(`^/design/static/base\.[0-9a-f]{12}\.css$`).MatchString(u) {
		t.Fatalf("%q %v", u, err)
	}
	w := e.get(u)
	if w.Code != 200 || w.Header().Get("Content-Type") != "text/css; charset=utf-8" || !strings.Contains(w.Body.String(), ".stx-faq") {
		t.Errorf("%d %v", w.Code, w.Header())
	}
	if _, err := e.m.ThemeAsset("../module.go"); err == nil {
		t.Error("unbekannte Datei ohne Fehler")
	}
	for _, p := range []string{"/design/static/base.css", "/design/static/base.000000000000.css"} {
		if w := e.get(p); w.Code != 404 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}

// fakeThemes ist ein hochgeladenes Theme (core.ThemeSource, Session 4.6).
type fakeThemes struct{ at *core.ActiveTheme }

func (*fakeThemes) ID() string                      { return "themes" }
func (*fakeThemes) Requires() []string              { return nil }
func (*fakeThemes) Migrations() iofs.FS             { return nil }
func (*fakeThemes) Mount(*http.ServeMux, core.Deps) {}
func (*fakeThemes) AdminNav() []core.NavItem        { return nil }
func (f *fakeThemes) ActiveTheme(context.Context) (core.ActiveTheme, bool, error) {
	if f.at == nil {
		return core.ActiveTheme{}, false, nil
	}
	return *f.at, true, nil
}

// Tokens je Theme (Entscheidung 02.12.2026): theme.json ist Standard, eigene
// Werte gelten je Theme, Zurücksetzen bringt den Theme-Standard zurück.
func TestTokensPerTheme(t *testing.T) {
	ft := &fakeThemes{}
	e := newEnv(t, ft)
	// Alter Einzelwert (vor 4.6) gilt für die Vorlage.
	old := defaultTokens()
	old.Colors["primary"] = "#123456"
	b, _ := json.Marshal(old)
	_ = e.set.Set(context.Background(), keyTokens, string(b))
	if body := e.get("/kontakt").Body.String(); !strings.Contains(body, "--stx-color-primary:#123456;") {
		t.Fatalf("alter Wert nicht übernommen:\n%s", body)
	}

	weingut := &core.ActiveTheme{Key: "w@1", ID: "weingut", Name: "Weingut", Tokens: &core.ThemeTokens{
		Colors: map[string]string{"primary": "#5b1a2e", "on-primary": "#ffffff", "surface": "#fbf8f3", "on-surface": "#1f1a17",
			"muted": "#6b625c", "border": "#e4dcd2", "accent": "#b08d57"},
		FontHeading: "'Cormorant', Georgia, serif", Container: "64rem"}}
	ft.at = weingut
	body := e.get("/kontakt").Body.String()
	for _, want := range []string{"--stx-color-primary:#5b1a2e;", "--stx-font-heading:'Cormorant', Georgia, serif;", "--stx-font-body:system-ui", "--stx-container:64rem;"} {
		if !strings.Contains(body, want) {
			t.Errorf("Theme-Standard ohne %q:\n%s", want, body)
		}
	}
	admin := e.get("/admin/design").Body.String()
	if !strings.Contains(admin, "Theme <strong>Weingut</strong>") || !strings.Contains(admin, `<option value="theme" selected>Schrift des Themes`) ||
		strings.Contains(admin, "Auf Theme-Standard zurücksetzen") {
		t.Errorf("Admin mit Theme:\n%s", admin)
	}

	// Eigene Werte für dieses Theme speichern.
	kv := []string{"heading", "theme", "body", "system-serif", "radius", "0px", "space", "1rem", "container", "64rem"}
	for k, v := range weingut.Tokens.Colors {
		kv = append(kv, "color-"+k, v)
	}
	kv = append(kv, "color-accent", "#0a7d4b")
	if w := e.form("/admin/design/tokens", kv...); w.Code != 303 {
		t.Fatalf("Speichern: %d %s", w.Code, w.Body)
	}
	body = e.get("/kontakt").Body.String()
	if !strings.Contains(body, "--stx-color-accent:#0a7d4b;") || !strings.Contains(body, "--stx-font-heading:'Cormorant'") || !strings.Contains(body, "--stx-font-body:Iowan") {
		t.Errorf("eigene Werte fehlen:\n%s", body)
	}

	// Anderes Theme (ohne Tokens) und Vorlage behalten ihre Werte.
	ft.at = &core.ActiveTheme{Key: "x@1", ID: "anderes", Name: "Anderes"}
	if body := e.get("/kontakt").Body.String(); !strings.Contains(body, "--stx-color-primary:#1d4ed8;") || strings.Contains(body, "#0a7d4b") {
		t.Errorf("anderes Theme:\n%s", body)
	}
	ft.at = nil
	if body := e.get("/kontakt").Body.String(); !strings.Contains(body, "--stx-color-primary:#123456;") {
		t.Errorf("Vorlage verloren:\n%s", body)
	}

	// Zurück zum Weingut (Rollback): eigene Werte wieder da; Zurücksetzen → theme.json.
	ft.at = weingut
	if body := e.get("/kontakt").Body.String(); !strings.Contains(body, "--stx-color-accent:#0a7d4b;") {
		t.Errorf("Werte nach Rollback verloren")
	}
	if !strings.Contains(e.get("/admin/design").Body.String(), "Auf Theme-Standard zurücksetzen") {
		t.Error("Zurücksetzen fehlt")
	}
	if w := e.form("/admin/design/tokens/reset"); w.Code != 303 {
		t.Fatalf("Zurücksetzen: %d", w.Code)
	}
	if body := e.get("/kontakt").Body.String(); !strings.Contains(body, "--stx-color-accent:#b08d57;") {
		t.Errorf("Theme-Standard nach Zurücksetzen fehlt:\n%s", body)
	}
	ft.at = nil
	if body := e.get("/kontakt").Body.String(); !strings.Contains(body, "--stx-color-primary:#123456;") {
		t.Error("Zurücksetzen hat die Vorlage gelöscht")
	}

	// „theme“ ohne Theme-Schrift → abgelehnt; ungültiger Stapel → Systemschrift.
	kv[1] = "theme"
	if w := e.form("/admin/design/tokens", kv...); w.Code != 400 {
		t.Errorf("Theme-Schrift ohne Theme: %d", w.Code)
	}
	ft.at = &core.ActiveTheme{Key: "y@1", ID: "boese", Tokens: &core.ThemeTokens{FontBody: "x;}</style><script>"}}
	if body := e.get("/kontakt").Body.String(); strings.Contains(body, "<script>") || !strings.Contains(body, "--stx-font-body:system-ui") {
		t.Errorf("ungeprüfter Stapel:\n%s", body)
	}
}
