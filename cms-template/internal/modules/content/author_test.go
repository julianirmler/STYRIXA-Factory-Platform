package content

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Session 4.4: Autoren sehen und bearbeiten nur eigene Seiten und
// veröffentlichen nicht.
func TestAuthorOwnPagesOnly(t *testing.T) {
	e := newEnv(t)
	res, err := e.db.Exec(`INSERT INTO core_users (email, password_hash, role) VALUES ('autor@example.at', 'x', 'author')`)
	if err != nil {
		t.Fatal(err)
	}
	author, _ := res.LastInsertId()

	e.asEditor()
	foreign := e.create("Leistungen", 0)
	e.mustDraft(foreign, "Leistungen", para)
	e.mustPost(foreign, "publish")

	e.as, e.role = author, core.RoleAuthor
	own := e.create("Mein Beitrag", 0)
	e.mustDraft(own, "Mein Beitrag", para)

	w := e.get("/admin/content")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Mein Beitrag") || strings.Contains(w.Body.String(), "Leistungen") {
		t.Fatalf("Liste des Autors: %d\n%s", w.Code, w.Body)
	}
	for _, tc := range []struct {
		method, path string
	}{
		{"GET", fmt.Sprintf("/admin/content/pages/%d", foreign)},
		{"GET", fmt.Sprintf("/admin/content/pages/%d/preview", foreign)},
		{"POST", fmt.Sprintf("/admin/content/pages/%d/draft", foreign)},
		{"POST", fmt.Sprintf("/admin/content/pages/%d/settings", foreign)},
		{"POST", fmt.Sprintf("/admin/content/pages/%d/format", foreign)},
		{"POST", fmt.Sprintf("/admin/content/pages/%d/revisions/1/restore", foreign)},
	} {
		if w := e.do(tc.method, tc.path, "application/x-www-form-urlencoded", ""); w.Code != http.StatusNotFound {
			t.Errorf("%s %s (fremde Seite): %d", tc.method, tc.path, w.Code)
		}
	}
	for _, action := range []string{"publish", "unpublish", "delete"} {
		if w := e.post(own, action); w.Code != http.StatusForbidden {
			t.Errorf("Autor %s: %d", action, w.Code)
		}
	}
	if w := e.get(fmt.Sprintf("/admin/content/pages/%d", own)); w.Code != 200 || strings.Contains(w.Body.String(), "/publish") ||
		strings.Contains(w.Body.String(), `name="home"`) {
		t.Errorf("Editor-Seite des Autors zeigt Veröffentlichen/Startseite: %d", w.Code)
	}
	// Startseite lässt sich nicht setzen, fremde Elternseite nicht wählen.
	e.mustPost(own, "settings", "slug", "mein-beitrag", "parent_id", "0", "home", "1")
	if p, _ := e.m.st.page(t.Context(), own); p.IsHome {
		t.Error("Autor hat die Startseite gesetzt")
	}
	if w := e.post(own, "settings", "slug", "mein-beitrag", "parent_id", fmt.Sprint(foreign)); w.Code != http.StatusBadRequest {
		t.Errorf("fremde Elternseite: %d", w.Code)
	}
	if w := e.form("/admin/content/pages", "title", "Unterseite", "parent_id", fmt.Sprint(foreign)); w.Code != http.StatusBadRequest {
		t.Errorf("Anlegen unter fremder Seite: %d", w.Code)
	}

	// Nach dem Veröffentlichen durch die Redaktion: Adresse bleibt fest.
	e.asEditor()
	e.mustPost(own, "publish")
	e.as, e.role = author, core.RoleAuthor
	if w := e.post(own, "settings", "slug", "neu", "parent_id", "0"); w.Code != http.StatusForbidden {
		t.Errorf("Autor verschiebt veröffentlichte Seite: %d", w.Code)
	}
	e.mustPost(own, "settings", "slug", "mein-beitrag", "parent_id", "0")
	e.mustDraft(own, "Mein Beitrag, überarbeitet", para)

	// Redakteure sehen weiter alles.
	e.asEditor()
	if w := e.get("/admin/content"); !strings.Contains(w.Body.String(), "Leistungen") || !strings.Contains(w.Body.String(), "Mein Beitrag") {
		t.Error("Redakteur sieht nicht alle Seiten")
	}
}
