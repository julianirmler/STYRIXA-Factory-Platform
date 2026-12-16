package core

import (
	"io/fs"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
)

// Lotse (Session L.1): Artikel-Kopf, Suche, Rollenfilter, Kontexthilfe.

type helpModule struct {
	fakeAdminModule
	help fstest.MapFS
}

func (m helpModule) Help() fs.FS          { return m.help }
func (m helpModule) HelpCategory() string { return "Zeta-Modul" }

func article(head, body string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte("<!--lotse\n" + head + "-->\n" + body)}
}

var helpTestMods = []Module{
	helpModule{fakeAdminModule: testMods[0].(fakeAdminModule), help: fstest.MapFS{
		"zeta-liste.html": article("titel: Zeta-Liste pflegen\nrouten: /admin/zeta/liste\nstichwoerter: Größe, Übersicht\nrolle: admin\n",
			"<h2>Abschnitt</h2><p>Hier pflegen Sie die Zeta-Liste. Geheimwort Straßenbahn.</p>"),
		"zeta-autor.html": article("titel: Für Autoren\nrolle: author\n", "<p>Autorentext über Öffnungszeiten.</p>"),
	}},
	testMods[1],
}

func TestParseHelpArticle(t *testing.T) {
	ok := "titel: T\nrouten: /admin/x/{$}, /admin/y/{id}\nstichwoerter: a, b\nrolle: editor\n"
	a, err := parseHelpArticle("x-1", "<!--lotse\n"+ok+"-->\n<p>Text</p>\n")
	if err != nil {
		t.Fatal(err)
	}
	if a.Title != "T" || a.Role != RoleEditor || strings.Join(a.Routes, " ") != "/admin/x /admin/y/{id}" || len(a.Keywords) != 2 {
		t.Errorf("geparst: %+v", a)
	}
	for _, tc := range []struct{ name, id, src, want string }{
		{"ohne Kopf", "x", "<p>Text</p>", "Kopf fehlt"},
		{"offen", "x", "<!--lotse\ntitel: T\nrolle: admin\n<p>", "nicht geschlossen"},
		{"ohne Titel", "x", "<!--lotse\nrolle: admin\n-->\n<p>x</p>", "titel fehlt"},
		{"ohne Rolle", "x", "<!--lotse\ntitel: T\n-->\n<p>x</p>", "rolle fehlt"},
		{"Kunde", "x", "<!--lotse\ntitel: T\nrolle: customer\n-->\n<p>x</p>", "ungültige Rolle"},
		{"unbekannt", "x", "<!--lotse\ntitel: T\nrolle: admin\nfarbe: rot\n-->\n<p>x</p>", "unbekanntes Feld"},
		{"doppelt", "x", "<!--lotse\ntitel: T\ntitel: U\nrolle: admin\n-->\n<p>x</p>", "doppelt"},
		{"Route mit Methode", "x", "<!--lotse\ntitel: T\nrouten: GET /admin/x\nrolle: admin\n-->\n<p>x</p>", "ungültige Route"},
		{"fremde Route", "x", "<!--lotse\ntitel: T\nrouten: /shop\nrolle: admin\n-->\n<p>x</p>", "ungültige Route"},
		{"leer", "x", "<!--lotse\ntitel: T\nrolle: admin\n-->\n", "Text fehlt"},
		{"ID", "X_1", "<!--lotse\ntitel: T\nrolle: admin\n-->\n<p>x</p>", "ungültige ID"},
	} {
		if _, err := parseHelpArticle(tc.id, tc.src); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, erwartet %q", tc.name, err, tc.want)
		}
	}
}

func TestNormalizeHelpRoute(t *testing.T) {
	for in, want := range map[string]string{
		"GET /admin":              "/admin",
		"GET /admin/{$}":          "/admin",
		"GET /admin/content/{$}":  "/admin/content",
		"GET /admin/content":      "/admin/content",
		"/admin/x/{id}":           "/admin/x/{id}",
		"GET /admin/shop/orders/": "/admin/shop/orders",
	} {
		if got := NormalizeHelpRoute(in); got != want {
			t.Errorf("%s → %s, erwartet %s", in, got, want)
		}
	}
}

