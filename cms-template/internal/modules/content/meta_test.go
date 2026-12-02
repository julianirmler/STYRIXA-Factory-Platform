package content

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

// Session 4.2: Metadaten, Sitemap und Seitenliste für Kern und SEO-Modul.
func TestMetaSources(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	const answer = `{"type":"answer","data":{"question":"Wer?","answer":"Wir bauen <b>Möbel</b> &amp; mehr.<br>In Graz."}}`
	home, about, dr := e.create("Start", 0), e.create("Über uns", 0), e.create("Geheim", 0)
	sub := e.create("Team", about)
	for _, id := range []int64{home, about, sub} {
		e.mustDraft(id, "Titel", para, answer)
		e.mustPost(id, "publish")
	}
	e.mustPost(home, "settings", "slug", "start", "parent_id", "0", "home", "1")
	e.mustPost(sub, "settings", "slug", "leute", "parent_id", "0") // alter Pfad → Redirect
	e.mustDraft(about, "Entwurfstitel", `{"type":"answer","data":{"question":"?","answer":"GEHEIM"}}`)
	e.mustDraft(dr, "Geheim", para)

	const want = "Wir bauen Möbel & mehr. In Graz."
	for path, id := range map[string]int64{"/": home, "/ueber-uns": about, "/leute": sub} {
		m, ok, err := e.m.PageMeta(ctx, path)
		if err != nil || !ok || m.ID != id || m.Title != "Titel" || m.Description != want || m.CreatedAt.IsZero() || m.UpdatedAt.Unix() <= 0 {
			t.Errorf("PageMeta(%s) = %+v %v %v", path, m, ok, err)
		}
	}
	for _, path := range []string{"/start", "/geheim", "/ueber-uns/team", "/nichts", "", "//x", "/A B"} {
		if _, ok, err := e.m.PageMeta(ctx, path); ok || err != nil {
			t.Errorf("PageMeta(%q): %v %v", path, ok, err)
		}
	}
	// Ohne SEO-Modul steht die Kurzantwort im <head>.
	e.expect("/ueber-uns", 200, "", `<meta name="description" content="Wir bauen Möbel &amp; mehr. In Graz.">`)

	entries, err := e.m.SitemapEntries(ctx)
	var paths []string
	for _, x := range entries {
		paths = append(paths, x.Path)
		if x.PageID == 0 || x.UpdatedAt.Unix() <= 0 || x.CreatedAt.Unix() <= 0 {
			t.Errorf("Eintrag %+v", x)
		}
	}
	if got := strings.Join(paths, " "); err != nil || got != "/ /leute /ueber-uns" {
		t.Errorf("Sitemap: %s %v", got, err)
	}
	if refs, err := e.m.PageRefs(ctx); err != nil || len(refs) != 4 || refs[0].CreatedAt.Unix() <= 0 {
		t.Errorf("PageRefs: %v %v", refs, err)
	}
	// Anker für Felder anderer Module.
	if b := e.get(pageURL(about)).Body.String(); !strings.Contains(b, "data-styrixa-panels data-page-id=") {
		t.Error("Anker für Erweiterungen fehlt")
	}
}

// Session 4.3: Fragen aus FAQ- und Antwort-Blöcken der veröffentlichten Fassung.
func TestStructuredData(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	const faq = `{"type":"faq","data":{"items":[{"question":"Liefern <b>Sie</b>?","answer":"Ja, in ganz Österreich."},{"question":"","answer":"leer"}]}}`
	const answer = `{"type":"answer","data":{"question":"Was kostet ein Tisch?","answer":"Ab 1.800 &amp; mehr."}}`
	home, about := e.create("Start", 0), e.create("Über uns", 0)
	e.mustDraft(home, "Start", para)
	e.mustDraft(about, "Über uns", answer, para, faq)
	e.mustPost(home, "publish")
	e.mustPost(about, "publish")
	e.mustPost(home, "settings", "slug", "start", "parent_id", "0", "home", "1")
	e.mustDraft(about, "Über uns", `{"type":"answer","data":{"question":"GEHEIM?","answer":"Entwurf"}}`)

	d, ok, err := e.m.StructuredData(ctx, "/ueber-uns")
	if err != nil || !ok || d.ID != about || d.Home || d.Title != "Über uns" || d.UpdatedAt.Unix() <= 0 {
		t.Fatalf("%+v %v %v", d, ok, err)
	}
	got := fmt.Sprint(d.FAQ)
	if want := "[{Was kostet ein Tisch? Ab 1.800 & mehr.} {Liefern Sie? Ja, in ganz Österreich.}]"; got != want {
		t.Errorf("FAQ = %s, erwartet %s", got, want)
	}
	if d, ok, err := e.m.StructuredData(ctx, "/"); !ok || err != nil || !d.Home || len(d.FAQ) != 0 {
		t.Errorf("Startseite: %+v %v %v", d, ok, err)
	}
	for _, path := range []string{"/start", "/nichts", ""} {
		if _, ok, err := e.m.StructuredData(ctx, path); ok || err != nil {
			t.Errorf("StructuredData(%q): %v %v", path, ok, err)
		}
	}
}

func TestShorten(t *testing.T) {
	long := strings.Repeat("Wörter ", 40)
	if got := shorten(long, 160); utf8.RuneCountInString(got) > 160 || !strings.HasSuffix(got, "Wörter…") {
		t.Errorf("%q", got)
	}
	if got := shorten(strings.Repeat("ä", 200), 160); utf8.RuneCountInString(got) != 160 {
		t.Errorf("ein Wort: %d Zeichen", utf8.RuneCountInString(got))
	}
	if got := shorten("kurz", 160); got != "kurz" {
		t.Errorf("%q", got)
	}
}
