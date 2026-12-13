package content

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Session T.1: Content-Import über core.PageImporter.

func TestCheckImportPage(t *testing.T) {
	m := &module{}
	ctx := context.Background()
	para := func(text string) string {
		return `{"blocks":[{"type":"paragraph","data":{"text":` + quote(text) + `}}]}`
	}
	cases := []struct {
		name, slug, parent, body, want string
	}{
		{"gut", "ueber-uns", "", para(`Wir sind <b>gut</b> und <a href="/kontakt">erreichbar</a>.`), ""},
		{"Kleiner-als bleibt Text", "preise", "", para(`3 < 5`), ""},
		{"Impressum", "impressum", "", para("x"), "Pflichtseiten"},
		{"Datenschutz-Variante", "datenschutzerklaerung", "", para("x"), "Pflichtseiten"},
		{"Widerruf als Unterseite", "widerrufsbelehrung", "shop-info", para("x"), "Pflichtseiten"},
		{"AGB", "agb", "", para("x"), "Pflichtseiten"},
		{"reserviert", "admin", "", para("x"), "reserviert"},
		{"reserviert nur oben", "admin", "team", para("x"), ""},
		{"ungültiger Slug", "Über uns", "", para("x"), "Kleinbuchstaben"},
		{"zu tief", "f", "a/b/c/d/e", para("x"), "5 Ebenen"},
		{"script", "a", "", para(`<script>alert(1)</script>`), "<script>"},
		{"onclick", "a", "", para(`<b onclick="x()">fett</b>`), "Event-Handler"},
		{"javascript-Link", "a", "", para(`<a href="javascript:alert(1)">x</a>`), "Link-Adresse"},
		{"fremdes Tag", "a", "", para(`<div>x</div>`), "<div>"},
		{"Raw-Block", "a", "", `{"blocks":[{"type":"raw","data":{"html":"<p>x</p>"}}]}`, "Raw-HTML"},
		{"externes Bild", "a", "", `{"blocks":[{"type":"image","data":{"url":"https://example.com/a.jpg"}}]}`, "externe Bild-Adressen"},
		{"Platzhalter-Bild", "a", "", `{"blocks":[{"type":"image","data":{"url":"/__import__/0","alt":"x"}}]}`, ""},
		{"unbekannter Block", "a", "", `{"blocks":[{"type":"video","data":{}}]}`, "Unbekannter Blocktyp"},
		{"Liste mit Handler", "a", "", `{"blocks":[{"type":"list","data":{"style":"unordered","items":[{"content":"<i onmouseover=x>a</i>","items":[]}]}}]}`, "Event-Handler"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := m.CheckImportPage(ctx, core.ImportPage{Title: "Titel", Slug: c.slug, ParentPath: c.parent, Body: c.body})
			switch {
			case c.want == "" && err != nil:
				t.Fatalf("unerwarteter Fehler: %v", err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Fatalf("Fehler %v, erwartet „%s“", err, c.want)
			}
			if err != nil {
				if _, ok := err.(core.UserMessager); !ok {
					if _, ok := IsInputError(err); !ok {
						t.Errorf("Fehler ist keine Kundenmeldung: %T", err)
					}
				}
			}
		})
	}
}

func quote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(s) + `"`
}

func TestImportPage(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	kontakt := e.create("Kontakt", 0)
	home := e.create("Start", 0)
	e.mustPost(home, "settings", "slug", "start", "parent_id", "0", "home", "1")

	body := `{"blocks":[{"type":"paragraph","data":{"text":"Hallo"}}]}`
	note := "Importiert aus Weingut Muster 1.0.0"
	p, err := e.m.ImportPage(ctx, core.ImportPage{Title: "Kontakt & Anfahrt", Slug: "kontakt", Home: true, Body: body, Note: note}, e.admin)
	if err != nil {
		t.Fatal(err)
	}
	if p.Path != "kontakt-2" || p.Home {
		t.Errorf("Pfad %q Startseite %v, erwartet kontakt-2 ohne Startseite (es gibt schon eine)", p.Path, p.Home)
	}
	child, err := e.m.ImportPage(ctx, core.ImportPage{Title: "Anfahrt", Slug: "anfahrt", ParentID: p.ID, Body: body, Note: note}, e.admin)
	if err != nil || child.Path != "kontakt-2/anfahrt" {
		t.Fatalf("Unterseite: %+v %v", child, err)
	}

	// Bestehende Seite unverändert, neue Seite ist Entwurf mit Vermerk und Markierung.
	if pg, _ := e.m.st.page(ctx, kontakt); pg.Path != "kontakt" || pg.Title != "Kontakt" {
		t.Errorf("bestehende Seite verändert: %+v", pg)
	}
	pg, err := e.m.st.page(ctx, p.ID)
	if err != nil || pg.Status != statusDraft || pg.IsHome {
		t.Fatalf("importierte Seite: %+v %v", pg, err)
	}
	revs, _ := e.m.st.revisions(ctx, p.ID)
	if len(revs) != 1 || revs[0].Note != note {
		t.Errorf("Revisionen: %+v", revs)
	}
	if w := e.get("/admin/content"); !strings.Contains(w.Body.String(), `<span class="tag">Import</span>`) {
		t.Error("Seitenliste ohne Markierung „Import“")
	}
	if w := e.get("/admin/content/pages/" + itoa(p.ID)); !strings.Contains(w.Body.String(), note) {
		t.Error("Revisionsliste ohne Vermerk")
	}

	// Zustand für „rückgängig machen“
	st, err := e.m.ImportedPageState(ctx, p.ID, p.RevisionID)
	if err != nil || !st.Exists || st.Edited || st.Published || !st.HasChildren {
		t.Fatalf("Zustand: %+v %v", st, err)
	}
	if err := e.m.DeleteImportedPage(ctx, p.ID); err == nil {
		t.Error("Seite mit Unterseite gelöscht")
	}
	e.mustDraft(child.ID, "Anfahrt neu")
	if st, _ := e.m.ImportedPageState(ctx, child.ID, child.RevisionID); !st.Edited {
		t.Error("bearbeitete Seite nicht als bearbeitet erkannt")
	}
	e.mustPost(child.ID, "delete")
	if err := e.m.DeleteImportedPage(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.m.ImportedPageState(ctx, p.ID, p.RevisionID); st.Exists {
		t.Error("Seite nach dem Löschen noch vorhanden")
	}

	// Ohne bestehende Startseite wird die importierte Startseite.
	e.mustPost(home, "settings", "slug", "start", "parent_id", "0", "home", "0")
	h, err := e.m.ImportPage(ctx, core.ImportPage{Title: "Willkommen", Slug: "willkommen", Home: true, Body: body}, e.admin)
	if err != nil || !h.Home {
		t.Fatalf("Startseite: %+v %v", h, err)
	}
	// Pflichtseiten werden auch beim Anlegen abgelehnt.
	if _, err := e.m.ImportPage(ctx, core.ImportPage{Title: "Impressum", Slug: "impressum", Body: body}, e.admin); err == nil {
		t.Error("Impressum importiert")
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