func TestHelpIndexErrors(t *testing.T) {
	dupRoute := helpModule{fakeAdminModule: fakeAdminModule{id: "dup"}, help: fstest.MapFS{
		"uebersicht-2.html": article("titel: X\nrouten: /admin\nrolle: admin\n", "<p>x</p>"),
	}}
	if _, err := NewHelp([]Module{dupRoute}).Articles(); err == nil || !strings.Contains(err.Error(), "Route /admin") {
		t.Errorf("doppelte Route: %v", err)
	}
	dupID := helpModule{fakeAdminModule: fakeAdminModule{id: "dup"}, help: fstest.MapFS{
		"lotse.html": article("titel: X\nrolle: admin\n", "<p>x</p>"),
	}}
	if _, err := NewHelp([]Module{dupID}).Articles(); err == nil || !strings.Contains(err.Error(), "doppelt") {
		t.Errorf("doppelte ID: %v", err)
	}
}

// Die Kern-Artikel sind gültig und decken die Seiten des Kerns ab.
func TestCoreHelpArticles(t *testing.T) {
	h := NewHelp(nil)
	list, err := h.Articles()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 5 {
		t.Fatalf("nur %d Kern-Artikel", len(list))
	}
	for _, p := range []string{"GET /admin", "GET /admin/{$}", "GET " + PathSite, "GET /admin/rechtliches", "GET /admin/datenschutz",
		"GET " + PathHelp, "GET " + PathHelp + "/{id}"} {
		if h.ForPattern(p) == nil {
			t.Errorf("kein Artikel für %s", p)
		}
	}
	for _, a := range list {
		if a.Category != helpCategoryCore {
			t.Errorf("%s: Kategorie %q", a.ID, a.Category)
		}
	}
}

func TestHelpSearch(t *testing.T) {
	h := NewHelp(helpTestMods)
	ids := func(q, role string) string {
		hits, err := h.Search(q, role)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, x := range hits {
			out = append(out, x.ID)
		}
		return strings.Join(out, " ")
	}
	for _, tc := range []struct{ q, role, want string }{
		{"Größe", RoleAdmin, "zeta-liste"},        // Stichwort mit Umlaut
		{"groesse", RoleAdmin, "zeta-liste"},      // ae/oe/ue/ss
		{"STRASSENBAHN", RoleAdmin, "zeta-liste"}, // Text, ß als ss, Groß/klein
		{"Straßenbahn zeta", RoleAdmin, "zeta-liste"},
		{"Straßenbahn fehlt", RoleAdmin, ""}, // alle Wörter müssen vorkommen
		{"oeffnungszeiten", RoleAuthor, "zeta-autor"},
		{"Straßenbahn", RoleAuthor, ""}, // Admin-Artikel für Autoren unsichtbar
		{"<p>", RoleAdmin, ""},          // Tags sind kein Suchtext
		{"   ", RoleAdmin, ""},
	} {
		if got := ids(tc.q, tc.role); got != tc.want {
			t.Errorf("%q (%s): %q, erwartet %q", tc.q, tc.role, got, tc.want)
		}
	}
	// Titel zählt mehr als Text: „Übersicht“ steht im Titel des Kern-Artikels
	// und als Stichwort bei zeta-liste.
	if got := ids("Übersicht", RoleAdmin); !strings.HasPrefix(got, "uebersicht ") || !strings.Contains(got, "zeta-liste") {
		t.Errorf("Reihenfolge: %q", got)
	}
	if got := ids("uebersicht", RoleAdmin); !strings.HasPrefix(got, "uebersicht ") {
		t.Errorf("uebersicht: %q", got)
	}
}

