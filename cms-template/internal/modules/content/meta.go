package content

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Metadaten für Kern und SEO-Modul (Session 4.2): core.PageMeta,
// core.SitemapSource, core.PageLister.

const maxDescription = 160 // Zeichen; länger kürzen Suchmaschinen ohnehin

// PageMeta implementiert core.PageMeta. Die Kurzbeschreibung ist die Antwort
// des ersten Answer-First-Blocks der veröffentlichten Fassung.
func (m *module) PageMeta(ctx context.Context, path string) (core.Meta, bool, error) {
	x, ok, err := m.publishedAt(ctx, path)
	if err != nil || !ok {
		return core.Meta{}, false, err
	}
	return metaOf(x), true, nil
}

// StructuredData implementiert core.StructuredData: Metadaten und die Fragen
// aus FAQ- und Antwort-Blöcken, genau wie sie auf der Seite stehen.
func (m *module) StructuredData(ctx context.Context, path string) (core.PageData, bool, error) {
	x, ok, err := m.publishedAt(ctx, path)
	if err != nil || !ok {
		return core.PageData{}, false, err
	}
	d := core.PageData{Meta: metaOf(x), Home: x.IsHome}
	if x.Format == FormatBlocks {
		r, err := RenderPage(x.Body, x.Format)
		if err != nil {
			return core.PageData{}, false, err
		}
		for _, f := range r.FAQ {
			d.FAQ = append(d.FAQ, core.QA{Question: f.Question, Answer: f.Answer})
		}
	}
	return d, true, nil
}

// publishedAt liefert die veröffentlichte Seite unter genau diesem kanonischen
// Pfad (mit führendem „/“) – keine Weiterleitungen.
func (m *module) publishedAt(ctx context.Context, path string) (x published, ok bool, err error) {
	if m.st == nil || !strings.HasPrefix(path, "/") {
		return x, false, nil
	}
	var redirect bool
	if path == "/" {
		x, ok, err = m.st.home(ctx)
	} else if p := path[1:]; plausiblePath(p) {
		x, redirect, ok, err = m.st.lookup(ctx, p)
		ok = ok && !redirect && !x.IsHome
	}
	return x, ok && err == nil, err
}

func metaOf(x published) core.Meta {
	return core.Meta{ID: x.ID, Title: x.RevTitle, Description: summary(x.Body, x.Format),
		CreatedAt: time.Unix(x.CreatedAt, 0), UpdatedAt: time.Unix(x.SavedAt, 0)}
}

// summary: Kurzantwort des ersten Antwort-Blocks als Text, höchstens
// maxDescription Zeichen; "" ohne einen solchen Block.
func summary(body, format string) string {
	if format != FormatBlocks {
		return ""
	}
	doc, err := parseDoc(body)
	if err != nil {
		return ""
	}
	for _, b := range doc.Blocks {
		if b.Type != "answer" {
			continue
		}
		v, err := decodeBlock(b)
		if d, ok := v.(answerData); ok && err == nil {
			br := strings.ReplaceAll(SanitizeInline(d.Answer), "<br>", " ")
			return shorten(strings.Join(strings.Fields(plainText(br)), " "), maxDescription)
		}
	}
	return ""
}

// shorten kürzt s an einer Wortgrenze auf höchstens n Zeichen (mit „…“).
func shorten(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	cut := string([]rune(s)[:n-1])
	if i := strings.LastIndexByte(cut, ' '); i > len(cut)/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:–-") + "…"
}

// SitemapEntries implementiert core.SitemapSource: alle veröffentlichten Seiten.
func (m *module) SitemapEntries(ctx context.Context) ([]core.SitemapEntry, error) {
	if m.st == nil {
		return nil, nil
	}
	rows, err := m.st.db.QueryContext(ctx, `SELECT p.id, p.path, p.is_home, p.created_at, r.saved_at
		FROM content_pages p JOIN content_revisions r ON r.id = p.published_revision_id
		WHERE p.status = 'published' ORDER BY p.is_home DESC, p.path COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []core.SitemapEntry
	for rows.Next() {
		var e core.SitemapEntry
		var home bool
		var created, saved int64
		if err := rows.Scan(&e.PageID, &e.Path, &home, &created, &saved); err != nil {
			return nil, err
		}
		e.Path = "/" + e.Path
		if home {
			e.Path = "/"
		}
		e.CreatedAt, e.UpdatedAt = time.Unix(created, 0), time.Unix(saved, 0)
		out = append(out, e)
	}
	return out, rows.Err()
}

// PageRefs implementiert core.PageLister: alle Seiten, auch Entwürfe.
func (m *module) PageRefs(ctx context.Context) ([]core.PageRef, error) {
	if m.st == nil {
		return nil, nil
	}
	rows, err := m.st.db.QueryContext(ctx, `SELECT id, created_at FROM content_pages`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []core.PageRef
	for rows.Next() {
		var r core.PageRef
		var created int64
		if err := rows.Scan(&r.ID, &created); err != nil {
			return nil, err
		}
		r.CreatedAt = time.Unix(created, 0)
		out = append(out, r)
	}
	return out, rows.Err()
}

// Menu implementiert core.MenuSource (Session 4.5, Nutzerentscheidung
// 02.12.2026): oberste veröffentlichte Seiten ohne die Startseite in
// Anlage-Reihenfolge, darunter ihre veröffentlichten direkten Unterseiten.
// Titel ist der der veröffentlichten Fassung.
func (m *module) Menu(ctx context.Context) ([]core.MenuItem, error) {
	if m.st == nil {
		return nil, nil
	}
	rows, err := m.st.db.QueryContext(ctx, `SELECT p.id, IFNULL(p.parent_id, 0), p.path, r.title
		FROM content_pages p JOIN content_revisions r ON r.id = p.published_revision_id
		WHERE p.status = 'published' AND p.is_home = 0
			AND p.id NOT IN (SELECT page_id FROM content_legal) -- Pflichtseiten stehen im Footer (5.1)
			AND (p.parent_id IS NULL OR p.parent_id IN (
			SELECT id FROM content_pages WHERE parent_id IS NULL AND status = 'published' AND is_home = 0))
		ORDER BY p.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var top []core.MenuItem
	index := map[int64]int{} // Seiten-ID → Position in top
	type child struct {
		parent int64
		item   core.MenuItem
	}
	var children []child
	for rows.Next() {
		var id, parent int64
		var path, title string
		if err := rows.Scan(&id, &parent, &path, &title); err != nil {
			return nil, err
		}
		it := core.MenuItem{Title: title, URL: "/" + path}
		if parent == 0 {
			index[id] = len(top)
			top = append(top, it)
		} else {
			children = append(children, child{parent, it})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, c := range children {
		if i, ok := index[c.parent]; ok {
			top[i].Children = append(top[i].Children, c.item)
		}
	}
	return top, nil
}
