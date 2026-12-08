package content

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Abnahme Session 5.1: Pflichtseiten-Register und Versionierung (R-SYS-2).

func TestR_SYS_2_LegalVersions(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	e.m.st.now = func() time.Time { return now }

	// Vorlage aus dem Kern als Entwurf anlegen und zuordnen.
	tpl := core.WithdrawalTemplate(core.Operator{Name: "Huber <GmbH>"}, core.TemplateOptions{Goods: true, WithdrawURL: "/vertrag-widerrufen"})
	id, err := e.m.CreateLegal(ctx, core.LegalWithdrawal, "Widerrufsbelehrung", tpl, e.admin)
	if err != nil {
		t.Fatal(err)
	}
	lt, ok, err := e.m.LegalPage(ctx, core.LegalWithdrawal)
	if err != nil || !ok || lt.PageID != id || lt.RevisionID != 0 || lt.Path != "/widerrufsbelehrung" {
		t.Fatalf("Entwurf: %+v %v %v", lt, ok, err)
	}
	if _, ok, _ := e.m.Current(ctx, core.LegalWithdrawal); ok {
		t.Error("Entwurf gilt als aktuelle Fassung")
	}
	if links, _ := e.m.LegalLinks(ctx); len(links) != 0 {
		t.Errorf("Entwurf in Links: %v", links)
	}

	// Veröffentlichen → Fassung 1 festgehalten, Text gerendert und escaped.
	if w := e.form(fmt.Sprintf("/admin/content/pages/%d/publish", id)); w.Code != 303 {
		t.Fatalf("veröffentlichen: %d", w.Code)
	}
	v1, ok, err := e.m.Current(ctx, core.LegalWithdrawal)
	if err != nil || !ok || v1.RevisionID == 0 || !strings.Contains(string(v1.Body), "Huber &lt;GmbH&gt;") ||
		!strings.Contains(string(v1.Body), `<a href="/vertrag-widerrufen">`) {
		t.Fatalf("Fassung 1: %+v %v %v", v1, ok, err)
	}
	if links, _ := e.m.LegalLinks(ctx); len(links) != 1 || links[0].Path != "/widerrufsbelehrung" {
		t.Errorf("Links: %v", links)
	}
	// Pflichtseiten stehen im Footer, nicht im Hauptmenü.
	if menu, _ := e.m.Menu(ctx); len(menu) != 0 {
		t.Errorf("Pflichtseite im Menü: %v", menu)
	}

	// Auto-Save direkt danach überschreibt die veröffentlichte Fassung nicht –
	// auch nicht nach dem Zurückziehen (dann wäre sie nicht mehr PubRev).
	if w := e.form(fmt.Sprintf("/admin/content/pages/%d/unpublish", id)); w.Code != 303 {
		t.Fatal(w.Code)
	}
	a := e.save(id, "geändert", v1.RevisionID, true)
	if a.RevisionID == v1.RevisionID {
		t.Fatal("Auto-Save überschreibt eine veröffentlichte Rechtstext-Fassung")
	}
	e.form(fmt.Sprintf("/admin/content/pages/%d/publish", id))
	v2, _, _ := e.m.Current(ctx, core.LegalWithdrawal)
	if v2.RevisionID == v1.RevisionID || !strings.Contains(string(v2.Body), "geändert") {
		t.Fatalf("Fassung 2: %+v", v2)
	}
	var body string
	if err := e.db.QueryRow(`SELECT body FROM content_revisions WHERE id = ?`, v1.RevisionID).Scan(&body); err != nil || !strings.Contains(body, "Huber") {
		t.Fatalf("Fassung 1 verändert: %v", err)
	}
	// Revision liefert die alte Fassung samt Text (Vertragsunterlagen, 5.6),
	// aber nie eine Revision, die nicht als Rechtstext veröffentlicht war.
	if old, ok, err := e.m.Revision(ctx, v1.RevisionID); err != nil || !ok || old.Kind != core.LegalWithdrawal ||
		!strings.Contains(string(old.Body), "Huber &lt;GmbH&gt;") || strings.Contains(string(old.Body), "geändert") {
		t.Errorf("Revision(Fassung 1): %+v %v %v", old.Kind, ok, err)
	}
	if draft := e.save(id, "Entwurf", 0, false); draft.RevisionID == 0 {
		t.Fatal("Entwurf nicht gespeichert")
	} else if _, ok, _ := e.m.Revision(ctx, draft.RevisionID); ok {
		t.Error("unveröffentlichter Entwurf gilt als Rechtstext-Fassung")
	}

	// Aufräumen schont beide Fassungen, auch weit jenseits von 50 Revisionen.
	for i := 0; i < keepRevisions+5; i++ {
		now = now.Add(time.Hour)
		e.save(id, fmt.Sprint("Stand ", i), 0, false)
	}
	if _, err := e.m.st.prune(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = e.db.QueryRow(`SELECT COUNT(*) FROM content_revisions WHERE id IN (?, ?)`, v1.RevisionID, v2.RevisionID).Scan(&n)
	if n != 2 {
		t.Errorf("Fassungen aufgeräumt: %d von 2", n)
	}
	_ = e.db.QueryRow(`SELECT COUNT(*) FROM content_legal_versions WHERE page_id = ?`, id).Scan(&n)
	if n != 2 {
		t.Errorf("Versionen: %d", n)
	}

	// Löschen verboten – auch nach dem Lösen der Zuordnung.
	if err := e.m.AssignLegal(ctx, core.LegalWithdrawal, 0); err != nil {
		t.Fatal(err)
	}
	if w := e.form(fmt.Sprintf("/admin/content/pages/%d/delete", id)); w.Code == 303 || !strings.Contains(w.Body.String(), "Pflichtseite") {
		t.Errorf("Löschen: %d", w.Code)
	}
	if _, err := e.m.st.page(ctx, id); err != nil {
		t.Error("Pflichtseite gelöscht")
	}
	// Auch die Datenbank verweigert es (Fremdschlüssel).
	if _, err := e.db.Exec(`DELETE FROM content_pages WHERE id = ?`, id); err == nil {
		t.Error("DB löscht Seite mit Rechtstext-Fassungen")
	}
}

func TestLegalAssign(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := e.create("Allgemeine Geschäftsbedingungen", 0)
	e.mustDraft(id, "AGB", `{"type":"paragraph","data":{"text":"Text"}}`)
	e.form(fmt.Sprintf("/admin/content/pages/%d/publish", id))

	// Zuordnen einer schon veröffentlichten Seite hält die Fassung fest.
	if err := e.m.AssignLegal(ctx, core.LegalTerms, id); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = e.db.QueryRow(`SELECT COUNT(*) FROM content_legal_versions WHERE kind = 'agb' AND page_id = ?`, id).Scan(&n)
	if n != 1 {
		t.Errorf("Fassung beim Zuordnen: %d", n)
	}
	for _, tc := range []struct {
		kind core.LegalKind
		page int64
		ok   bool
	}{{"unbekannt", id, false}, {core.LegalTerms, 9999, false}, {core.LegalPrivacy, id, true}} {
		err := e.m.AssignLegal(ctx, tc.kind, tc.page)
		var um core.UserMessager
		if (err == nil) != tc.ok || (err != nil && !errors.As(err, &um)) {
			t.Errorf("%s/%d: %v", tc.kind, tc.page, err)
		}
	}
	if ok, _ := e.m.HasPage(ctx, "allgemeine-geschaeftsbedingungen"); !ok {
		t.Error("HasPage")
	}
	if c, _ := e.m.LegalCandidates(ctx); len(c) != 1 || !c[0].Published {
		t.Errorf("Kandidaten: %v", c)
	}
	// Ungültige Blöcke werden nicht angelegt.
	if _, err := e.m.CreateLegal(ctx, core.LegalTerms, "AGB", `{"blocks":[{"type":"raw","data":{"html":"<script>"}}]}`, e.admin); err == nil {
		t.Error("Raw-HTML in Vorlage angenommen")
	}
}
