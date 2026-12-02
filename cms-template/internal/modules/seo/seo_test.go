package seo

import (
	"context"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// ---------- Eingabeprüfung ----------

func TestCheckVerification(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{"abcDEF123_-xyz", "abcDEF123_-xyz", true},
		{"  abcDEF123_-xyz \n", "abcDEF123_-xyz", true},
		{"", "", true},
		{strings.Repeat("a", 10), strings.Repeat("a", 10), true},
		{strings.Repeat("a", 100), strings.Repeat("a", 100), true},
		{strings.Repeat("a", 9), "", false},
		{strings.Repeat("a", 101), "", false},
		{`<meta name="google-site-verification" content="abcdefghijk">`, "", false},
		{`abcdefghij"klm`, "", false},
		{`abcdefghij'klm`, "", false},
		{"abcdefghij<script>", "", false},
		{"abcdefghij klmno", "", false},
		{"abcdefghij\nklmno", "", false},
		{"abcdefghijklmnöp", "", false},
	} {
		got, err := checkVerification(tc.in)
		if got != tc.want || (err == nil) != tc.ok {
			t.Errorf("checkVerification(%q) = %q, %v", tc.in, got, err)
		}
	}
}

func TestCheckMeta(t *testing.T) {
	m, err := checkMeta(pageMeta{Title: "  Tischler \n Graz ", Description: "a\tb"})
	if err != nil || m.Title != "Tischler Graz" || m.Description != "a b" {
		t.Errorf("Leerraum: %+v %v", m, err)
	}
	for _, tc := range []struct {
		m  pageMeta
		ok bool
	}{
		{pageMeta{Title: strings.Repeat("ä", 70), Description: strings.Repeat("ö", 160)}, true},
		{pageMeta{Title: strings.Repeat("ä", 71)}, false},
		{pageMeta{Description: strings.Repeat("ö", 161)}, false},
		{pageMeta{Title: "a\x00b"}, false},
	} {
		if _, err := checkMeta(tc.m); (err == nil) != tc.ok {
			t.Errorf("checkMeta(%+v): %v", tc.m, err)
		}
	}
}

func TestCheckRobots(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{"", "", true},
		{"  \r\n ", "", true},
		{"User-agent: GPTBot\r\nDisallow: /\r\n", "User-agent: GPTBot\nDisallow: /", true},
		{"disallow: /intern/*.pdf$", "disallow: /intern/*.pdf$", true},
		{"Disallow:", "Disallow:", true},
		{"# Kommentar für alle\n\nCrawl-delay: 10", "# Kommentar für alle\n\nCrawl-delay: 10", true},
		{"Sitemap: https://example.at/s.xml", "Sitemap: https://example.at/s.xml", true},
		{"Sitemap: http://example.at/s.xml", "", false},
		{"Disallow: intern", "", false},
		{"Disallow: /mit leer", "", false},
		{"Crawl-delay: bald", "", false},
		{"User-agent: <b>", "", false},
		{"User-agent:", "", false},
		{"Unbekannt: x", "", false},
		{"irgendwas", "", false},
		{"# a\x00", "", false},
		{"Allow: /a\rDisallow: /", "", false},
		{strings.Repeat("#\n", 101) + "#", "", false},
		{"#" + strings.Repeat("a", 4096), "", false},
	} {
		got, err := checkRobots(tc.in)
		if got != tc.want || (err == nil) != tc.ok {
			t.Errorf("checkRobots(%q) = %q, %v", tc.in, got, err)
		}
	}
	if !robotsBlocksAll("Disallow: /") || robotsBlocksAll("Disallow: /x\nAllow: /") {
		t.Error("robotsBlocksAll")
	}
}

