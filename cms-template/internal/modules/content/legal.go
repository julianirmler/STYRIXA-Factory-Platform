package content

import (
	"context"
	"database/sql"
	"errors"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Pflichtseiten-Register (Session 5.1): Content implementiert
// core.LegalPages. Die Rechtstexte sind normale Seiten; jede veröffentlichte
// Fassung einer zugeordneten Seite landet in content_legal_versions und
// bleibt erhalten (R-SYS-2).

var (
	_ core.LegalPages = (*module)(nil)

	errLegalKind   = &InputError{Msg: "Unbekannte Art von Pflichtseite."}
	errLegalDelete = &InputError{Msg: "Diese Seite ist eine Pflichtseite oder war es: Ihre veröffentlichten Fassungen müssen erhalten bleiben. Bitte die Seite stattdessen bearbeiten oder unter „Rechtliches“ eine andere zuordnen."}
)

// recordLegalVersions trägt die veröffentlichte Revision von pageID für jede
// Art ein, der die Seite zugeordnet ist (nichts, wenn unveröffentlicht).
func recordLegalVersions(ctx context.Context, q querier, pageID, now int64) error {
	_, err := q.ExecContext(ctx, `INSERT OR IGNORE INTO content_legal_versions (revision_id, kind, page_id, published_at)
		SELECT p.published_revision_id, l.kind, p.id, ? FROM content_legal l JOIN content_pages p ON p.id = l.page_id
		WHERE p.id = ? AND p.published_revision_id IS NOT NULL`, now, pageID)
	return err
}

// hasLegalHistory: Seite ist zugeordnet oder hat veröffentlichte Rechtstext-Fassungen.
func hasLegalHistory(ctx context.Context, q querier, pageID int64) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM content_legal WHERE page_id = ?) +
		(SELECT COUNT(*) FROM content_legal_versions WHERE page_id = ?)`, pageID, pageID).Scan(&n)
	return n > 0, err
}

func publicPath(path string, home bool) string {
	if home {
		return "/"
	}
	return "/" + path
}

func (m *module) LegalPage(ctx context.Context, kind core.LegalKind) (core.LegalText, bool, error) {
	t := core.LegalText{Kind: kind}
	if m.st == nil {
		return t, false, nil
	}
	var path string
	var home bool
	err := m.st.db.QueryRowContext(ctx, `SELECT p.id, p.title, p.path, p.is_home, IFNULL(p.published_revision_id, 0)
		FROM content_legal l JOIN content_pages p ON p.id = l.page_id WHERE l.kind = ?`, string(kind)).
		Scan(&t.PageID, &t.Title, &path, &home, &t.RevisionID)
	if errors.Is(err, sql.ErrNoRows) {
		return t, false, nil
	}
	if err != nil {
		return t, false, err
	}
	t.Path = publicPath(path, home)
	return t, true, nil
}

func (m *module) Current(ctx context.Context, kind core.LegalKind) (core.LegalText, bool, error) {
	t := core.LegalText{Kind: kind}
	if m.st == nil {
		return t, false, nil
	}
	var path, format, body string
	var home bool
	err := m.st.db.QueryRowContext(ctx, `SELECT p.id, r.id, r.title, p.path, p.is_home, r.format, r.body
		FROM content_legal l JOIN content_pages p ON p.id = l.page_id
		JOIN content_revisions r ON r.id = p.published_revision_id
		WHERE l.kind = ? AND p.status = 'published'`, string(kind)).
		Scan(&t.PageID, &t.RevisionID, &t.Title, &path, &home, &format, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return t, false, nil
	}
	if err != nil {
		return t, false, err
	}
	t.Path = publicPath(path, home)
	if t.Body, err = Render(body, format); err != nil {
		return t, false, err
	}
	return t, true, nil
}

// Revision liefert eine bestimmte veröffentlichte Fassung eines Rechtstexts
// (aus content_legal_versions) samt gerendertem Text – für die
// Vertragsunterlagen einer Bestellung in der Fassung, die der Kunde gesehen
// hat (Session 5.6). Fassungen, die nie als Rechtstext veröffentlicht waren,
// gibt es hier nicht.
func (m *module) Revision(ctx context.Context, revisionID int64) (core.LegalText, bool, error) {
	var t core.LegalText
	if m.st == nil || revisionID <= 0 {
		return t, false, nil
	}
	var kind, path, format, body string
	var home bool
	err := m.st.db.QueryRowContext(ctx, `SELECT v.kind, p.id, r.id, r.title, p.path, p.is_home, r.format, r.body
		FROM content_legal_versions v JOIN content_revisions r ON r.id = v.revision_id
		JOIN content_pages p ON p.id = v.page_id WHERE v.revision_id = ? ORDER BY v.kind LIMIT 1`, revisionID).
		Scan(&kind, &t.PageID, &t.RevisionID, &t.Title, &path, &home, &format, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return t, false, nil
	}
	if err != nil {
		return t, false, err
	}
	t.Kind, t.Path = core.LegalKind(kind), publicPath(path, home)
	if t.Body, err = Render(body, format); err != nil {
		return t, false, err
	}
	return t, true, nil
}

func (m *module) LegalLinks(ctx context.Context) ([]core.LegalText, error) {
	if m.st == nil {
		return nil, nil
	}
	rows, err := m.st.db.QueryContext(ctx, `SELECT l.kind, p.id, p.published_revision_id, p.title, p.path, p.is_home
		FROM content_legal l JOIN content_pages p ON p.id = l.page_id WHERE p.status = 'published' ORDER BY l.kind`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []core.LegalText
	for rows.Next() {
		var t core.LegalText
		var kind, path string
		var home bool
		if err := rows.Scan(&kind, &t.PageID, &t.RevisionID, &t.Title, &path, &home); err != nil {
			return nil, err
		}
		t.Kind, t.Path = core.LegalKind(kind), publicPath(path, home)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (m *module) AssignLegal(ctx context.Context, kind core.LegalKind, pageID int64) (err error) {
	if _, ok := core.LegalKindByID(string(kind)); !ok {
		return errLegalKind
	}
	if m.st == nil {
		return errors.New("content: keine Datenbank")
	}
	tx, err := m.st.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx, &err)
	if pageID == 0 {
		if _, err = tx.ExecContext(ctx, `DELETE FROM content_legal WHERE kind = ?`, string(kind)); err != nil {
			return err
		}
		return tx.Commit()
	}
	if _, err = getPage(ctx, tx, pageID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO content_legal (kind, page_id) VALUES (?, ?)
		ON CONFLICT(kind) DO UPDATE SET page_id = excluded.page_id`, string(kind), pageID); err != nil {
		return err
	}
	if err = recordLegalVersions(ctx, tx, pageID, m.st.unix()); err != nil {
		return err
	}
	return tx.Commit()
}

