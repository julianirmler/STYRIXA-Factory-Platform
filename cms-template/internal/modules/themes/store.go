package themes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Schlüssel in core_settings: „<id>@<version>“ oder leer (= eingebautes Layout
// des Design-Moduls).
const (
	keyActive   = "themes.active"
	keyPrevious = "themes.previous"
)

var refRE = regexp.MustCompile(`^([a-z0-9][a-z0-9-]{1,40})@([0-9A-Za-z.-]{5,40})$`)

// ref ist eine installierte Version.
type ref struct{ ID, Version string }

func (r ref) String() string {
	if r.ID == "" {
		return ""
	}
	return r.ID + "@" + r.Version
}

func parseRef(s string) (ref, bool) {
	m := refRE.FindStringSubmatch(s)
	if m == nil || !versionRE.MatchString(m[2]) {
		return ref{}, false
	}
	return ref{m[1], m[2]}, true
}

// installed ist eine Zeile aus themes_installed.
type installed struct {
	ID, Version, Name, Type, Description, Author string
	Files                                        int
	Bytes                                        int64
	Screenshot                                   string // Dateiname im Theme-Ordner oder leer
	Tokens                                       string // geprüfter JSON-Wert (core.ThemeTokens) oder leer
	UploadedAt                                   time.Time
}

func (i installed) Ref() ref { return ref{i.ID, i.Version} }

type store struct {
	db  *sql.DB
	dir string // <data>/themes
	now func() time.Time
}

func (s *store) versionDir(r ref) string { return filepath.Join(s.dir, r.ID, r.Version) }

const cols = `id, version, name, type, description, author, files, bytes, screenshot, tokens, uploaded_at`

func scan(sc interface{ Scan(...any) error }) (installed, error) {
	var i installed
	var at string
	err := sc.Scan(&i.ID, &i.Version, &i.Name, &i.Type, &i.Description, &i.Author, &i.Files, &i.Bytes, &i.Screenshot, &i.Tokens, &at)
	i.UploadedAt, _ = time.Parse(time.RFC3339, at)
	return i, err
}

func (s *store) get(ctx context.Context, r ref) (installed, bool, error) {
	i, err := scan(s.db.QueryRowContext(ctx, `SELECT `+cols+` FROM themes_installed WHERE id = ? AND version = ?`, r.ID, r.Version))
	if errors.Is(err, sql.ErrNoRows) {
		return installed{}, false, nil
	}
	return i, err == nil, err
}

func (s *store) list(ctx context.Context) ([]installed, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+cols+` FROM themes_installed ORDER BY name COLLATE NOCASE, id, uploaded_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []installed
	for rows.Next() {
		i, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// install schreibt die geprüften Dateien atomar nach <data>/themes/<id>/<version>/
// (temporärer Ordner + Rename) und führt danach den Template-Probelauf aus.
// Scheitert etwas, bleibt nichts zurück.
func (s *store) install(ctx context.Context, p *pkg, userID int64) (installed, error) {
	r := ref{p.m.ID, p.m.Version}
	if _, ok, err := s.get(ctx, r); err != nil {
		return installed{}, err
	} else if ok {
		return installed{}, fail("Version %s von „%s“ ist schon installiert. Bitte die Version in theme.json erhöhen.", r.Version, r.ID)
	}
	if err := os.MkdirAll(filepath.Join(s.dir, r.ID), 0o700); err != nil {
		return installed{}, err
	}
	final := s.versionDir(r)
	if _, err := os.Lstat(final); err == nil {
		// Ordner ohne DB-Zeile (z. B. abgebrochene Löschung): ersetzen.
		if err := os.RemoveAll(final); err != nil {
			return installed{}, err
		}
	}
	tmp, err := os.MkdirTemp(filepath.Join(s.dir, r.ID), ".upload-*")
	if err != nil {
		return installed{}, err
	}
	cleanup := func() { os.RemoveAll(tmp) }
	for rel, b := range p.files {
		dst := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			cleanup()
			return installed{}, err
		}
		if err := os.WriteFile(dst, b, 0o600); err != nil {
			cleanup()
			return installed{}, err
		}
	}
	asset := assetFunc(r, func(name string) bool { _, ok := p.files["assets/"+name]; return ok })
	if err := core.CheckTheme(os.DirFS(filepath.Join(tmp, "templates")), asset); err != nil {
		cleanup()
		var te core.ThemeError
		if errors.As(err, &te) {
			return installed{}, inputError(te.Error())
		}
		return installed{}, err
	}
	if err := os.Rename(tmp, final); err != nil {
		cleanup()
		return installed{}, err
	}
	i := installed{ID: r.ID, Version: r.Version, Name: p.m.Name, Type: p.m.Type, Description: strings.TrimSpace(p.m.Description),
		Author: strings.TrimSpace(p.m.Author), Files: len(p.files), Bytes: p.bytes, UploadedAt: s.now().UTC().Truncate(time.Second)}
	for _, f := range []string{"screenshot.webp", "screenshot.png", "screenshot.jpg"} {
		if p.files[f] != nil {
			i.Screenshot = f
			break
		}
	}
	if p.tokens != nil {
		b, _ := json.Marshal(p.tokens)
		i.Tokens = string(b)
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO themes_installed (`+cols+`, uploaded_by) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		i.ID, i.Version, i.Name, i.Type, i.Description, i.Author, i.Files, i.Bytes, i.Screenshot, i.Tokens,
		i.UploadedAt.Format(time.RFC3339), sql.NullInt64{Int64: userID, Valid: userID != 0})
	if err != nil {
		os.RemoveAll(final)
		return installed{}, err
	}
	return i, nil
}

// remove löscht Zeile und Ordner (erst die Zeile: ohne sie liefert nichts
// mehr Dateien aus, ein Rest auf der Platte schadet nicht).
func (s *store) remove(ctx context.Context, r ref) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM themes_installed WHERE id = ? AND version = ?`, r.ID, r.Version); err != nil {
		return err
	}
	if err := os.RemoveAll(s.versionDir(r)); err != nil {
		return fmt.Errorf("themes: Ordner nicht gelöscht: %w", err)
	}
	os.Remove(filepath.Join(s.dir, r.ID)) // nur wenn leer
	return nil
}

// assetFunc bildet „css/theme.css“ auf /theme/<id>/<version>/css/theme.css ab,
// wenn exists die Datei kennt. Relative Verweise im CSS (../fonts/…) bleiben
// so gültig.
func assetFunc(r ref, exists func(string) bool) func(string) (string, error) {
	return func(name string) (string, error) {
		if checkPath(name) != nil || !exists(name) {
			return "", fmt.Errorf("asset: Datei assets/%s gibt es im Theme nicht", name)
		}
		return "/theme/" + r.ID + "/" + r.Version + "/" + name, nil
	}
}
