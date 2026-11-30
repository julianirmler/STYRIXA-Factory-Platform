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
	if m.st == nil || !strings.HasPrefix(path, "/") {
		return core.Meta{}, false, nil
	}
	var x published
	var ok, redirect bool
	var err error
	if path == "/" {
		x, ok, err = m.st.home(ctx)
	} else if p := path[1:]; plausiblePath(p) {
		x, redirect, ok, err = m.st.lookup(ctx, p)
		ok = ok && !redirect && !x.IsHome
	}
	if err != nil || !ok {
		return core.Meta{}, false, err
	}
	return core.Meta{ID: x.ID, Title: x.RevTitle, Description: summary(x.Body, x.Format),
		CreatedAt: time.Unix(x.CreatedAt, 0), UpdatedAt: time.Unix(x.SavedAt, 0)}, true, nil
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