func TestCheckFrom(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{"/alt", "/alt", true},
		{" /alt/ ", "/alt", true},
		{"/alt.php", "/alt.php", true},
		{"/caf%C3%A9", "/café", true},
		{"/mit%20leer", "/mit leer", true},
		{"alt", "", false},
		{"", "", false},
		{"/", "", false},
		{"//evil.example", "", false},
		{"https://example.at/alt", "", false},
		{"/a?b=1", "", false},
		{"/a#b", "", false},
		{"/a/../b", "", false},
		{"/a//b", "", false},
		{"/%2e%2e/b", "", false},
		{`/a\b`, "", false},
		{"/a%5Cb", "", false},
		{"/a%0d%0ab", "", false},
		{"/a b", "", false},
		{"/%zz", "", false},
		{"/%ff", "", false},
		{"/" + strings.Repeat("a", 255), "", false},
	} {
		got, err := checkFrom(tc.in)
		if got != tc.want || (err == nil) != tc.ok {
			t.Errorf("checkFrom(%q) = %q, %v", tc.in, got, err)
		}
	}
}

func TestCheckTo(t *testing.T) {
	for _, tc := range []struct {
		in, to, own string
		ok          bool
	}{
		{"/neu", "/neu", "/neu", true},
		{"/neu/?a=1#b", "/neu/?a=1#b", "/neu", true},
		{"/", "/", "/", true},
		{"/café", "/caf%C3%A9", "/café", true},
		{"https://other.example/x?y=1", "https://other.example/x?y=1", "", true},
		{"https://example.at/x", "/x", "/x", true},
		{"https://WWW.example.at", "/", "/", true},
		{"https://example.at:8443/x", "https://example.at:8443/x", "", true},
		{"http://other.example/", "", "", false},
		{"javascript:alert(1)", "", "", false},
		{"https:evil", "", "", false},
		{"https:///x", "", "", false},
		{"https://u:p@other.example/", "", "", false},
		{"//evil.example", "", "", false},
		{"///evil.example", "", "", false},
		{"/%2fevil.example", "", "", false},
		{"https://example.at//evil.example", "", "", false},
		{`/\evil.example`, "", "", false},
		{"/%5cevil.example", "", "", false},
		{"/a%0d%0ab", "", "", false},
		{"/a b", "", "", false},
		{"/a/../b", "", "", false},
		{"neu", "", "", false},
		{"", "", "", false},
		{"/" + strings.Repeat("a", 1000), "", "", false},
	} {
		to, own, err := checkTo(tc.in, "example.at", "")
		if to != tc.to || own != tc.own || (err == nil) != tc.ok {
			t.Errorf("checkTo(%q) = %q, %q, %v", tc.in, to, own, err)
		}
	}
}

// ---------- Handler ----------

// pages steht für ein beliebiges Seitenmodul (kein Import von content).
type pages struct {
	list []fakePage
	faq  map[int64][]core.QA // für StructuredData (geo_test.go)
}

type fakePage struct {
	id        int64
	path      string // "" = Entwurf
	title     string
	summary   string
	createdAt int64
}

func (*pages) ID() string                      { return "pages" }
func (*pages) Requires() []string              { return nil }
func (*pages) Migrations() fs.FS               { return nil }
func (*pages) Mount(*http.ServeMux, core.Deps) {}
func (*pages) AdminNav() []core.NavItem        { return nil }
func (p *pages) find(path string) (fakePage, bool) {
	for _, f := range p.list {
		if f.path == path && path != "" {
			return f, true
		}
	}
	return fakePage{}, false
}

func (p *pages) PublicPage(_ context.Context, path string) (core.PublicPage, bool, error) {
	f, ok := p.find("/" + path)
	return core.PublicPage{View: core.PublicView{Title: f.title, Path: f.path, Body: "<p>x</p>"}}, ok, nil
}

func (p *pages) PageMeta(_ context.Context, path string) (core.Meta, bool, error) {
	f, ok := p.find(path)
	return core.Meta{ID: f.id, Title: f.title, Description: f.summary, CreatedAt: time.Unix(f.createdAt, 0)}, ok, nil
}

func (p *pages) SitemapEntries(context.Context) ([]core.SitemapEntry, error) {
	var out []core.SitemapEntry
	for _, f := range p.list {
		if f.path != "" {
			out = append(out, core.SitemapEntry{PageID: f.id, Path: f.path, CreatedAt: time.Unix(f.createdAt, 0), UpdatedAt: time.Unix(1790000000, 0)})
		}
	}
	return out, nil
}

func (p *pages) PageRefs(context.Context) ([]core.PageRef, error) {
	var out []core.PageRef
	for _, f := range p.list {
		out = append(out, core.PageRef{ID: f.id, CreatedAt: time.Unix(f.createdAt, 0)})
	}
	return out, nil
}

