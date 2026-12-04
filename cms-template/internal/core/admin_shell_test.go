package core

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// Session D.1: Shell mit Seitenleiste, Burger-Menü (Button + <details>-Rückfall),
// Fokusmodus, Badges; Admin-CSP unverändert; keine Inline-Skripte.

type badgeModule struct {
	fakeAdminModule
	badges map[string]string
	err    error
}

func (m badgeModule) NavBadges(context.Context) (map[string]string, error) { return m.badges, m.err }

func (m badgeModule) Mount(mux *http.ServeMux, d Deps) {
	m.fakeAdminModule.Mount(mux, d)
	mux.HandleFunc("GET /admin/"+m.id+"/fokus", func(w http.ResponseWriter, r *http.Request) {
		d.Admin.Render(w, r, http.StatusOK, AdminPage{Title: "Fokus", Template: m.id + "/pages/liste.html", Focus: true, Data: map[string]string{"Name": "x"}})
	})
}

func newBadgeModule(badges map[string]string, err error) badgeModule {
	return badgeModule{fakeAdminModule: fakeAdminModule{id: "laden",
		nav:   []NavItem{{Label: "Bestellungen", Path: "/admin/laden/liste", Icon: "shopping-cart", Order: 40}},
		files: fstest.MapFS{"pages/liste.html": {Data: []byte(`<p data-marker="laden">{{.Data.Name}}</p>`)}}},
		badges: badges, err: err}
}

var inlineScript = regexp.MustCompile(`<script(\s[^>]*)?>`)

// noInlineScript meldet jedes <script> ohne src (Admin-CSP: script-src 'self').
func noInlineScript(t *testing.T, name, body string) {
	t.Helper()
	for _, m := range inlineScript.FindAllString(body, -1) {
		if !strings.Contains(m, ` src="`) {
			t.Errorf("%s: Inline-Skript %s", name, m)
		}
	}
}

