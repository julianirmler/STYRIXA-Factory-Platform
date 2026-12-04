package content

import (
	"context"
	"strings"
	"testing"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Session D.1: Filter-Reiter, Suche, Status „Änderungen offen“, Zahlen und
// Aufgaben für die Übersicht.

const (
	paraBlock   = `{"type":"paragraph","data":{"text":"Hallo"}}`
	answerBlock = `{"type":"answer","data":{"question":"Wer?","answer":"Wir."}}`
)

// threePages: veröffentlicht (mit Kurzantwort), veröffentlicht + neuer Entwurf
// (ohne Kurzantwort), nie veröffentlicht.
func threePages(e *env) (pub, pending, draft int64) {
	e.t.Helper()
	pub = e.create("Über uns", 0)
	e.mustDraft(pub, "Über uns", paraBlock, answerBlock)
	e.mustPost(pub, "publish")
	pending = e.create("Leistungen", 0)
	e.mustDraft(pending, "Leistungen", paraBlock)
	e.mustPost(pending, "publish")
	e.mustDraft(pending, "Leistungen neu", paraBlock)
	draft = e.create("Kontakt", pending)
	return
}

func TestPageListFilters(t *testing.T) {
	e := newEnv(t)
	threePages(e)
	for _, tc := range []struct {
		query     string
		want, not []string
	}{
		{"", []string{"Alle · 3", "Veröffentlicht · 1", "Entwürfe · 1", "Änderungen offen · 1",
			`<span class="badge badge-ok">Veröffentlicht</span>`, `<span class="badge badge-warn">Änderungen offen</span>`,
			`<span class="badge">Entwurf</span>`, `<a href="/admin/content" aria-current="page">Alle · 3</a>`}, nil},
		{"?status=entwurf", []string{"Kontakt", `<a href="/admin/content?status=entwurf" aria-current="page">`}, []string{"Über uns</a>", "Leistungen neu</a>"}},
		{"?status=offen", []string{"Leistungen neu</a>"}, []string{"Kontakt</a>", "Über uns</a>"}},
		{"?q=kont", []string{"Kontakt</a>", "Alle · 1", `value="kont"`, `href="/admin/content?q=kont&amp;status=entwurf"`}, []string{"Über uns</a>"}},
		{"?q=%2Fleistungen%2Fkontakt", []string{"Kontakt</a>"}, []string{"Über uns</a>"}}, // Suche im Pfad
		{"?q=gibtsnicht", []string{"Keine Seite passt"}, []string{"<table>"}},
		{"?status=unsinn", []string{"Alle · 3", "Über uns</a>", "Kontakt</a>"}, nil},
	} {
		w := e.get("/admin/content" + tc.query)
		b := w.Body.String()
		if w.Code != 200 {
			t.Fatalf("%s: %d", tc.query, w.Code)
		}
		for _, s := range tc.want {
			if !strings.Contains(b, s) {
				t.Errorf("%s: fehlt %q", tc.query, s)
			}
		}
		for _, s := range tc.not {
			if strings.Contains(b, s) {
				t.Errorf("%s: unerwartet %q", tc.query, s)
			}
		}
	}
}

func TestPageStatsAndTasks(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if tasks, err := e.m.Tasks(ctx, core.RoleAdmin); err != nil || len(tasks) != 0 {
		t.Fatalf("leer: %v %v", tasks, err)
	}
	pub, pending, _ := threePages(e)

	c, err := e.m.PageCounts(ctx)
	if err != nil || c.Published != 2 || c.Drafts != 1 {
		t.Errorf("PageCounts: %+v %v", c, err)
	}
	recent, err := e.m.RecentPages(ctx, 2)
	if err != nil || len(recent) != 2 || recent[0].Link == "" {
		t.Errorf("RecentPages: %+v %v", recent, err)
	}

	titles := func(role string, uid int64) string {
		t.Helper()
		c := ctx
		if uid != 0 {
			c = core.WithUser(ctx, uid, role)
		}
		tasks, err := e.m.Tasks(c, role)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, x := range tasks {
			out = append(out, x.Title+" → "+x.Link)
		}
		return strings.Join(out, " | ")
	}
	// Entwurf + Änderungen offen = 2 wartend; „Leistungen“ (veröffentlichte
	// Fassung) hat keine Kurzantwort, „Über uns“ schon. Titel = aktueller Seitentitel.
	want := "2 Entwürfe warten → /admin/content?status=entwurf | „Leistungen neu“ ohne Kurzantwort → " + pageURL(pending)
	if got := titles(core.RoleEditor, 0); got != want {
		t.Errorf("Redakteur: %q\nerwartet %q", got, want)
	}
	// Autoren: keine Entwurfs-Aufgabe, Kurzantwort nur für eigene Seiten.
	if _, err := e.db.Exec(`UPDATE content_pages SET owner_id = ? WHERE id = ?`, e.editor, pending); err != nil {
		t.Fatal(err)
	}
	if got := titles(core.RoleAuthor, e.editor); got != "„Leistungen neu“ ohne Kurzantwort → "+pageURL(pending) {
		t.Errorf("Autor (Eigentümer): %q", got)
	}
	if got := titles(core.RoleAuthor, e.admin); got != "" {
		t.Errorf("Autor (fremde Seiten): %q", got)
	}
	if got := titles(core.RoleCustomer, e.admin); got != "" {
		t.Errorf("Kunde: %q", got)
	}
	_ = pub

	// Ab 4 Seiten ohne Kurzantwort: eine zusammengefasste Aufgabe.
	for _, title := range []string{"A", "B", "C"} {
		id := e.create(title, 0)
		e.mustDraft(id, title, paraBlock)
		e.mustPost(id, "publish")
	}
	if got := titles(core.RoleEditor, 0); !strings.HasSuffix(got, "4 Seiten ohne Kurzantwort → /admin/content?status=veroeffentlicht") {
		t.Errorf("zusammengefasst: %q", got)
	}
}

func TestHasAnswer(t *testing.T) {
	for body, want := range map[string]bool{
		doc(paraBlock):              false,
		doc(paraBlock, answerBlock): true,
		doc():                       false,
		"kaputt":                    true,
	} {
		if hasAnswer(body) != want {
			t.Errorf("hasAnswer(%s) != %v", body, want)
		}
	}
}

// Session D.1: Editor im Fokusmodus – ohne Navigation, Seitenspalte mit
// „Seite“, Erweiterungspunkt (mit Pfad) und „Versionen“; Status in der Kopfzeile.
func TestEditorFocusMode(t *testing.T) {
	e := newEnv(t)
	_, pending, _ := threePages(e)
	b := e.get(pageURL(pending)).Body.String()
	for _, want := range []string{
		`<main id="main" class="stx-focus">`,
		`aria-label="Zurück zu Seiten"`,
		`<span class="badge badge-warn">Änderungen offen</span>`,
		`id="editor-status"`, `id="editor-preview"`, `id="editor-save"`,
		`Änderungen veröffentlichen`,
		`data-page-path="/leistungen"`,
		`<h2 id="ed-rev-h">Versionen</h2>`,
	} {
		if !strings.Contains(b, want) {
			t.Errorf("fehlt: %s", want)
		}
	}
	for _, not := range []string{"stx-side", "stx-drawer"} {
		if strings.Contains(b, not) {
			t.Errorf("Fokusmodus enthält %q", not)
		}
	}
	if strings.Contains(b, "<script>") {
		t.Error("Inline-Skript")
	}
}