type env struct {
	t    *testing.T
	db   *sql.DB
	m    *module
	p    *pages
	h    http.Handler
	set  core.SettingsStore
	role string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := core.OpenDB(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e := &env{t: t, db: db, m: &module{}, set: core.SettingsStore{DB: db}, role: core.RoleAdmin}
	e.p = &pages{list: []fakePage{
		{1, "/", "Start", "", 100}, {2, "/ueber-uns", "Über uns", "Seit 1987 & gerne.", 100},
		{3, "/kontakt", "Kontakt", "", 100}, {4, "", "Entwurf", "", 100},
	}}
	mods := []core.Module{e.p, e.m}
	ctx := context.Background()
	if err := core.Migrate(ctx, db, mods); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO core_users (id, email, password_hash, role) VALUES (1, 'a@example.at', 'x', 'admin')`); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{core.KeySiteTitle: "Tischlerei", core.KeySiteURL: "https://example.at"} {
		if err := e.set.Set(ctx, k, v); err != nil {
			t.Fatal(err)
		}
	}
	admin, err := core.NewAdmin(db, e.set, mods)
	if err != nil {
		t.Fatal(err)
	}
	public, err := core.NewPublic(e.set, mods)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	admin.Mount(mux)
	public.Mount(mux)
	e.m.Mount(mux, core.Deps{DB: db, Settings: e.set, Admin: admin, Public: public, Modules: mods})
	e.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/admin") && e.role != "" {
			r = r.WithContext(core.WithUser(r.Context(), 1, e.role))
		}
		mux.ServeHTTP(w, r)
	})
	return e
}

func (e *env) do(method, path, ctype, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://example.at"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", ctype)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e *env) get(path string) *httptest.ResponseRecorder { return e.do("GET", path, "", "") }

func (e *env) form(path string, code int, kv ...string) string {
	e.t.Helper()
	v := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	w := e.do("POST", path, "application/x-www-form-urlencoded", v.Encode())
	if w.Code != code {
		e.t.Errorf("POST %s %v: %d, erwartet %d\n%s", path, kv, w.Code, code, w.Body)
	}
	return w.Body.String()
}

func (e *env) meta(id int64, code int, body string) string {
	e.t.Helper()
	w := e.do("POST", fmt.Sprintf("/admin/seo/pages/%d", id), "application/json", body)
	if w.Code != code {
		e.t.Errorf("Meta %d %s: %d, erwartet %d\n%s", id, body, w.Code, code, w.Body)
	}
	return w.Body.String()
}

// Abnahme: Meta-Tag nur mit hinterlegtem Code, ungültige Eingaben abgelehnt.
func TestSearchConsole(t *testing.T) {
	e := newEnv(t)
	const name = "google-site-verification"
	if strings.Contains(e.get("/").Body.String(), name) {
		t.Error("Meta-Tag ohne Code")
	}
	for _, bad := range []string{`<meta content="abcdefghijkl">`, `abcdefghijkl"`, "kurz"} {
		if b := e.form("/admin/seo/google", 400, "code", bad); !strings.Contains(b, "nur den Code") {
			t.Errorf("deutsche Meldung fehlt bei %q", bad)
		}
		if strings.Contains(e.get("/").Body.String(), name) {
			t.Errorf("Meta-Tag nach ungültigem Code %q", bad)
		}
	}
	e.form("/admin/seo/google", 303, "code", "abc_DEF-123456")
	want := `<meta name="google-site-verification" content="abc_DEF-123456">`
	for _, p := range []string{"/", "/ueber-uns"} {
		if b := e.get(p).Body.String(); strings.Count(b, want) != 1 || strings.Index(b, want) > strings.Index(b, "</head>") {
			t.Errorf("%s: Meta-Tag fehlt im <head>\n%s", p, b)
		}
	}
	if strings.Contains(e.get("/gibt-es-nicht").Body.String(), name) {
		t.Error("Meta-Tag auf der 404-Seite")
	}
	// An der Prüfung vorbei in die DB geschrieben: wird trotzdem nicht ausgegeben.
	_ = e.set.Set(context.Background(), keyGoogleVerification, `x"><script>alert(1)</script>`)
	if b := e.get("/").Body.String(); strings.Contains(b, name) || strings.Contains(b, "alert(1)") {
		t.Errorf("ungültiger Code ausgegeben\n%s", b)
	}
	e.form("/admin/seo/google", 303, "code", "")
	if strings.Contains(e.get("/").Body.String(), name) {
		t.Error("Meta-Tag nach dem Entfernen")
	}
}

