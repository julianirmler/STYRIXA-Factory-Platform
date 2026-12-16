// Package design ist Modul 06 (mod_design): Design-Tokens als CSS-Variablen
// mit Kontrastprüfung, lokale Schriften (WOFF2), Logo (PNG), Rechtslinks und
// die mitgelieferten Vorlagen „Schlicht“ und „Breit“ (Session 4.5). Es wird
// nur über cmd/styrixa/mod_design.go (//go:build mod_design) importiert und
// kennt andere Module nur über Kern-Schnittstellen.
package design

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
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

// Öffentliches Layout (Spezifikation v1) und sein CSS.
//
//go:embed public/*.html public/css/*.css
var public embed.FS

type module struct {
	d  core.Deps
	st *store

	assetsOnce sync.Once
	assetURL   map[string]string // „css/base.css“ → „/design/static/base.<hash>.css“
	assetFile  map[string]string // „base.<hash>.css“ → Pfad in public
}

func (*module) ID() string         { return "design" }
func (*module) Requires() []string { return nil }
func (*module) Migrations() fs.FS {
	sub, _ := fs.Sub(migrations, "migrations")
	return sub
}

func (*module) Help() fs.FS {
	sub, _ := fs.Sub(help, "help")
	return sub
}

func (*module) HelpCategory() string { return "Design" }

func (*module) Templates() fs.FS {
	sub, _ := fs.Sub(templates, "templates")
	return sub
}

func (*module) Assets() fs.FS {
	sub, _ := fs.Sub(static, "static")
	return sub
}

func (*module) AdminNav() []core.NavItem {
	return []core.NavItem{{Label: "Design", Path: "/admin/design", Icon: "palette", Order: 50}}
}

func (m *module) Mount(mux *http.ServeMux, d core.Deps) {
	m.d = d
	if d.DB != nil {
		m.st = &store{db: d.DB, dir: filepath.Join(d.DataDir, "design"), now: time.Now}
	}
	// Alles nur für Admins (Standard des Kerns; adminOnly prüft zusätzlich).
	mux.HandleFunc("GET /admin/design", m.adminOnly(m.home))
	mux.HandleFunc("GET /admin/design/{$}", m.adminOnly(m.home))
	mux.HandleFunc("POST /admin/design/template", m.adminOnly(m.saveTemplate))
	mux.HandleFunc("POST /admin/design/tokens", m.adminOnly(m.saveTokens))
	mux.HandleFunc("POST /admin/design/tokens/reset", m.adminOnly(m.resetTokens))
	mux.HandleFunc("POST /admin/design/legal", m.adminOnly(m.saveLegal))
	mux.HandleFunc("POST /admin/design/fonts", m.adminOnly(m.uploadFont))
	mux.HandleFunc("POST /admin/design/fonts/{id}/delete", m.adminOnly(m.deleteFont))
	mux.HandleFunc("POST /admin/design/logo", m.adminOnly(m.uploadLogo))
	mux.HandleFunc("POST /admin/design/logo/delete", m.adminOnly(m.deleteLogo))
	// Öffentlich: eigene Dateien, nie von fremden Servern (DSGVO).
	mux.HandleFunc("GET /design/static/{file}", m.serveStatic)
	mux.HandleFunc("GET /design/fonts/{file}", m.serveFont)
	mux.HandleFunc("GET /design/logo/{file}", m.serveLogo)
}

func init() { core.Register(&module{}) }

// ---------- Theme (core.PublicTheme, core.ThemeAssets) ----------

// PublicTemplates liefert das v1-Layout und die Inhaltsseite; Startseite und
// Fehlerseiten kommen aus dem Kern.
func (*module) PublicTemplates() fs.FS {
	sub, _ := fs.Sub(public, "public")
	return sub
}

func (m *module) initAssets() {
	m.assetURL, m.assetFile = map[string]string{}, map[string]string{}
	entries, _ := fs.ReadDir(public, "public/css")
	for _, e := range entries {
		b, err := fs.ReadFile(public, "public/css/"+e.Name())
		if err != nil {
			continue
		}
		sum := sha256.Sum256(b)
		ext := path.Ext(e.Name())
		hashed := strings.TrimSuffix(e.Name(), ext) + "." + hex.EncodeToString(sum[:6]) + ext
		m.assetURL["css/"+e.Name()] = "/design/static/" + hashed
		m.assetFile[hashed] = "public/css/" + e.Name()
	}
}

// ThemeAsset implementiert core.ThemeAssets ({{asset "css/base.css"}}).
func (m *module) ThemeAsset(name string) (string, error) {
	m.assetsOnce.Do(m.initAssets)
	if u, ok := m.assetURL[name]; ok {
		return u, nil
	}
	return "", fmt.Errorf("design: unbekannte Theme-Datei %q", name)
}

// ---------- stx:head (core.PublicHead) ----------

var headTmpl = template.Must(template.New("head").Parse(
	`{{range .Preload}}<link rel="preload" href="{{.}}" as="font" type="font/woff2" crossorigin>
{{end}}<style>{{.CSS}}</style>
`))

type fontFace struct{ Family, URL, Weight, Style string }

