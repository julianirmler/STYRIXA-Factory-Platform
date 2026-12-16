// Package seo ist Modul 04 (mod_seo): Meta-Felder je Seite, Sitemap,
// robots.txt, eigene 301-Weiterleitungen, Bestätigung für die Google Search
// Console (4.2), GEO: JSON-LD, llms.txt und Answer-First-Hinweis (4.3) sowie
// Google Analytics 4 nur mit Einwilligung (4.7). Es wird nur über cmd/styrixa/mod_seo.go (//go:build mod_seo)
// importiert. Seiten kennt es nur über Kern-Schnittstellen (core.PageMeta,
// core.SitemapSource, core.PageLister, core.StructuredData).
package seo

import (
	"context"
	"embed"
	"html/template"
	"io/fs"
	"net/http"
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

// Schlüssel in core_settings.
const (
	keyGoogleVerification = "seo.google_verification" // nur der Code aus dem Meta-Tag
	keyRobotsExtra        = "seo.robots_extra"        // geprüfte Zusatzzeilen für robots.txt
)

type module struct {
	d   core.Deps
	st  *store
	mux *http.ServeMux // nur zum Nachschlagen, ob eine feste Route einen Pfad belegt
}

func (*module) ID() string         { return "seo" }
func (*module) Requires() []string { return nil }
func (*module) Migrations() fs.FS {
	sub, _ := fs.Sub(migrations, "migrations")
	return sub
}

func (*module) Help() fs.FS {
	sub, _ := fs.Sub(help, "help")
	return sub
}

func (*module) HelpCategory() string { return "SEO" }

func (*module) Templates() fs.FS {
	sub, _ := fs.Sub(templates, "templates")
	return sub
}

func (*module) Assets() fs.FS {
	sub, _ := fs.Sub(static, "static")
	return sub
}

// AdminExtensions: Feld „Suchmaschinen“ im Seiten-Editor (core.ExtEditor).
func (*module) AdminExtensions() map[string][]string {
	return map[string][]string{core.ExtEditor: {"seo-panel.js", "geo-hint.js", "seo.css"}}
}

// Nur für Admins (Role leer); die Meta-Felder im Editor dürfen auch Editoren.
func (*module) AdminNav() []core.NavItem {
	return []core.NavItem{{Label: "Suchmaschinen", Path: "/admin/seo", Icon: "search", Order: 40}}
}

func (m *module) Mount(mux *http.ServeMux, d core.Deps) {
	m.d, m.mux = d, mux
	if d.DB != nil {
		m.st = &store{db: d.DB, now: time.Now}
	}
	mux.HandleFunc("GET /admin/seo", m.adminOnly(m.home))
	mux.HandleFunc("GET /admin/seo/{$}", m.adminOnly(m.home))
	mux.HandleFunc("POST /admin/seo/google", m.adminOnly(m.saveGoogle))
	mux.HandleFunc("POST /admin/seo/robots", m.adminOnly(m.saveRobots))
	mux.HandleFunc("POST /admin/seo/redirects", m.adminOnly(m.addRedirect))
	mux.HandleFunc("POST /admin/seo/redirects/delete", m.adminOnly(m.deleteRedirect))
	// Feld „Suchmaschinen“ im Editor ab Redakteur; alles andere nur Admins
	// (Standard des Kerns, adminOnly prüft zusätzlich).
	mux.Handle("GET /admin/seo/pages/{id}", core.RequireRole(core.RoleEditor, m.pageMeta))
	mux.Handle("POST /admin/seo/pages/{id}", core.RequireRole(core.RoleEditor, m.savePageMeta))
	mux.HandleFunc("GET /sitemap.xml", m.sitemap)
	mux.HandleFunc("GET /robots.txt", m.robots)
	mux.HandleFunc("POST /admin/seo/org", m.adminOnly(m.saveOrg))
	mux.HandleFunc("GET "+llmsPath, m.llms)
	mux.HandleFunc("POST /admin/seo/analytics", m.adminOnly(m.saveAnalytics))
	mux.HandleFunc("GET /seo/{file}", m.servePublic)
}

var verificationTag = template.Must(template.New("google").Parse(
	`<meta name="google-site-verification" content="{{.}}">` + "\n"))

// PublicHead implementiert core.PublicHead: Bestätigung für die Search
// Console – nur mit hinterlegtem, gültigem Code – und JSON-LD (geo.go), beides
// nur auf echten Seiten.
func (m *module) PublicHead(ctx context.Context, v core.PublicView) (template.HTML, error) {
	if m.d.Settings == nil {
		return "", nil
	}
	all, err := m.d.Settings.GetAll(ctx)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if gaID(all) != "" { // Banner-Stil auf jeder Seite, auch 404 (analytics.go)
		if err := consentHeadHTML(&b); err != nil {
			return "", err
		}
	}
	if v.Status != http.StatusOK {
		return template.HTML(b.String()), nil
	}
	if code := all[keyGoogleVerification]; validVerification(code) {
		if err := verificationTag.Execute(&b, code); err != nil {
			return "", err
		}
	}
	// JSON-LD nur auf indexierbaren Seiten (auch nicht in der Vorschau, die
	// immer „noindex“ ist – sie zeigte sonst die Daten der veröffentlichten Fassung).
	if !v.NoIndex {
		m.headLD(ctx, v, all, &b)
	}
	return template.HTML(b.String()), nil
}

// OverrideMeta implementiert core.MetaOverrider: Werte aus seo_page_meta gehen
// vor; leere Felder lassen den Rückfall (Seitentitel, Kurzantwort) stehen.
func (m *module) OverrideMeta(ctx context.Context, meta core.Meta) (core.Meta, error) {
	if m.st == nil || meta.ID == 0 {
		return meta, nil
	}
	pm, ok, err := m.st.meta(ctx, core.PageRef{ID: meta.ID, CreatedAt: meta.CreatedAt})
	if err != nil || !ok {
		return meta, err
	}
	if pm.Title != "" {
		meta.HeadTitle = pm.Title
	}
	if pm.Description != "" {
		meta.Description = pm.Description
	}
	meta.NoIndex = meta.NoIndex || pm.NoIndex
	return meta, nil
}

// Redirect implementiert core.RedirectSource.
func (m *module) Redirect(ctx context.Context, path string) (string, bool, error) {
	if m.st == nil {
		return "", false, nil
	}
	to, ok, err := m.st.redirect(ctx, path)
	if err != nil || !ok || strings.HasPrefix(to, "/") || m.d.Settings == nil {
		return to, ok, err
	}
	// site.url kann sich ändern: Ein früher fremdes Ziel ist dann vielleicht die
	// eigene Website und selbst weitergeleitet – lieber 404 als eine Schleife.
	site, err := m.d.Settings.Get(ctx, core.KeySiteURL)
	if err != nil {
		return "", false, err
	}
	if _, own, err := checkTo(to, hostOf(core.SiteBase(site))); err == nil && own != "" {
		chained, err := m.st.hasRedirect(ctx, own)
		if err != nil || chained {
			return "", false, err
		}
	}
	return to, true, nil
}

// pageRefs sammelt alle Seiten; known = false: kein Modul im Binary liefert welche.
func pageRefs(ctx context.Context, mods []core.Module) (refs map[int64]core.PageRef, known bool, err error) {
	refs = map[int64]core.PageRef{}
	for _, mod := range mods {
		pl, ok := mod.(core.PageLister)
		if !ok {
			continue
		}
		list, err := pl.PageRefs(ctx)
		if err != nil {
			return nil, false, err
		}
		known = true
		for _, r := range list {
			refs[r.ID] = r
		}
	}
	return refs, known, nil
}

func pruneMeta(ctx context.Context, d core.Deps) error {
	refs, known, err := pageRefs(ctx, d.Modules)
	if err != nil || !known {
		return err // ohne Seitenliste nichts löschen
	}
	return (&store{db: d.DB, now: time.Now}).pruneMeta(ctx, refs)
}

func init() {
	core.Register(&module{})
	core.RegisterJob("seo.prune_meta", 24*time.Hour, pruneMeta)
}