func TestPageMeta(t *testing.T) {
	e := newEnv(t)
	// Rückfall: Seitentitel und Kurzbeschreibung des Seitenmoduls.
	b := e.get("/ueber-uns").Body.String()
	for _, want := range []string{"<title>Über uns – Tischlerei</title>", `content="Seit 1987 &amp; gerne."`,
		`<link rel="canonical" href="https://example.at/ueber-uns">`} {
		if !strings.Contains(b, want) {
			t.Errorf("Rückfall: %s fehlt\n%s", want, b)
		}
	}
	if strings.Contains(b, "noindex") {
		t.Error("noindex ohne Eintrag")
	}

	e.role = core.RoleEditor // Editoren dürfen
	e.meta(2, 200, `{"title":"Tischler <Graz>","description":"Möbel & mehr","noindex":true}`)
	b = e.get("/ueber-uns").Body.String()
	for _, want := range []string{"<title>Tischler &lt;Graz&gt;</title>", `<meta name="description" content="Möbel &amp; mehr">`,
		`<meta name="robots" content="noindex">`, "<h1>Über uns</h1>"} {
		if !strings.Contains(b, want) {
			t.Errorf("%s fehlt\n%s", want, b)
		}
	}
	var got pageMeta
	if err := json.Unmarshal(e.get("/admin/seo/pages/2").Body.Bytes(), &got); err != nil || got.Title != "Tischler <Graz>" || !got.NoIndex {
		t.Errorf("lesen: %+v %v", got, err)
	}

	e.meta(4, 200, `{"title":"Entwurf"}`)
	e.meta(99, 404, `{"title":"x"}`)
	e.meta(2, 400, `{"title":"`+strings.Repeat("a", 71)+`"}`)
	e.meta(2, 400, `{"unbekannt":1}`)
	e.meta(2, 400, `kein json`)
	e.meta(2, 400, `{"title":"`+strings.Repeat("a", 9<<10)+`"}`)
	e.role = "customer"
	e.meta(2, 403, `{"title":"x"}`)

	// Alles leer: Zeile weg, Rückfall wieder da.
	e.role = core.RoleAdmin
	e.meta(2, 200, `{"title":" ","description":"","noindex":false}`)
	var n int
	_ = e.db.QueryRow(`SELECT COUNT(*) FROM seo_page_meta WHERE page_id = 2`).Scan(&n)
	if b := e.get("/ueber-uns").Body.String(); n != 0 || !strings.Contains(b, "<title>Über uns – Tischlerei</title>") {
		t.Errorf("nach dem Leeren: %d Zeilen\n%s", n, b)
	}
}

// Meta-Werte einer gelöschten Seite gelten nie für eine neue mit derselben ID;
// der Job räumt sie auf, Werte von Entwürfen bleiben.
func TestMetaOrphans(t *testing.T) {
	e := newEnv(t)
	for _, id := range []int64{2, 3, 4} {
		e.meta(id, 200, `{"title":"Alt","noindex":true}`)
	}
	e.p.list = append(e.p.list[:2], fakePage{3, "/neu", "Neu", "", time.Now().Unix() + 60}, e.p.list[3]) // ID 3 neu vergeben
	b := e.get("/neu").Body.String()
	if strings.Contains(b, "noindex") || !strings.Contains(b, "<title>Neu – Tischlerei</title>") {
		t.Errorf("Werte der gelöschten Seite übernommen\n%s", b)
	}
	if !strings.Contains(e.get("/sitemap.xml").Body.String(), "https://example.at/neu<") {
		t.Error("neue Seite fehlt in der Sitemap")
	}
	e.p.list = append(e.p.list[:1], e.p.list[2:]...) // Seite 2 gelöscht
	ctx := context.Background()
	if err := pruneMeta(ctx, core.Deps{DB: e.db}); err != nil { // keine Seitenliste: nichts löschen
		t.Fatal(err)
	}
	if err := pruneMeta(ctx, e.m.d); err != nil {
		t.Fatal(err)
	}
	var ids string
	_ = e.db.QueryRow(`SELECT IFNULL(group_concat(page_id), '') FROM seo_page_meta`).Scan(&ids)
	if ids != "4" {
		t.Errorf("übrig: %q, erwartet nur 4 (Entwurf)", ids)
	}
}