func TestHelpCenterAndArticle(t *testing.T) {
	e := newAuthEnv(t, helpTestMods...)
	tok := e.login(t, reqOpt{})

	w := e.req("GET", PathHelp, nil, reqOpt{cookie: tok})
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "Lotse – Hilfe &amp; Anleitungen") || !strings.Contains(body, "Zeta-Modul") ||
		!strings.Contains(body, `href="/admin/hilfe/zeta-liste"`) || !strings.Contains(body, "Allgemein") {
		t.Fatalf("Hilfe-Center: %d %s", w.Code, body)
	}
	if strings.Index(body, "Allgemein") > strings.Index(body, "Zeta-Modul") {
		t.Error("Kern-Kategorie nicht zuerst")
	}
	if got := w.Header().Get("Content-Security-Policy"); got != adminCSP {
		t.Errorf("CSP geändert: %s", got)
	}
	w = e.req("GET", PathHelp+"?q=strassenbahn", nil, reqOpt{cookie: tok})
	if !strings.Contains(w.Body.String(), `href="/admin/hilfe/zeta-liste"`) || strings.Contains(w.Body.String(), `href="/admin/hilfe/zeta-autor"`) {
		t.Errorf("Suche: %s", w.Body)
	}

	// Ganze Seite ohne htmx, Fragment mit htmx.
	w = e.req("GET", PathHelp+"/zeta-liste", nil, reqOpt{cookie: tok})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "<h1>Zeta-Liste pflegen</h1>") || !strings.Contains(w.Body.String(), "Geheimwort") {
		t.Errorf("Artikel: %d %s", w.Code, w.Body)
	}
	w = e.req("GET", PathHelp+"/zeta-liste", nil, reqOpt{cookie: tok, hdr: map[string]string{"HX-Request": "true"}})
	frag := w.Body.String()
	if w.Code != 200 || strings.Contains(frag, "<html") || !strings.Contains(frag, `<h2 tabindex="-1">Zeta-Liste pflegen</h2>`) ||
		!strings.Contains(frag, "Geheimwort") || !strings.Contains(frag, "<h3>Abschnitt</h3>") || w.Header().Get("Content-Security-Policy") != adminCSP {
		t.Errorf("Fragment: %d %s", w.Code, frag)
	}
	if e.req("GET", PathHelp+"/gibtsnicht", nil, reqOpt{cookie: tok}).Code != http.StatusNotFound {
		t.Error("unbekannter Artikel ohne 404")
	}

	// Autor: kein Admin-Artikel, weder in der Liste noch direkt.
	if _, err := e.db.Exec(`UPDATE core_users SET role = 'author' WHERE id = ?`, e.user); err != nil {
		t.Fatal(err)
	}
	if e.req("GET", PathHelp+"/zeta-liste", nil, reqOpt{cookie: tok}).Code != http.StatusNotFound {
		t.Error("Admin-Artikel für Autor sichtbar")
	}
	body = e.req("GET", PathHelp, nil, reqOpt{cookie: tok}).Body.String()
	if strings.Contains(body, "zeta-liste") || strings.Contains(body, "/admin/hilfe/website") || !strings.Contains(body, "/admin/hilfe/zeta-autor") {
		t.Errorf("Rollenfilter: %s", body)
	}
}

// „? Hilfe“ zeigt auf den Artikel der aktuellen Route (htmx), ohne JavaScript
// ist es ein Link; Seiten ohne Artikel verlinken das Hilfe-Center.
func TestHelpButtonInLayout(t *testing.T) {
	e := newAuthEnv(t, helpTestMods...)
	tok := e.login(t, reqOpt{})
	body := e.req("GET", "/admin/zeta/liste", nil, reqOpt{cookie: tok}).Body.String()
	for _, want := range []string{
		`<a class="stx-help-btn" href="/admin/hilfe/zeta-liste" hx-get="/admin/hilfe/zeta-liste" hx-target="#lotse-body"`,
		`<aside id="lotse-panel"`, `/admin/static/lotse.`, `href="/admin/hilfe">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("fehlt: %s", want)
		}
	}
	if n := strings.Count(body, `class="stx-help-btn"`); n != 2 { // mobile Kopfzeile + Desktop-Leiste
		t.Errorf("%d Hilfe-Buttons", n)
	}
	noInlineScript(t, "zeta", body)
	body = e.req("GET", "/admin/alpha/liste", nil, reqOpt{cookie: tok}).Body.String()
	if !strings.Contains(body, `<a class="stx-help-btn" href="/admin/hilfe">`) || strings.Contains(body, `hx-get="/admin/hilfe/`) {
		t.Errorf("ohne Artikel: kein Link ins Hilfe-Center")
	}
	body = e.req("GET", "/admin", nil, reqOpt{cookie: tok}).Body.String()
	if !strings.Contains(body, `href="/admin/hilfe/uebersicht"`) {
		t.Error("Übersicht ohne Kontexthilfe")
	}
}