// PublicHead implementiert core.PublicHead: Tokens als --stx-…-Variablen,
// @font-face nur für ausgewählte, hochgeladene Schriften (font-display: swap)
// und ein Preload für die erste davon. Alle Werte sind geprüft; das CSS
// entsteht aus festen Bausteinen und geprüften Werten.
func (m *module) PublicHead(ctx context.Context, _ core.PublicView) (template.HTML, error) {
	if m.st == nil || m.d.Settings == nil {
		return "", nil
	}
	all, err := m.d.Settings.GetAll(ctx)
	if err != nil {
		return "", err
	}
	fonts, err := m.st.fonts(ctx)
	if err != nil {
		return "", err
	}
	th := m.theme(ctx)
	t := loadTokens(all[keyTokens], families(fonts), th)
	tmpl := all[keyTemplate]
	if !validTemplate(tmpl) {
		tmpl = layoutTemplates[0].ID
	}
	var css strings.Builder
	var preload []string
	for _, fam := range []string{t.Body, t.Heading} {
		for _, f := range fonts {
			if f.Family != fam || !keyRE.MatchString(f.Key) || !familyRE.MatchString(f.Family) || !weightRE.MatchString(f.Weight) || (f.Style != "normal" && f.Style != "italic") {
				continue
			}
			if strings.Contains(css.String(), f.URL()) {
				continue // Überschrift und Text in derselben Schrift
			}
			css.WriteString("@font-face{font-family:'" + f.Family + "';src:url(" + f.URL() + ") format('woff2');font-weight:" +
				f.Weight + ";font-style:" + f.Style + ";font-display:swap}")
			if len(preload) == 0 {
				preload = append(preload, f.URL())
			}
		}
	}
	css.WriteString(rootCSS(t, tmpl, th))
	var b strings.Builder
	err = headTmpl.Execute(&b, struct {
		Preload []string
		CSS     template.CSS
	}{preload, template.CSS(css.String())})
	return template.HTML(b.String()), err
}

// theme liefert das aktive hochgeladene Theme (core.ThemeSource, Session 4.6);
// ohne Themes-Modul oder bei Fehlern das eingebaute Layout.
func (m *module) theme(ctx context.Context) themeCtx {
	at, ok, err := core.ActiveThemeOf(ctx, m.d.Modules)
	if err != nil {
		slog.Error("design: aktives Theme", "err", err)
		return themeCtx{}
	}
	if !ok {
		return themeCtx{}
	}
	return themeCtx{ID: at.ID, Name: at.Name, Tokens: at.Tokens}
}

// ---------- .Site.Logo, .Site.Legal (core.SiteBranding) ----------

func (m *module) Branding(ctx context.Context) (core.Branding, error) {
	if m.d.Settings == nil {
		return core.Branding{}, nil
	}
	all, err := m.d.Settings.GetAll(ctx)
	if err != nil {
		return core.Branding{}, err
	}
	var b core.Branding
	if l := parseLogo(all[keyLogo]); l.URL() != "" {
		b.Logo, b.LogoWidth, b.LogoHeight = l.URL(), l.Width, l.Height
	}
	for _, l := range parseLegal(all[keyLegal]) {
		b.Legal = append(b.Legal, core.Link{Title: l.Title, URL: l.URL})
	}
	return b, nil
}

// ---------- Auslieferung ----------

// fileHeaders: wie Medien (Phasenregel) – fester Typ, nosniff, Sandbox,
// unveränderlich dank Zufalls-Key bzw. Inhalts-Hash im Namen.
func fileHeaders(w http.ResponseWriter, ctype string) {
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
}

func (m *module) serveStatic(w http.ResponseWriter, r *http.Request) {
	m.assetsOnce.Do(m.initAssets)
	name, ok := m.assetFile[r.PathValue("file")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	b, err := fs.ReadFile(public, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	fileHeaders(w, "text/css; charset=utf-8")
	http.ServeContent(w, r, "", time.Time{}, strings.NewReader(string(b)))
}

func (m *module) serveFont(w http.ResponseWriter, r *http.Request) {
	match := fontRE.FindStringSubmatch(r.PathValue("file"))
	if match == nil || m.st == nil {
		http.NotFound(w, r)
		return
	}
	ok, err := m.st.fontExists(r.Context(), match[1])
	if err != nil {
		slog.Error("design: Schrift", "err", err)
		http.Error(w, "Interner Fehler.", http.StatusInternalServerError)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	m.serveFile(w, r, filepath.Join(m.st.fontDir(), match[0]), "font/woff2")
}

func (m *module) serveLogo(w http.ResponseWriter, r *http.Request) {
	match := logoRE.FindStringSubmatch(r.PathValue("file"))
	if match == nil || m.st == nil || m.d.Settings == nil {
		http.NotFound(w, r)
		return
	}
	raw, err := m.d.Settings.Get(r.Context(), keyLogo)
	if err != nil {
		slog.Error("design: Logo", "err", err)
		http.Error(w, "Interner Fehler.", http.StatusInternalServerError)
		return
	}
	if parseLogo(raw).Key != match[1] { // nur das aktuelle Logo
		http.NotFound(w, r)
		return
	}
	m.serveFile(w, r, filepath.Join(m.st.logoDir(), match[0]), "image/png")
}

func (m *module) serveFile(w http.ResponseWriter, r *http.Request, p, ctype string) {
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		slog.Warn("design: Datei fehlt im Datenordner", "file", filepath.Base(p))
		http.NotFound(w, r)
		return
	}
	if err != nil {
		slog.Error("design: Datei nicht lesbar", "err", err)
		http.Error(w, "Interner Fehler.", http.StatusInternalServerError)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.Error(w, "Interner Fehler.", http.StatusInternalServerError)
		return
	}
	fileHeaders(w, ctype)
	http.ServeContent(w, r, "", st.ModTime(), f)
}