func TestSitemap(t *testing.T) {
	e := newEnv(t)
	e.meta(3, 200, `{"noindex":true}`)
	w := e.get("/sitemap.xml")
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/xml; charset=utf-8" || w.Header().Get("ETag") == "" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	var set struct {
		XMLName xml.Name `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 urlset"`
		URLs    []struct {
			Loc     string `xml:"loc"`
			LastMod string `xml:"lastmod"`
		} `xml:"url"`
	}
	if err := xml.Unmarshal(w.Body.Bytes(), &set); err != nil {
		t.Fatalf("%v\n%s", err, w.Body)
	}
	var locs []string
	for _, u := range set.URLs {
		locs = append(locs, u.Loc)
		if at, err := time.Parse(time.RFC3339, u.LastMod); err != nil || at.Unix() != 1790000000 {
			t.Errorf("lastmod %q", u.LastMod)
		}
	}
	if got := strings.Join(locs, " "); got != "https://example.at/ https://example.at/ueber-uns" {
		t.Errorf("Adressen: %s", got)
	}

	r := httptest.NewRequest("GET", "/sitemap.xml", nil)
	r.Header.Set("If-None-Match", w.Header().Get("ETag"))
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != 304 {
		t.Errorf("If-None-Match: %d", rec.Code)
	}
	_ = e.set.Set(context.Background(), core.KeySiteURL, "")
	if w := e.get("/sitemap.xml"); w.Code != 404 {
		t.Errorf("ohne site.url: %d", w.Code)
	}
}

func TestRobots(t *testing.T) {
	e := newEnv(t)
	w := e.get("/robots.txt")
	if want := "User-agent: *\nDisallow: /admin/\n\nSitemap: https://example.at/sitemap.xml\n"; w.Body.String() != want ||
		w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Errorf("robots.txt: %v\n%s", w.Header(), w.Body)
	}
	e.form("/admin/seo/robots", 400, "robots", "Disallow: /x\n<script>")
	e.form("/admin/seo/robots", 303, "robots", "User-agent: GPTBot\r\nDisallow: /\r\n")
	if want := "User-agent: *\nDisallow: /admin/\nUser-agent: GPTBot\nDisallow: /\n\nSitemap: "; !strings.HasPrefix(e.get("/robots.txt").Body.String(), want) {
		t.Errorf("robots.txt:\n%s", e.get("/robots.txt").Body)
	}
	if !strings.Contains(e.get("/admin/seo").Body.String(), "robots.txt") {
		t.Error("Admin-Seite")
	}
}

