package content

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Zahlen und Aufgaben für die Admin-Übersicht (Session D.1):
// core.PageStats und core.TaskSource.

// Seitenstatus in der Liste.
const (
	stPublished = "published" // veröffentlicht, Entwurf = veröffentlichte Fassung
	stDraft     = "draft"     // nie veröffentlicht (oder zurückgezogen)
	stPending   = "pending"   // veröffentlicht, neuere Revision noch nicht veröffentlicht
)

// pageState ergänzt eine Seite um Listen-Angaben: neueste Revision und Pflichtseite.
type pageState struct {
	page
	LatestRev int64
	Legal     bool
	Imported  bool // aus einem Content-Paket (T.1)
}

func (p pageState) state() string {
	switch {
	case p.Status != statusPublished:
		return stDraft
	case p.LatestRev > p.PubRev:
		return stPending
	}
	return stPublished
}

// pageStates liefert alle Seiten (nach Pfad) mit Status-Angaben in einer Abfrage.
func (s *store) pageStates(ctx context.Context) ([]pageState, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+pageCols+`,
		IFNULL((SELECT MAX(r.id) FROM content_revisions r WHERE r.page_id = content_pages.id), 0),
		EXISTS (SELECT 1 FROM content_legal l WHERE l.page_id = content_pages.id), imported
		FROM content_pages ORDER BY path COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []pageState
	for rows.Next() {
		var p pageState
		if err := rows.Scan(&p.ID, &p.ParentID, &p.Slug, &p.Path, &p.Title, &p.Status, &p.IsHome, &p.PubRev,
			&p.UpdatedAt, &p.OwnerID, &p.LatestRev, &p.Legal, &p.Imported); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PageCounts implementiert core.PageStats.
func (m *module) PageCounts(ctx context.Context) (core.PageCounts, error) {
	var c core.PageCounts
	if m.st == nil {
		return c, nil
	}
	err := m.st.db.QueryRowContext(ctx, `SELECT
		IFNULL(SUM(status = 'published'), 0), IFNULL(SUM(status <> 'published'), 0) FROM content_pages`).
		Scan(&c.Published, &c.Drafts)
	return c, err
}

// RecentPages implementiert core.PageStats.
func (m *module) RecentPages(ctx context.Context, n int) ([]core.RecentPage, error) {
	if m.st == nil {
		return nil, nil
	}
	rows, err := m.st.db.QueryContext(ctx, `SELECT id, title, updated_at FROM content_pages
		ORDER BY updated_at DESC, id DESC LIMIT ?`, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []core.RecentPage
	for rows.Next() {
		var id, at int64
		var title string
		if err := rows.Scan(&id, &title, &at); err != nil {
			return nil, err
		}
		out = append(out, core.RecentPage{Title: title, Link: pageURL(id), Changed: time.Unix(at, 0)})
	}
	return out, rows.Err()
}

// maxAnswerTasks: so viele Seiten ohne Kurzantwort werden einzeln genannt.
const maxAnswerTasks = 3

// Tasks implementiert core.TaskSource: wartende Entwürfe (ab Redakteur, sie
// dürfen veröffentlichen) und veröffentlichte Block-Seiten ohne
// Answer-First-Block (GEO, Session 4.3; für alle, die Seiten bearbeiten).
func (m *module) Tasks(ctx context.Context, role string) ([]core.Task, error) {
	if m.st == nil || !core.RoleAtLeast(role, core.RoleAuthor) {
		return nil, nil
	}
	var out []core.Task
	if core.RoleAtLeast(role, core.RoleEditor) {
		var n int
		var last int64
		if err := m.st.db.QueryRowContext(ctx, `SELECT COUNT(*), IFNULL(MAX(p.updated_at), 0) FROM content_pages p
			WHERE p.status <> 'published' OR
			(SELECT MAX(r.id) FROM content_revisions r WHERE r.page_id = p.id) > p.published_revision_id`).Scan(&n, &last); err != nil {
			return nil, err
		}
		if n > 0 {
			title := "1 Entwurf wartet"
			if n > 1 {
				title = strconv.Itoa(n) + " Entwürfe warten"
			}
			out = append(out, core.Task{Title: title, Level: core.TaskInfo, Icon: "clock",
				Text: "Zuletzt bearbeitet " + core.RelativeDay(time.Unix(last, 0), time.Now()) + ".",
				Link: "/admin/content?status=entwurf"})
		}
	}

	// Autoren sehen nur eigene Seiten (wie in der Liste).
	var owner int64 = -1
	if !core.RoleAtLeast(role, core.RoleEditor) {
		uid, ok := core.CurrentUser(ctx)
		if !ok {
			return out, nil
		}
		owner = uid
	}
	rows, err := m.st.db.QueryContext(ctx, `SELECT p.id, p.title, r.body FROM content_pages p
		JOIN content_revisions r ON r.id = p.published_revision_id
		WHERE p.status = 'published' AND r.format = 'blocks'
		AND NOT EXISTS (SELECT 1 FROM content_legal l WHERE l.page_id = p.id)
		AND (? = -1 OR p.owner_id = ?)
		ORDER BY p.is_home DESC, p.path COLLATE NOCASE`, owner, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var missing []core.Task
	for rows.Next() {
		var id int64
		var title, body string
		if err := rows.Scan(&id, &title, &body); err != nil {
			return nil, err
		}
		if !hasAnswer(body) {
			missing = append(missing, core.Task{Title: "„" + title + "“ ohne Kurzantwort", Level: core.TaskInfo,
				Text: "Ein Answer-First-Block hilft bei KI-Suchen.", Link: pageURL(id), Icon: "file-text"})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(missing) > maxAnswerTasks {
		missing = []core.Task{{Title: strconv.Itoa(len(missing)) + " Seiten ohne Kurzantwort", Level: core.TaskInfo,
			Text: "Ein Answer-First-Block hilft bei KI-Suchen.", Link: "/admin/content?status=veroeffentlicht", Icon: "file-text"}}
	}
	return append(out, missing...), nil
}

// hasAnswer meldet, ob ein Editor.js-Inhalt einen Answer-First-Block hat.
// Kaputtes JSON gilt als „hat einen“ – dazu gibt es keine sinnvolle Aufgabe.
func hasAnswer(body string) bool {
	var doc struct {
		Blocks []struct {
			Type string `json:"type"`
		} `json:"blocks"`
	}
	if json.Unmarshal([]byte(body), &doc) != nil {
		return true
	}
	for _, b := range doc.Blocks {
		if b.Type == "answer" {
			return true
		}
	}
	return false
}
