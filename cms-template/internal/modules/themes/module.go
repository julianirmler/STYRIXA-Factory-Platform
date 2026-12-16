// Package themes ist Modul 07 (mod_themes): hochgeladene Themes nach
// Spezifikation v1 – ZIP-Prüfung, Ablage im Datenordner, Aktivierung und
// Rollback (Session 4.6). Es braucht das Design-Modul (Tokens, Schriften),
// wird nur über cmd/styrixa/mod_themes.go (//go:build mod_themes) importiert
// und kennt andere Module nur über Kern-Schnittstellen.
package themes

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

//go:embed migrations/*.sql
var migrations embed.FS

//go:embed templates/*.html
var templates embed.FS

// Hilfe-Artikel für den Lotsen (Session L.1).
//
//go:embed help/*.html
var help embed.FS

//go:embed static/*.js static/*.css
var static embed.FS

type module struct {
	d   core.Deps
	st  *store
	im  *importStore         // Content-Import (T.1)
	has func(id string) bool // Modul im Binary? (core.Has; in Tests ersetzt)
}

func (*module) ID() string         { return "themes" }
func (*module) Requires() []string { return []string{"design"} }
func (*module) Migrations() fs.FS {
	sub, _ := fs.Sub(migrations, "migrations")
	return sub
}

func (*module) Help() fs.FS {
	sub, _ := fs.Sub(help, "help")
	return sub
}

func (*module) HelpCategory() string { return "Themes und Content-Import" }

func (*module) Templates() fs.FS {
	sub, _ := fs.Sub(templates, "templates")
	return sub
}

func (*module) Assets() fs.FS {
	sub, _ := fs.Sub(static, "static")
	return sub
}

func (*module) AdminNav() []core.NavItem {
	return []core.NavItem{{Label: "Themes", Path: "/admin/themes", Icon: "layout-template", Order: 55}}
}

func (m *module) Mount(mux *http.ServeMux, d core.Deps) {
	m.d = d
	if d.DB != nil {
		m.st = &store{db: d.DB, dir: filepath.Join(d.DataDir, "themes"), now: time.Now}
		m.im = &importStore{db: d.DB, dir: filepath.Join(d.DataDir, "content-import"), now: time.Now}
	}
	// Alles nur für Admins (Standard des Kerns; adminOnly prüft zusätzlich).
	mux.HandleFunc("GET /admin/themes", m.adminOnly(m.home))
	mux.HandleFunc("GET /admin/themes/{$}", m.adminOnly(m.home))
	mux.HandleFunc("POST /admin/themes/upload", m.adminOnly(m.upload))
	mux.HandleFunc("POST /admin/themes/activate", m.adminOnly(m.activate))
	mux.HandleFunc("POST /admin/themes/rollback", m.adminOnly(m.rollback))
	mux.HandleFunc("POST /admin/themes/builtin", m.adminOnly(m.builtin))
	mux.HandleFunc("POST /admin/themes/delete", m.adminOnly(m.delete))
	mux.HandleFunc("GET /admin/themes/{id}/{version}/screenshot", m.adminOnly(m.screenshot))
	// Content-Import (Session T.1)
	mux.HandleFunc("GET /admin/themes/import", m.adminOnly(m.importHome))
	mux.HandleFunc("POST /admin/themes/import", m.adminOnly(m.importUpload))
	mux.HandleFunc("GET /admin/themes/import/{id}", m.adminOnly(m.importShow))
	mux.HandleFunc("POST /admin/themes/import/{id}/start", m.adminOnly(m.importStart))
	mux.HandleFunc("POST /admin/themes/import/{id}/discard", m.adminOnly(m.importDiscard))
	mux.HandleFunc("POST /admin/themes/import/{id}/step", m.adminOnly(m.importStep))
	mux.HandleFunc("GET /admin/themes/import/{id}/image/{seq}", m.adminOnly(m.importImageFile))
	mux.HandleFunc("POST /admin/themes/import/{id}/image/{seq}", m.adminOnly(m.importImage))
	mux.HandleFunc("POST /admin/themes/import/{id}/undo", m.adminOnly(m.importUndo))
	// Öffentlich: nur Dateien unter assets/ (Templates und theme.json nie).
	mux.HandleFunc("GET /theme/{id}/{version}/{file...}", m.serveAsset)
}

