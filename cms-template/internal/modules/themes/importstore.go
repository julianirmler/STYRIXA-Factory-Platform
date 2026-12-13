package themes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Speicher für Content-Importe (Session T.1). Jede Anfrage liest den Stand
// aus der Datenbank (CGI); Bild-Originale liegen bis zum Ende im Datenordner.

const (
	imStatusChecked = "checked"
	imStatusRunning = "running"
	imStatusDone    = "done"
	imStatusUndone  = "undone"

	itemPending = "pending"
	itemDone    = "done"
	itemSkipped = "skipped"
	itemRemoved = "removed"
	itemKept    = "kept"

	pageSeqBase = 100
)

type importStore struct {
	db  *sql.DB
	dir string // <data>/content-import
	now func() time.Time
}

type importRow struct {
	ID                    int64
	Name, Version, Status string
	Warnings, Result      []string
	CreatedAt             time.Time
	FinishedAt, UndoneAt  string
}

type importItem struct {
	Seq                     int
	Kind, Source, Title     string
	Slug                    string
	ParentSeq               int
	Home                    bool
	Body, SEOTitle, SEODesc string
	Alt, Folder             string
	Decorative              bool
	State                   string
	TargetID, TargetRev     int64
	Target                  string
}

var errImportNotFound = inputError("Diesen Import gibt es nicht (mehr).")

func (s *importStore) time() string { return s.now().UTC().Format(time.RFC3339) }

func (s *importStore) fileDir(id int64) string {
	return filepath.Join(s.dir, strconv.FormatInt(id, 10))
}

// imageFile: Original eines Bilds (Nummer + Endung).
func (s *importStore) imageFile(id int64, it importItem) string {
	ext := strings.ToLower(path.Ext(it.Source))
	return filepath.Join(s.fileDir(id), strconv.Itoa(it.Seq)+ext)
}