// Abnahme: eigene 301-Regeln greifen vor dem 404, ohne Ketten und Schleifen.
func TestRedirects(t *testing.T) {
	e := newEnv(t)
	add := func(code int, from, to string) string {
		t.Helper()
		return e.form("/admin/seo/redirects", code, "from", from, "to", to)
	}
	add(303, "/alt.html", "/ueber-uns")
	add(303, "/shop-alt/", "https://shop.example/x")
	add(303, "/caf%C3%A9", "/kontakt?von=alt#form")
	for _, tc := range []struct {
		method, path string
		code         int
		loc          string
	}{
		{"GET", "/alt.html", 301, "/ueber-uns"},
		{"HEAD", "/alt.html", 301, "/ueber-uns"},
		{"GET", "/ALT.html/", 301, "/ueber-uns"},
		{"GET", "/alt.html?utm=x", 301, "/ueber-uns?utm=x"},
		{"GET", "/shop-alt?a=1", 301, "https://shop.example/x"},
		{"GET", "/caf%C3%A9?a=1", 301, "/kontakt?von=alt#form"},
		{"POST", "/alt.html", 404, ""},
		{"GET", "/nichts", 404, ""},
		{"GET", "/ueber-uns", 200, ""},
	} {
		if w := e.do(tc.method, tc.path, "", ""); w.Code != tc.code || w.Header().Get("Location") != tc.loc {
			t.Errorf("%s %s: %d %q", tc.method, tc.path, w.Code, w.Header().Get("Location"))
		}
	}
	var hits int
	if _ = e.db.QueryRow(`SELECT hits FROM seo_redirects WHERE from_path = '/alt.html'`).Scan(&hits); hits != 4 {
		t.Errorf("Aufrufe %d, erwartet 4", hits)
	}

	for _, tc := range []struct{ from, to, msg string }{
		{"/ALT.HTML", "/x", "schon eine Weiterleitung"},
		{"/neu", "/alt.html", "Ketten"},
		{"/neu", "/Alt.html/?x=1", "Ketten"},
		{"/neu", "https://www.example.at/alt.html", "Ketten"},
		{"/neu", "/neu#x", "identisch"},
		{"/neu", "https://example.at/NEU", "identisch"},
		{"/neu", "javascript:alert(1)", "Das Ziel"},
		{"neu", "/x", "alte Adresse"},
		{"/ueber-uns", "/kontakt", "veröffentlichte Seite"},
		{"/admin/seo", "/kontakt", "vom System belegt"},
		{"/admin/x", "/kontakt", "vom System belegt"},
		{"/sitemap.xml", "/kontakt", "vom System belegt"},
	} {
		if b := add(400, tc.from, tc.to); !strings.Contains(b, tc.msg) {
			t.Errorf("%s → %s: Meldung %q fehlt", tc.from, tc.to, tc.msg)
		}
	}
	// Kette von der anderen Seite: auf /b zeigt schon eine Weiterleitung.
	add(303, "/a", "/b")
	if b := add(400, "/b", "/kontakt"); !strings.Contains(b, "zeigt bereits") {
		t.Error("rückwärtige Kette")
	}
	// Eine echte Seite geht immer vor.
	e.p.list = append(e.p.list, fakePage{9, "/a", "A", "", 100})
	if w := e.get("/a"); w.Code != 200 {
		t.Errorf("Seite verdeckt: %d", w.Code)
	}

	e.form("/admin/seo/redirects/delete", 303, "from", "/alt.html")
	e.form("/admin/seo/redirects/delete", 400, "from", "/alt.html")
	if w := e.get("/alt.html"); w.Code != 404 {
		t.Errorf("nach dem Löschen: %d", w.Code)
	}
}

// Nach einem Domainwechsel zeigt ein früher fremdes Ziel auf die eigene Website.
func TestRedirectAfterDomainChange(t *testing.T) {
	e := newEnv(t)
	e.form("/admin/seo/redirects", 303, "from", "/a", "to", "https://neu.example/a")
	e.form("/admin/seo/redirects", 303, "from", "/b", "to", "https://neu.example/c")
	if w := e.get("/a"); w.Code != 301 {
		t.Errorf("vor dem Wechsel: %d", w.Code)
	}
	_ = e.set.Set(context.Background(), core.KeySiteURL, "https://neu.example")
	if w := e.get("/a"); w.Code != 404 {
		t.Errorf("Schleife: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := e.get("/b"); w.Code != 301 {
		t.Errorf("ohne Schleife: %d", w.Code)
	}
}

func TestAdminOnly(t *testing.T) {
	e := newEnv(t)
	if b := e.get("/admin/seo").Body.String(); !strings.Contains(b, `data-styrixa-template="seo-home"`) ||
		!strings.Contains(b, "https://example.at/sitemap.xml") || !strings.Contains(b, "DNS") {
		t.Errorf("Admin-Seite\n%s", b)
	}
	for _, role := range []string{core.RoleEditor, ""} {
		e.role = role
		if w := e.get("/admin/seo"); w.Code != 403 {
			t.Errorf("Rolle %q: GET %d", role, w.Code)
		}
		for _, p := range []string{"google", "robots", "redirects", "redirects/delete"} {
			e.form("/admin/seo/"+p, 403, "code", "abcdefghijkl", "from", "/x", "to", "/y")
		}
	}
}
