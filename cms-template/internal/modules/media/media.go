// Package media ist Modul 03 (mod_media): Mediathek mit virtuellen Ordnern,
// Alt-Texten und responsiven Varianten. Bilder werden im Browser verkleinert
// und umgewandelt (ADR-001); der Server prüft und speichert nur Dateien.
// Es wird nur über cmd/styrixa/mod_media.go (//go:build mod_media) importiert.
package media

import (
	"embed"
	"io/fs"
	"net/http"
	"path/filepath"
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
	d  core.Deps
	st *store
}

func (*module) ID() string         { return "media" }
func (*module) Requires() []string { return nil }
func (*module) Migrations() fs.FS {
	sub, _ := fs.Sub(migrations, "migrations")
	return sub
}

func (*module) Help() fs.FS {
	sub, _ := fs.Sub(help, "help")
	return sub
}

func (*module) HelpCategory() string { return "Medien" }

func (*module) Templates() fs.FS {
	sub, _ := fs.Sub(templates, "templates")
	return sub
}

func (*module) Assets() fs.FS {
	sub, _ := fs.Sub(static, "static")
	return sub
}

// AdminExtensions: Bildwähler für den Bild-Block des Editors (core.ExtEditor)
// und für Seiten anderer Module (core.ExtMediaPicker, z. B. Produktbilder).
func (*module) AdminExtensions() map[string][]string {
	picker := []string{"media-upload.js", "media-picker.js", "media.css"}
	return map[string][]string{core.ExtEditor: picker, core.ExtMediaPicker: picker}
}

func (*module) AdminNav() []core.NavItem {
	return []core.NavItem{{Label: "Medien", Path: "/admin/media", Icon: "image", Role: core.RoleEditor, Order: 30}}
}

func (m *module) Mount(mux *http.ServeMux, d core.Deps) {
	m.d = d
	if d.DB != nil {
		m.st = &store{db: d.DB, dir: filepath.Join(d.DataDir, "media"), now: time.Now}
	}
	// Mindestrollen (Session 4.4): Autoren nur Bildwähler (api) und Hochladen
	// im Editor, Mediathek ab Redakteur, Löschen nur Admins (Standard).
	editor := func(h http.HandlerFunc) http.Handler { return core.RequireRole(core.RoleEditor, h) }
	mux.Handle("GET /admin/media", editor(m.library))
	mux.Handle("GET /admin/media/{$}", editor(m.library))
	mux.Handle("GET /admin/media/api", core.RequireRole(core.RoleAuthor, m.api))
	mux.Handle("POST /admin/media/upload", core.RequireRole(core.RoleAuthor, m.upload))
	mux.Handle("POST /admin/media/folders", editor(m.createFolder))
	mux.Handle("POST /admin/media/folders/{id}/rename", editor(m.renameFolder))
	mux.Handle("POST /admin/media/folders/{id}/delete", editor(m.deleteFolder))
	mux.Handle("GET /admin/media/files/{id}", editor(m.fileDetail))
	mux.Handle("POST /admin/media/files/{id}", editor(m.updateFile))
	mux.HandleFunc("POST /admin/media/files/{id}/delete", m.deleteFile)
	mux.HandleFunc("GET /media/{file}", m.serve)
}

func init() { core.Register(&module{}) }