// create legt einen geprüften Import an: Zeilen und Bild-Originale.
func (s *importStore) create(ctx context.Context, p *cpkg, userID int64) (id int64, err error) {
	warn, _ := json.Marshal(nonNil(p.Warnings))
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			tx.Rollback()
			if id != 0 {
				os.RemoveAll(s.fileDir(id))
			}
		}
	}()
	var uid any
	if userID != 0 {
		uid = userID
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO themes_imports (name, version, status, warnings, created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`, p.Name, p.Version, imStatusChecked, string(warn), uid, s.time())
	if err != nil {
		return 0, err
	}
	if id, err = res.LastInsertId(); err != nil {
		return 0, err
	}
	if err = os.MkdirAll(s.fileDir(id), 0o700); err != nil {
		return id, err
	}
	for i, img := range p.Images {
		it := importItem{Seq: i, Kind: "image", Source: img.File, Title: img.Name, Alt: img.Alt, Folder: img.Folder,
			Decorative: img.Decorative || img.Alt == ""}
		if err = insertItem(ctx, tx, id, it); err != nil {
			return id, err
		}
		if err = os.WriteFile(s.imageFile(id, it), img.Data, 0o600); err != nil {
			return id, err
		}
	}
	for i, pg := range p.Pages {
		parent := -1
		if pg.Parent >= 0 {
			parent = pageSeqBase + pg.Parent
		}
		it := importItem{Seq: pageSeqBase + i, Kind: "page", Source: pg.File, Title: pg.Title, Slug: pg.Slug,
			ParentSeq: parent, Home: pg.Home, Body: pg.Body, SEOTitle: pg.SEOTitle, SEODesc: pg.SEODesc}
		if err = insertItem(ctx, tx, id, it); err != nil {
			return id, err
		}
	}
	return id, tx.Commit()
}

func insertItem(ctx context.Context, tx *sql.Tx, id int64, it importItem) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO themes_import_items (import_id, seq, kind, source, title, slug, parent_seq,
		home, body, seo_title, seo_desc, alt, decorative, folder) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, it.Seq, it.Kind, it.Source, it.Title, it.Slug, it.ParentSeq, it.Home, it.Body, it.SEOTitle, it.SEODesc,
		it.Alt, it.Decorative, it.Folder)
	return err
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (s *importStore) get(ctx context.Context, id int64) (importRow, error) {
	var r importRow
	var warn, result, created string
	err := s.db.QueryRowContext(ctx, `SELECT id, name, version, status, warnings, result, created_at, finished_at, undone_at
		FROM themes_imports WHERE id = ?`, id).Scan(&r.ID, &r.Name, &r.Version, &r.Status, &warn, &result, &created, &r.FinishedAt, &r.UndoneAt)
	if errors.Is(err, sql.ErrNoRows) {
		return r, errImportNotFound
	}
	if err != nil {
		return r, err
	}
	_ = json.Unmarshal([]byte(warn), &r.Warnings)
	_ = json.Unmarshal([]byte(result), &r.Result)
	r.CreatedAt, _ = time.Parse(time.RFC3339, created)
	return r, nil
}

func (s *importStore) list(ctx context.Context) ([]importRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM themes_imports ORDER BY id DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]importRow, 0, len(ids))
	for _, id := range ids {
		r, err := s.get(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

const itemCols = `seq, kind, source, title, slug, parent_seq, home, body, seo_title, seo_desc, alt, decorative, folder,
	state, target_id, target_rev, target`

func scanItem(sc interface{ Scan(...any) error }) (importItem, error) {
	var it importItem
	err := sc.Scan(&it.Seq, &it.Kind, &it.Source, &it.Title, &it.Slug, &it.ParentSeq, &it.Home, &it.Body, &it.SEOTitle,
		&it.SEODesc, &it.Alt, &it.Decorative, &it.Folder, &it.State, &it.TargetID, &it.TargetRev, &it.Target)
	return it, err
}

func (s *importStore) items(ctx context.Context, id int64) ([]importItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+itemCols+` FROM themes_import_items WHERE import_id = ? ORDER BY seq`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []importItem
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *importStore) item(ctx context.Context, id int64, seq int) (importItem, error) {
	it, err := scanItem(s.db.QueryRowContext(ctx, `SELECT `+itemCols+` FROM themes_import_items WHERE import_id = ? AND seq = ?`, id, seq))
	if errors.Is(err, sql.ErrNoRows) {
		return it, errImportNotFound
	}
	return it, err
}

// setItem speichert Zustand und Ziel eines Bestandteils.
func (s *importStore) setItem(ctx context.Context, id int64, it importItem) error {
	_, err := s.db.ExecContext(ctx, `UPDATE themes_import_items SET state = ?, target_id = ?, target_rev = ?, target = ?
		WHERE import_id = ? AND seq = ?`, it.State, it.TargetID, it.TargetRev, it.Target, id, it.Seq)
	return err
}

// setStatus wechselt den Status nur vom erwarteten Stand aus (doppelte Klicks).
func (s *importStore) setStatus(ctx context.Context, id int64, from, to string) (bool, error) {
	col := ""
	switch to {
	case imStatusDone:
		col = ", finished_at = ?"
	case imStatusUndone:
		col = ", undone_at = ?"
	}
	args := []any{to}
	if col != "" {
		args = append(args, s.time())
	}
	args = append(args, id, from)
	res, err := s.db.ExecContext(ctx, `UPDATE themes_imports SET status = ?`+col+` WHERE id = ? AND status = ?`, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *importStore) addResult(ctx context.Context, id int64, msgs ...string) error {
	if len(msgs) == 0 {
		return nil
	}
	r, err := s.get(ctx, id)
	if err != nil {
		return err
	}
	b, _ := json.Marshal(append(nonNil(r.Result), msgs...))
	_, err = s.db.ExecContext(ctx, `UPDATE themes_imports SET result = ? WHERE id = ?`, string(b), id)
	return err
}

// discard löscht einen noch nicht gestarteten Import samt Dateien.
func (s *importStore) discard(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM themes_imports WHERE id = ? AND status = ?`, id, imStatusChecked)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return inputError("Dieser Import wurde schon gestartet und kann nicht mehr verworfen werden.")
	}
	return os.RemoveAll(s.fileDir(id))
}

// cleanup entfernt die Bild-Originale nach dem Import.
func (s *importStore) cleanup(id int64) error { return os.RemoveAll(s.fileDir(id)) }