func init() { core.Register(&module{}) }

// ---------- core.ThemeSource ----------

// ActiveTheme liest pro Anfrage aus Settings und DB, welches Theme aktiv ist
// (CGI: kein Zustand im Speicher als Wahrheit). Der Key enthält den
// Upload-Zeitpunkt: eine gelöschte und neu hochgeladene Version wird neu
// geparst.
func (m *module) ActiveTheme(ctx context.Context) (core.ActiveTheme, bool, error) {
	if m.st == nil || m.d.Settings == nil {
		return core.ActiveTheme{}, false, nil
	}
	raw, err := m.d.Settings.Get(ctx, keyActive)
	if err != nil || raw == "" {
		return core.ActiveTheme{}, false, err
	}
	r, ok := parseRef(raw)
	if !ok {
		slog.Warn("themes: ungültiger Wert für das aktive Theme")
		return core.ActiveTheme{}, false, nil
	}
	i, ok, err := m.st.get(ctx, r)
	if err != nil || !ok {
		if err == nil {
			slog.Warn("themes: aktives Theme ist nicht installiert", "theme", raw)
		}
		return core.ActiveTheme{}, false, err
	}
	dir := m.st.versionDir(r)
	at := core.ActiveTheme{
		Key:       r.String() + "@" + i.UploadedAt.Format(time.RFC3339),
		ID:        r.ID,
		Name:      i.Name,
		Templates: os.DirFS(filepath.Join(dir, "templates")),
		Asset: assetFunc(r, func(name string) bool {
			st, err := os.Lstat(filepath.Join(dir, "assets", filepath.FromSlash(name)))
			return err == nil && st.Mode().IsRegular()
		}),
	}
	if i.Tokens != "" {
		var t core.ThemeTokens
		if json.Unmarshal([]byte(i.Tokens), &t) == nil {
			at.Tokens = &t
		}
	}
	return at, true, nil
}

// ---------- Auslieferung ----------

func (m *module) serveAsset(w http.ResponseWriter, r *http.Request) {
	id, version, file := r.PathValue("id"), r.PathValue("version"), r.PathValue("file")
	ext := strings.ToLower(path.Ext(file))
	ctype, ok := allowedExt[ext]
	if m.st == nil || !ok || ext == ".html" || !idRE().MatchString(id) || !versionRE().MatchString(version) || checkPath(file) != nil {
		http.NotFound(w, r)
		return
	}
	_, ok, err := m.st.get(r.Context(), ref{id, version})
	if err != nil {
		slog.Error("themes: Auslieferung", "err", err)
		http.Error(w, "Interner Fehler.", http.StatusInternalServerError)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	csp := "default-src 'none'; sandbox"
	if ext == ".svg" {
		csp = "default-src 'none'; style-src 'unsafe-inline'; sandbox"
	}
	serveFile(w, r, filepath.Join(m.st.versionDir(ref{id, version}), "assets", filepath.FromSlash(file)), ctype, csp,
		"public, max-age=31536000, immutable") // Version im Pfad, unveränderlich
}

// serveFile liefert eine reguläre Datei mit festen Headern (Phasenregel).
func serveFile(w http.ResponseWriter, r *http.Request, p, ctype, csp, cache string) {
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		slog.Error("themes: Datei nicht lesbar", "err", err)
		http.Error(w, "Interner Fehler.", http.StatusInternalServerError)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", csp)
	h.Set("Cache-Control", cache)
	http.ServeContent(w, r, "", st.ModTime(), f)
}