func (m *module) CreateLegal(ctx context.Context, kind core.LegalKind, title, blocksJSON string, author int64) (int64, error) {
	if _, ok := core.LegalKindByID(string(kind)); !ok {
		return 0, errLegalKind
	}
	if m.st == nil {
		return 0, errors.New("content: keine Datenbank")
	}
	if err := Validate(blocksJSON, FormatBlocks, false); err != nil {
		return 0, err
	}
	id, err := m.st.create(ctx, title, 0, author)
	if err != nil {
		return 0, err
	}
	if _, _, err := m.st.saveDraft(ctx, id, draftSave{Title: title, Format: FormatBlocks, Body: blocksJSON, Author: author}); err != nil {
		return 0, err
	}
	return id, m.AssignLegal(ctx, kind, id)
}

func (m *module) LegalCandidates(ctx context.Context) ([]core.PageOption, error) {
	if m.st == nil {
		return nil, nil
	}
	ps, err := m.st.pages(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]core.PageOption, len(ps))
	for i, p := range ps {
		out[i] = core.PageOption{ID: p.ID, Title: p.Title, Path: publicPath(p.Path, p.IsHome), Published: p.Status == statusPublished}
	}
	return out, nil
}

func (m *module) HasPage(ctx context.Context, path string) (bool, error) {
	if m.st == nil {
		return false, nil
	}
	var n int
	err := m.st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM content_pages WHERE path = ? AND status = 'published'`, path).Scan(&n)
	return n > 0, err
}