func TestAdminShellMarkup(t *testing.T) {
	e := newAuthEnv(t, newBadgeModule(map[string]string{"/admin/laden/liste": "3 offen"}, nil))
	tok := e.login(t, reqOpt{})
	w := e.req("GET", "/admin/laden/liste", nil, reqOpt{cookie: tok})
	if w.Code != 200 {
		t.Fatalf("Status %d", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{
		`<nav class="stx-side" aria-label="Hauptnavigation">`,
		// Burger: echter Button (von JS eingeblendet) …
		`<button type="button" class="stx-burger" data-stx-burger hidden aria-expanded="false" aria-controls="stx-drawer" aria-label="Menü öffnen">`,
		// … und ohne JS das <details>-Element mit derselben Navigation.
		`<details class="stx-menu" data-stx-menu>`,
		`<nav id="stx-drawer" class="stx-drawer" aria-label="Hauptnavigation mobil">`,
		`/admin/static/admin-menu.`,
		`<span class="stx-nav-badge">3 offen</span>`,
		`Website ansehen`,
		`<span class="stx-user-role">Administrator</span>`,
		`<a class="skip" href="#main">`,
		`<svg class="icon" aria-hidden="true"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("fehlt: %s", want)
		}
	}
	if got := strings.Count(body, `<span class="stx-nav-badge">3 offen</span>`); got != 2 {
		t.Errorf("Badge %d×, erwartet in Leiste und Drawer", got)
	}
	noInlineScript(t, "Liste", body)
	if csp := w.Header().Get("Content-Security-Policy"); csp != adminCSP {
		t.Errorf("CSP geändert: %s", csp)
	}
}

func TestAdminShellFocusAndBadgeError(t *testing.T) {
	e := newAuthEnv(t, newBadgeModule(nil, errors.New("DB weg")))
	tok := e.login(t, reqOpt{})

	w := e.req("GET", "/admin/laden/liste", nil, reqOpt{cookie: tok})
	if w.Code != 200 || strings.Contains(w.Body.String(), "stx-nav-badge") {
		t.Errorf("Badge-Fehler: %d, Badge angezeigt: %v", w.Code, strings.Contains(w.Body.String(), "stx-nav-badge"))
	}

	w = e.req("GET", "/admin/laden/fokus", nil, reqOpt{cookie: tok})
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, `data-marker="laden"`) || !strings.Contains(body, `<main id="main" class="stx-focus">`) {
		t.Fatalf("Fokus: %d %s", w.Code, body)
	}
	for _, not := range []string{"stx-side", "stx-drawer", "admin-menu", "<h1>"} {
		if strings.Contains(body, not) {
			t.Errorf("Fokusmodus enthält %q", not)
		}
	}
}

// Alle Templates (Kern, ohne Module) rendern ohne Inline-Skript.
func TestAdminCoreTemplatesNoInlineScript(t *testing.T) {
	for _, name := range []string{"layout.html", "core/dashboard.html", "core/legal.html", "core/site.html", "core/placeholder.html"} {
		var src []byte
		var err error
		if name == "layout.html" {
			src, err = adminFS.ReadFile("admin/templates/layout.html")
		} else {
			src, err = adminFS.ReadFile("admin/templates/" + name)
		}
		if err != nil {
			t.Fatal(err)
		}
		noInlineScript(t, name, string(src))
		if strings.Contains(string(src), ` style="`) || strings.Contains(string(src), `<style`) {
			t.Errorf("%s: Inline-Style verletzt die Admin-CSP", name)
		}
	}
}

func TestAdminFontsWithoutHash(t *testing.T) {
	e := newAuthEnv(t)
	for _, f := range []string{"inter-latin-wght-5.3.0.woff2", "space-grotesk-latin-wght-5.3.0.woff2"} {
		w := e.req("GET", pathAdminStatic+f, nil, reqOpt{})
		if w.Code != 200 || w.Header().Get("Content-Type") != "font/woff2" || w.Body.Len() < 10000 {
			t.Errorf("%s: %d %q %d Bytes", f, w.Code, w.Header().Get("Content-Type"), w.Body.Len())
		}
	}
	// Nur Schriften gibt es ohne Hash.
	if w := e.req("GET", pathAdminStatic+"admin-menu.js", nil, reqOpt{}); w.Code != 404 {
		t.Errorf("admin-menu.js ohne Hash: %d", w.Code)
	}
	// AdminStyleURL zeigt auf die ausgelieferte Datei.
	if w := e.req("GET", AdminStyleURL(), nil, reqOpt{}); w.Code != 200 || !strings.Contains(w.Body.String(), "@font-face") {
		t.Errorf("%s: %d", AdminStyleURL(), w.Code)
	}
}

func TestInitials(t *testing.T) {
	for in, want := range map[string]string{
		"julian.irmler@example.at": "JI",
		"office@example.at":        "O",
		"a_b_c@x.at":               "AB",
		"ölbaum-schmid@x.at":       "ÖS",
		"":                         "",
		"+@x":                      "",
	} {
		if got := initials(in); got != want {
			t.Errorf("initials(%q) = %q, erwartet %q", in, got, want)
		}
	}
}

type taskModule struct {
	fakeAdminModule
	tasks func(role string) ([]Task, error)
}

func (m taskModule) Tasks(_ context.Context, role string) ([]Task, error) { return m.tasks(role) }

func TestCollectTasks(t *testing.T) {
	warn := Task{Title: "Shop noch nicht bereit", Level: TaskWarn, Link: "/admin/rechtliches"}
	info := Task{Title: "2 Entwürfe warten", Level: TaskInfo}
	onlyAdmin := func(role string) ([]Task, error) {
		if role != RoleAdmin {
			return nil, nil
		}
		return []Task{warn}, nil
	}
	for _, tc := range []struct {
		name string
		mods []Module
		role string
		want []string // Titel in Reihenfolge
	}{
		{"keine Quellen", testMods, RoleAdmin, nil},
		{"Warnung vor Info, über Module hinweg", []Module{
			taskModule{fakeAdminModule{id: "a"}, func(string) ([]Task, error) { return []Task{info}, nil }},
			taskModule{fakeAdminModule{id: "b"}, onlyAdmin},
		}, RoleAdmin, []string{"Shop noch nicht bereit", "2 Entwürfe warten"}},
		{"Rolle filtert im Modul", []Module{
			taskModule{fakeAdminModule{id: "b"}, onlyAdmin},
		}, RoleEditor, nil},
		{"Fehler eines Moduls wird zur Warnung", []Module{
			taskModule{fakeAdminModule{id: "a"}, func(string) ([]Task, error) { return []Task{info}, nil }},
			taskModule{fakeAdminModule{id: "b"}, func(string) ([]Task, error) { return nil, errors.New("kaputt") }},
		}, RoleAdmin, []string{"Aufgaben gerade nicht prüfbar", "2 Entwürfe warten"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := CollectTasks(context.Background(), tc.mods, tc.role)
			var titles []string
			for _, g := range got {
				titles = append(titles, g.Title)
				if g.Icon == "" {
					t.Errorf("%s: kein Icon", g.Title)
				}
			}
			if strings.Join(titles, "|") != strings.Join(tc.want, "|") {
				t.Errorf("%v, erwartet %v", titles, tc.want)
			}
		})
	}
}

func TestRelativeDay(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Vienna")
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, loc)
	for _, tc := range []struct {
		t    time.Time
		want string
	}{
		{now.Add(-time.Hour), "heute"},
		{time.Date(2026, 12, 2, 23, 59, 0, 0, loc), "gestern"},
		{now.AddDate(0, 0, -3), "vor 3 Tagen"},
		{now.AddDate(0, 0, -8), "vor 1 Woche"},
		{now.AddDate(0, 0, -21), "vor 3 Wochen"},
		{time.Date(2026, 3, 30, 9, 0, 0, 0, loc), "30.03.2026"},
		{now.Add(time.Hour), "heute"},
	} {
		if got := RelativeDay(tc.t, now); got != tc.want {
			t.Errorf("%v: %q, erwartet %q", tc.t, got, tc.want)
		}
	}
	// Über die Zeitumstellung (29.03.2026, 23-Stunden-Tag) hinweg.
	if got := RelativeDay(time.Date(2026, 3, 28, 12, 0, 0, 0, loc), time.Date(2026, 3, 30, 1, 0, 0, 0, loc)); got != "vor 2 Tagen" {
		t.Errorf("Sommerzeit: %q", got)
	}
}
