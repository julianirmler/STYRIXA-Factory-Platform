package seo

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Datenzugriff. Jede Anfrage liest aus SQLite (CGI: kein Cache als Wahrheit).

const maxRedirects = 2000

// inputError ist ein Eingabefehler; die Meldung geht so an den Kunden.
type inputError string

func (e inputError) Error() string { return string(e) }

// UserMessage implementiert core.UserMessager (Content-Import, T.1).
func (e inputError) UserMessage() string { return string(e) }

const (
	errRedirectChain = inputError("Ketten sind nicht erlaubt: Das Ziel wird selbst weitergeleitet. Bitte direkt auf das endgültige Ziel leiten.")
	errRedirectUsed  = inputError("Ketten sind nicht erlaubt: Eine andere Weiterleitung zeigt bereits auf diese Adresse.")
	errRedirectLoop  = inputError("Die alte Adresse und das Ziel sind identisch.")
	errRedirectDup   = inputError("Für diese alte Adresse gibt es schon eine Weiterleitung.")
	errRedirectMax   = inputError("Es sind höchstens 2000 Weiterleitungen möglich.")
	errRedirectGone  = inputError("Diese Weiterleitung gibt es nicht (mehr).")
)

type store struct {
	db  *sql.DB
	now func() time.Time
}

// pageMeta ist eine Zeile aus seo_page_meta.
type pageMeta struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	NoIndex     bool   `json:"noindex"`
}

// meta liefert die Werte zu einer Seite. Zeilen, die älter sind als die Seite,
// gehören zu einer gelöschten Seite mit derselben (neu vergebenen) ID.
func (s *store) meta(ctx context.Context, p core.PageRef) (pageMeta, bool, error) {
	var m pageMeta
	err := s.db.QueryRowContext(ctx, `SELECT title, description, noindex FROM seo_page_meta
		WHERE page_id = ? AND updated_at >= ?`, p.ID, p.CreatedAt.Unix()).Scan(&m.Title, &m.Description, &m.NoIndex)
	if errors.Is(err, sql.ErrNoRows) {
		return m, false, nil
	}
	return m, err == nil, err
}

// saveMeta speichert; ohne jeden Wert wird die Zeile gelöscht.
func (s *store) saveMeta(ctx context.Context, id int64, m pageMeta) error {
	if m == (pageMeta{}) {
		_, err := s.db.ExecContext(ctx, `DELETE FROM seo_page_meta WHERE page_id = ?`, id)
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO seo_page_meta (page_id, title, description, noindex, updated_at)
		VALUES (?, ?, ?, ?, ?) ON CONFLICT(page_id) DO UPDATE SET title = excluded.title,
		description = excluded.description, noindex = excluded.noindex, updated_at = excluded.updated_at`,
		id, m.Title, m.Description, m.NoIndex, s.now().Unix())
	return err
}

// metaTimes liefert page_id → updated_at, wahlweise nur für „nicht indexieren“.
func (s *store) metaTimes(ctx context.Context, onlyNoIndex bool) (map[int64]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT page_id, updated_at FROM seo_page_meta WHERE noindex = 1 OR NOT ?`, onlyNoIndex)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var id, at int64
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at
	}
	return out, rows.Err()
}

// pruneMeta löscht Zeilen ohne Seite und solche einer früheren Seite. Die
// Bedingung auf updated_at schützt Werte, die inzwischen neu gespeichert wurden.
func (s *store) pruneMeta(ctx context.Context, refs map[int64]core.PageRef) error {
	all, err := s.metaTimes(ctx, false)
	if err != nil {
		return err
	}
	for id, at := range all {
		if p, ok := refs[id]; ok && at >= p.CreatedAt.Unix() {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `DELETE FROM seo_page_meta WHERE page_id = ? AND updated_at = ?`, id, at); err != nil {
			return err
		}
	}
	return nil
}

// redirectRow ist eine Zeile aus seo_redirects.
type redirectRow struct {
	From, To string
	Hits     int64
	Created  string
}

func (s *store) redirects(ctx context.Context) ([]redirectRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT from_path, to_path, hits, created_at FROM seo_redirects ORDER BY from_path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []redirectRow
	for rows.Next() {
		var r redirectRow
		var at int64
		if err := rows.Scan(&r.From, &r.To, &r.Hits, &at); err != nil {
			return nil, err
		}
		r.Created = time.Unix(at, 0).Format("02.01.2006")
		out = append(out, r)
	}
	return out, rows.Err()
}

// redirect sucht das Ziel zu einem Pfad und zählt den Aufruf. Scheitert nur
// das Zählen, wird trotzdem weitergeleitet.
func (s *store) redirect(ctx context.Context, path string) (string, bool, error) {
	key := trimSlash(path)
	if key == "/" || len(key) > maxPath {
		return "", false, nil
	}
	var to string
	err := s.db.QueryRowContext(ctx, `SELECT to_path FROM seo_redirects WHERE from_path = ?`, key).Scan(&to)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE seo_redirects SET hits = hits + 1 WHERE from_path = ?`, key); err != nil {
		slog.Warn("seo: Weiterleitung nicht gezählt", "err", err)
	}
	return to, true, nil
}

func (s *store) hasRedirect(ctx context.Context, path string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM seo_redirects WHERE from_path = ?`, path).Scan(&n)
	return n > 0, err
}

// addRedirect legt eine Weiterleitung an – ohne Ketten und Schleifen. ownTo
// ist das Ziel als eigener Pfad (Vergleichsform), "" bei fremden Adressen.
func (s *store) addRedirect(ctx context.Context, from, to, ownTo string) error {
	if ownTo != "" && strings.EqualFold(from, ownTo) {
		return errRedirectLoop
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT from_path, to_path FROM seo_redirects`)
	if err != nil {
		return err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var f, t string
		if err := rows.Scan(&f, &t); err != nil {
			return err
		}
		n++
		switch {
		case strings.EqualFold(f, from):
			return errRedirectDup
		case ownTo != "" && strings.EqualFold(f, ownTo):
			return errRedirectChain
		case strings.EqualFold(pathOf(t), from):
			return errRedirectUsed
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if n >= maxRedirects {
		return errRedirectMax
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO seo_redirects (from_path, to_path, created_at) VALUES (?, ?, ?)`,
		from, to, s.now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *store) deleteRedirect(ctx context.Context, from string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM seo_redirects WHERE from_path = ?`, from)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		if err != nil {
			return err
		}
		return errRedirectGone
	}
	return nil
}
