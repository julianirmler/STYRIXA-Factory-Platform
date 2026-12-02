package content

import (
	"context"
	"reflect"
	"testing"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Session 4.5: Menü automatisch aus der Seitenhierarchie.
func TestMenu(t *testing.T) {
	e := newEnv(t)
	home := e.create("Start", 0)
	kontakt := e.create("Kontakt", 0)
	leist := e.create("Leistungen", 0)
	web := e.create("Webdesign", leist)
	seo := e.create("SEO", leist)
	tief := e.create("Tief", web) // zweite Ebene: nie im Menü
	e.create("Entwurf", 0)        // nie veröffentlicht → fehlt, ebenso SEO
	for id, title := range map[int64]string{home: "Start", kontakt: "Kontakt", leist: "Leistungen", web: "Webdesign", tief: "Tief"} {
		e.mustDraft(id, title)
		e.mustPost(id, "publish")
	}
	_ = seo
	e.mustPost(home, "settings", "slug", "start", "parent_id", "0", "home", "1")
	e.mustDraft(kontakt, "Kontakt & Anfahrt") // Entwurf ändert den Menütitel nicht

	got, err := e.m.Menu(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []core.MenuItem{
		{Title: "Kontakt", URL: "/kontakt"},
		{Title: "Leistungen", URL: "/leistungen", Children: []core.MenuItem{{Title: "Webdesign", URL: "/leistungen/webdesign"}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Menü\n got:  %+v\n want: %+v", got, want)
	}

	// Unterseiten einer unveröffentlichten Elternseite fehlen.
	e.mustPost(leist, "unpublish")
	if got, _ := e.m.Menu(context.Background()); len(got) != 1 || got[0].URL != "/kontakt" {
		t.Errorf("nach Zurückziehen: %+v", got)
	}

	if items, err := (&module{}).Menu(context.Background()); err != nil || items != nil {
		t.Errorf("ohne DB: %v %v", items, err)
	}
}
