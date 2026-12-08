package core

import (
	"bytes"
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
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Öffentliches Rendering (Session 1.5): Startseite, 404 und 500 als Templates.
// Die Gestaltung kommt aus einem Theme-Modul (PublicTheme, Design/Themes in
// 4.5/4.6); was es nicht liefert, kommt aus den Standard-Templates des Kerns.

//go:embed public/templates/*.html
var publicFS embed.FS

// Namen der öffentlichen Templates. Ein Theme darf jede Teilmenge liefern.
const (
	PublicLayout   = "layout.html" // Rahmen; ruft {{template "content" .}}
	PublicHome     = "home.html"
	PublicNotFound = "404.html"
	PublicError    = "500.html"
	PublicContent  = "page.html"      // Seite aus einem Modul (PageSource); Inhalt in .Body
	PublicImprint  = "impressum.html" // erzeugtes Impressum (ab 5.1); Daten in .Data (ImprintData)
)

var publicPages = []string{PublicHome, PublicNotFound, PublicError, PublicContent, PublicImprint}

// PublicTheme implementiert ein Modul, das die öffentlichen Seiten gestaltet.
// PublicTemplates liefert Dateien mit den Namen oben (im Wurzelordner); eine
// Seite ist der Inhalt („content“), layout.html der Rahmen. Fehlende Dateien
// ergänzt der Kern. Höchstens ein Modul im Binary darf ein Theme liefern.
type PublicTheme interface {
	PublicTemplates() fs.FS
}

// PublicView ist die Daten-Schnittstelle der öffentlichen Templates – also
// auch der Vertrag mit Themes. Felder nur hinzufügen, nie umbenennen.
type PublicView struct {
	Lang      string // de-AT | de-DE | de-CH (aus site.region)
	SiteTitle string
	Title     string // Seitentitel; leer = Startseite
	Status    int
	Data      any

	// Ab Session 3.1 (Seiten aus Modulen, PublicContent):
	Body        template.HTML // fertig gerenderter, bereinigter Inhalt
	Description string        // Kurzbeschreibung für <meta name="description">; leer = keine
	Path        string        // kanonischer Pfad mit führendem „/“, z. B. „/leistungen/webdesign“

	// Ab Session 4.2 (Metadaten und Hooks, siehe meta.go):
	HeadTitle string        // ganzer Inhalt von <title>; leer = „Title – SiteTitle“
	Canonical string        // absolute URL; leer = keine (Fehlerseiten, Vorschau, keine site.url)
	NoIndex   bool          // Seite nicht indexieren
	HeadHTML  template.HTML // Beiträge für stx:head (setzt der Kern)
	FootHTML  template.HTML // Beiträge für stx:foot (setzt der Kern)

	// Ab Session 4.5: Datenvertrag der Theme-Spezifikation v1 (siehe site.go).
	// Setzt der Kern beim Rendern; Page.Summary kommt aus PageMeta.
	Site SiteInfo
	Page PageInfo
	Menu []MenuItem
	Year int
	CSRF string // für öffentliche Formulare (ab Session 5.5 vom Shop gesetzt, siehe PublicCSRF)

	// Ab Session 5.1: Ziele der Pflicht-Links im Hook stx:foot (setzt der Kern).
	LegalHook LegalHook

	// Ab Session 5.3: Shop-Seiten (shop/catalog.html, shop/product.html). Die
	// Typen gehören dem Shop-Modul; Themes nutzen die dokumentierten Felder und
	// geben Preise und Pflichtangaben über die Hooks stx:price und stx:product aus.
	Product    any // Produktseite: ein Produkt
	Products   any // Katalog: Liste der Produkte
	Category   any // Katalog: gewählte Kategorie (nil = alle)
	Categories any // Katalog: Kategorien für die Navigation

	// Ab Session 5.5: Warenkorb (shop/cart.html); Pflicht-Hook stx:cart.
	Cart any
	// NoStore: persönliche Seite (Warenkorb, Kasse) – nie zwischenspeichern.
	NoStore bool
}

// LegalHook sind die Pflicht-Links, die stx:foot immer ausgibt.
type LegalHook struct {
	Withdraw  string // Online-Widerrufsfunktion; leer ohne Shop (das Impressum steht immer da)
	Guarantee string // EU-Gewährleistungshinweis (R-LBL-1); leer ohne Shop
}

// PublicPage ist die Antwort einer PageSource.
type PublicPage struct {
	View       PublicView // Title, Body, … – Lang/SiteTitle/Status setzt der Kern
	RedirectTo string     // ≠ "": 301 auf diesen Pfad (mit führendem „/“) statt Inhalt
}

// PageSource implementiert ein Modul, das öffentliche Seiten unter frei
// gewählten Pfaden liefert (Content). Der Kern fragt bei GET / und bei allem,
// was keine spezifischere Route trifft, alle PageSources in Modul-Reihenfolge.
// path hat keinen führenden „/“; "" ist die Startseite. ok = false: nicht
// zuständig. Jede Anfrage liest neu (CGI: kein Cache als Wahrheit).
type PageSource interface {
	PublicPage(ctx context.Context, path string) (page PublicPage, ok bool, err error)
}

// Hit ist ein öffentlicher Seitenaufruf für HitCounter. Er enthält bewusst
// keine IP und keine Cookies; den User-Agent bekommt der Zähler nur zum
// Erkennen von Bots – speichern darf er ihn nicht.
type Hit struct {
	Path      string // Pfad mit führendem „/“, ohne Query
	UserAgent string
}

// HitCounter implementiert ein Modul, das öffentliche Seitenaufrufe zählt
// (Dashboard, Session 3.4). Der Kern meldet nur erfolgreich ausgelieferte
// Seiten (Startseite und PageSource-Seiten, GET, kein Prefetch) – keine
// 404, keine Weiterleitungen, nichts unter /admin. Läuft synchron in der
// Anfrage (ein UPSERT): aufgeschobene Arbeit würde Lazy-Jobs verdrängen.
type HitCounter interface {
	CountHit(ctx context.Context, h Hit) error
}

// Public rendert die öffentlichen Seiten. Templates stammen aus dem Binary,
// sind also kein veraltender Zustand. Die Funktionen t und money hängen von
// der Region ab: je Region ein Satz, geparst beim ersten Gebrauch (der der
// Standardregion schon beim Start, damit Syntaxfehler sofort auffallen).
type Public struct {
	settings Settings
	static   *tmplSource // Kern + höchstens ein PublicTheme (aus dem Binary)
	sources  []PageSource
	counters []HitCounter

	// Session 4.6, siehe theme.go: hochgeladenes Theme aus dem Datenordner.
	themes  ThemeSource
	themeMu sync.Mutex
	dyn     *tmplSource // geparstes aktives Theme (nil = keines oder kaputt)
	dynKey  string      // Key, zu dem dyn gehört (auch bei Fehler, gegen Wiederholung)

	// Session 4.5, siehe site.go
	menus     []MenuSource
	brandings []SiteBranding
	assets    ThemeAssets
	now       func() time.Time // nil = time.Now

	// Session 4.2, siehe meta.go
	heads      []PublicHead
	foots      []PublicFoot
	metas      []PageMeta
	overriders []MetaOverrider
	redirects  []RedirectSource

	csps []PublicCSP // Session 4.7, siehe csp.go

	// Session 5.1, siehe legal.go
	legal LegalPages
	shop  bool
}

// NewPublic sammelt die Templates aus Kern-Standard und höchstens einem Theme.
func NewPublic(settings Settings, mods []Module) (*Public, error) {
	coreFS, _ := fs.Sub(publicFS, "public/templates")
	var theme fs.FS
	var themeID string
	for _, m := range mods {
		pt, ok := m.(PublicTheme)
		if !ok {
			continue
		}
		if themeID != "" {
			return nil, fmt.Errorf("public: Module %q und %q liefern beide ein Theme", themeID, m.ID())
		}
		theme, themeID = pt.PublicTemplates(), m.ID()
	}

	// pick liefert die Datei aus dem Theme, sonst aus dem Kern.
	pick := func(name string) (string, string, error) {
		if theme != nil {
			b, err := fs.ReadFile(theme, name)
			if err == nil {
				return string(b), themeID + "/" + name, nil
			}
			if !errors.Is(err, fs.ErrNotExist) {
				return "", "", fmt.Errorf("public: Theme %s: %w", themeID, err)
			}
		}
		b, err := fs.ReadFile(coreFS, name)
		return string(b), "core/" + name, err
	}

	p := &Public{settings: settings, legal: FindLegalPages(mods), shop: ShopActive(mods)}
	p.static = newTmplSource(p.asset)
	for _, name := range append([]string{PublicLayout}, publicPages...) {
		src, origin, err := pick(name)
		if err != nil {
			return nil, err
		}
		p.static.srcs[name], p.static.origin[name] = src, origin
	}
	for _, m := range mods {
		if ts, ok := m.(ThemeSource); ok {
			if p.themes != nil {
				return nil, fmt.Errorf("public: mehrere Module liefern hochgeladene Themes (%s)", m.ID())
			}
			p.themes = ts
		}
		if ps, ok := m.(PageSource); ok {
			p.sources = append(p.sources, ps)
		}
		if hc, ok := m.(HitCounter); ok {
			p.counters = append(p.counters, hc)
		}
		if h, ok := m.(PublicHead); ok {
			p.heads = append(p.heads, h)
		}
		if f, ok := m.(PublicFoot); ok {
			p.foots = append(p.foots, f)
		}
		if pm, ok := m.(PageMeta); ok {
			p.metas = append(p.metas, pm)
		}
		if o, ok := m.(MetaOverrider); ok {
			p.overriders = append(p.overriders, o)
		}
		if rs, ok := m.(RedirectSource); ok {
			p.redirects = append(p.redirects, rs)
		}
		if c, ok := m.(PublicCSP); ok {
			p.csps = append(p.csps, c)
		}
		if ms, ok := m.(MenuSource); ok {
			p.menus = append(p.menus, ms)
		}
		if b, ok := m.(SiteBranding); ok {
			p.brandings = append(p.brandings, b)
		}
		if a, ok := m.(ThemeAssets); ok {
			if p.assets != nil {
				return nil, fmt.Errorf("public: mehrere Module liefern Theme-Dateien (%s)", m.ID())
			}
			p.assets = a
		}
	}
	if _, err := p.static.pagesFor(Regions[0]); err != nil {
		return nil, err
	}
	return p, nil
}

// tmplSource sind die Quelltexte eines Template-Satzes (Kern/eingebautes
// Theme oder hochgeladenes Theme) und ihre je Region geparsten Seiten.
type tmplSource struct {
	srcs     map[string]string // layout.html und Seiten
	origin   map[string]string // Herkunft je Datei für Fehlermeldungen
	partials map[string]string // weitere Templates unter ihrem Pfad („partials/header.html“)
	home     bool              // Theme bringt home.html: auch für die Content-Startseite
	asset    func(string) (string, error)
	sets     map[string]*tmplSet

	// Weitere Seiten des hochgeladenen Themes (shop/…, ab 5.3) und ihre
	// geparsten Fassungen je Region (siehe modulePage).
	others  map[string]string
	modMu   sync.Mutex
	modPage map[string]*template.Template
}

func newTmplSource(asset func(string) (string, error)) *tmplSource {
	s := &tmplSource{srcs: map[string]string{}, origin: map[string]string{}, partials: map[string]string{},
		asset: asset, sets: map[string]*tmplSet{}}
	for _, r := range Regions {
		s.sets[r] = &tmplSet{}
	}
	return s
}

// tmplSet sind die geparsten Seiten einer Region.
type tmplSet struct {
	once  sync.Once
	pages map[string]*template.Template
	err   error
}

// pagesFor liefert die Templates der Region (unbekannt → Standardregion).
func (s *tmplSource) pagesFor(region string) (map[string]*template.Template, error) {
	set, ok := s.sets[region]
	if !ok {
		region, set = Regions[0], s.sets[Regions[0]]
	}
	set.once.Do(func() { set.pages, set.err = s.parse(region) })
	return set.pages, set.err
}

func (s *tmplSource) parse(region string) (map[string]*template.Template, error) {
	layout, err := s.parseLayout(region)
	if err != nil {
		return nil, err
	}
	pages := map[string]*template.Template{}
	for _, name := range publicPages {
		t, err := s.withContent(layout, s.srcs[name], s.origin[name])
		if err != nil {
			return nil, err
		}
		pages[name] = t
	}
	return pages, nil
}

// parseLayout parst layout.html und alle Partials (sortiert, damit Fehler
// immer dieselbe Datei nennen).
func (s *tmplSource) parseLayout(region string) (*template.Template, error) {
	layout, err := template.New(PublicLayout).Funcs(publicFuncs(region, s.asset)).Parse(s.srcs[PublicLayout])
	if err != nil {
		return nil, fmt.Errorf("public: %s: %w", s.origin[PublicLayout], err)
	}
	for _, name := range sortedKeys(s.partials) {
		if _, err := layout.New(name).Parse(s.partials[name]); err != nil {
			return nil, fmt.Errorf("public: %s: %w", name, err)
		}
	}
	return layout, nil
}

// withContent klont das Layout, setzt src als „content“ und danach die
// Pflicht-Hooks (ein Theme kann sie nicht ersetzen).
func (s *tmplSource) withContent(layout *template.Template, src, origin string) (*template.Template, error) {
	t, err := layout.Clone()
	if err != nil {
		return nil, err
	}
	if _, err := t.New("content").Parse(src); err != nil {
		return nil, fmt.Errorf("public: %s: %w", origin, err)
	}
	if _, err := t.New("stx").Parse(publicHooks); err != nil {
		return nil, fmt.Errorf("public: Hooks: %w", err)
	}
	return t, nil
}

// Mount registriert die Startseite und den Auffang-Handler für alles, was
// keine andere Route trifft (→ 404).
func (p *Public) Mount(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", p.home)
	mux.HandleFunc("/", p.catchAll)
}

func (p *Public) home(w http.ResponseWriter, r *http.Request) {
	if p.serveSource(w, r, "") {
		return
	}
	if p.render(w, r, http.StatusOK, PublicHome, PublicView{Path: "/"}) {
		p.countHit(r)
	}
}

// countHit meldet einen erfolgreichen Seitenaufruf an alle HitCounter.
// Fehler beim Zählen ändern die (schon geschriebene) Antwort nicht.
func (p *Public) countHit(r *http.Request) {
	if len(p.counters) == 0 || r.Method != http.MethodGet || isPrefetch(r) {
		return
	}
	h := Hit{Path: r.URL.Path, UserAgent: r.UserAgent()}
	for _, c := range p.counters {
		if err := c.CountHit(r.Context(), h); err != nil {
			slog.Warn("public: Zählung fehlgeschlagen", "err", err)
		}
	}
}

// isPrefetch: Vorab-Laden durch den Browser ist kein Aufruf.
func isPrefetch(r *http.Request) bool {
	for _, h := range []string{"Sec-Purpose", "Purpose", "X-Moz", "X-Purpose"} {
		v := strings.ToLower(r.Header.Get(h))
		if strings.Contains(v, "prefetch") || strings.Contains(v, "preview") {
			return true
		}
	}
	return false
}

func (p *Public) catchAll(w http.ResponseWriter, r *http.Request) {
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && !isAdminPath(r.URL.Path) &&
		p.serveSource(w, r, strings.TrimPrefix(r.URL.Path, "/")) {
		return
	}
	// Erzeugtes Impressum – eine veröffentlichte eigene Seite unter /impressum
	// hat Vorrang (Nutzerentscheidung 5.1), darum erst nach den PageSources.
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.URL.Path == PathImprint && p.serveImprint(w, r) {
		return
	}
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && !isAdminPath(r.URL.Path) && p.serveRedirect(w, r) {
		return
	}
	p.Error(w, r, http.StatusNotFound)
}

// serveSource fragt die PageSources nach path und antwortet, wenn eine
// zuständig ist (Seite oder 301).
func (p *Public) serveSource(w http.ResponseWriter, r *http.Request, path string) bool {
	for _, src := range p.sources {
		page, ok, err := src.PublicPage(r.Context(), path)
		if err != nil {
			slog.Error("public: PageSource", "path", r.URL.Path, "err", err)
			p.Error(w, r, http.StatusInternalServerError)
			return true
		}
		if !ok {
			continue
		}
		if to := page.RedirectTo; to != "" {
			if !strings.HasPrefix(to, "/") || strings.HasPrefix(to, "//") {
				slog.Error("public: ungültiges Redirect-Ziel", "path", r.URL.Path)
				p.Error(w, r, http.StatusInternalServerError)
				return true
			}
			if r.URL.RawQuery != "" {
				to += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, to, http.StatusMovedPermanently)
			return true
		}
		if err := p.applyMeta(r.Context(), &page.View); err != nil {
			slog.Error("public: Metadaten", "path", r.URL.Path, "err", err)
			p.Error(w, r, http.StatusInternalServerError) // nie ohne „noindex“ ausliefern
			return true
		}
		if p.render(w, r, http.StatusOK, PublicContent, page.View) {
			p.countHit(r)
		}
		return true
	}
	return false
}

// Error antwortet mit der 404- oder 500-Seite (andere Status: 500-Seite mit
// diesem Status). Unter /admin/* ohne Theme, als schlichter Text.
func (p *Public) Error(w http.ResponseWriter, r *http.Request, status int) {
	if isAdminPath(r.URL.Path) {
		msg := "Seite nicht gefunden."
		if status != http.StatusNotFound {
			msg = msgInternal
		}
		http.Error(w, msg, status)
		return
	}
	name, title := PublicError, "Interner Fehler"
	if status == http.StatusNotFound {
		name, title = PublicNotFound, "Seite nicht gefunden"
	}
	p.render(w, r, status, name, PublicView{Title: title})
}

// serveImprint rendert das Impressum aus den Betreiberangaben (R-IMP-1).
// false: keine Angaben hinterlegt (→ 404 wie jede unbekannte Adresse).
func (p *Public) serveImprint(w http.ResponseWriter, r *http.Request) bool {
	if p.settings == nil {
		return false
	}
	op, err := LoadOperator(r.Context(), p.settings)
	if err != nil {
		slog.Error("public: Betreiberangaben", "err", err)
		p.Error(w, r, http.StatusInternalServerError)
		return true
	}
	if !op.HasImprint() {
		return false
	}
	gisa, err := p.settings.Get(r.Context(), KeySiteGISA)
	if err != nil {
		slog.Error("public: GISA", "err", err)
		p.Error(w, r, http.StatusInternalServerError)
		return true
	}
	if p.render(w, r, http.StatusOK, PublicImprint, PublicView{Title: TextImprint, Path: PathImprint, Data: op.Imprint(gisa)}) {
		p.countHit(r)
	}
	return true
}

// PublicRenderer rendert eine Seite eines Moduls im öffentlichen Layout
// (Theme), z. B. die gesperrte Kasse (Session 5.1). v wie bei PageSource.
type PublicRenderer interface {
	Page(w http.ResponseWriter, r *http.Request, status int, v PublicView)
	// Template rendert name (z. B. „shop/product.html“) aus dem aktiven
	// hochgeladenen Theme, sonst fallback (Quelltext des Moduls) – beides als
	// „content“ im Layout. Scheitert das Theme-Template, gilt fallback.
	// Erfolgreiche GET-Seiten mit Status 200 zählen als Aufruf.
	Template(w http.ResponseWriter, r *http.Request, status int, name, fallback string, v PublicView)
	// Error antwortet mit der 404- bzw. 500-Seite des Themes.
	Error(w http.ResponseWriter, r *http.Request, status int)
}

// Page implementiert PublicRenderer.
func (p *Public) Page(w http.ResponseWriter, r *http.Request, status int, v PublicView) {
	p.render(w, r, status, PublicContent, v)
}

// Template implementiert PublicRenderer.
func (p *Public) Template(w http.ResponseWriter, r *http.Request, status int, name, fallback string, v PublicView) {
	cacheControl := "no-cache"
	if status >= 500 {
		cacheControl = "no-store"
	}
	if p.renderCache(w, r, status, name, fallback, v, cacheControl) && status == http.StatusOK {
		p.countHit(r)
	}
}

// modulePage liefert die Modul-Seite name: aus dem Theme (theme = true) oder
// aus fallback. Je Region, Name und Herkunft einmal pro Prozess geparst.
func (s *tmplSource) modulePage(region, name, fallback string, fromTheme bool) (*template.Template, error) {
	src, origin := fallback, "fallback/"+name
	if fromTheme {
		src, origin = s.others[name], name
	}
	key := region + "\x00" + origin
	s.modMu.Lock()
	defer s.modMu.Unlock()
	if t, ok := s.modPage[key]; ok {
		return t, nil
	}
	layout, err := s.parseLayout(region)
	if err != nil {
		return nil, err
	}
	t, err := s.withContent(layout, src, origin)
	if err != nil {
		return nil, err
	}
	if s.modPage == nil {
		s.modPage = map[string]*template.Template{}
	}
	s.modPage[key] = t
	return t, nil
}

// PublicPreviewer rendert eine Seite im öffentlichen Layout als Vorschau
// (Content, Session 3.3). Nur hinter Auth.Require aufrufen (/admin/*).
type PublicPreviewer interface {
	Preview(w http.ResponseWriter, r *http.Request, v PublicView)
}

// previewCSP: Das öffentliche Layout (und Themes) nutzen Inline-Styles;
// Inline-Skripte aus Raw-HTML laufen in der Vorschau nicht – sie liegt auf
// dem Admin-Ursprung. Bilder und eingebettete Inhalte per https erlaubt.
const previewCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' https: data:; " +
	"frame-src https:; base-uri 'none'; object-src 'none'; form-action 'none'; frame-ancestors 'none'"

// Preview rendert v wie eine öffentliche Seite, aber nie indexierbar und nie
// zwischengespeichert.
func (p *Public) Preview(w http.ResponseWriter, r *http.Request, v PublicView) {
	h := w.Header()
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Content-Security-Policy", previewCSP)
	v.NoIndex = true
	p.renderCache(w, r, http.StatusOK, PublicContent, "", v, "no-store")
}

// render ergänzt v um Sprache, Seitentitel und Status und rendert name.
// ok = false: Es wurde stattdessen die 500-Seite ausgeliefert.
func (p *Public) render(w http.ResponseWriter, r *http.Request, status int, name string, v PublicView) (ok bool) {
	cacheControl := "no-cache"
	if status >= 500 {
		cacheControl = "no-store"
	}
	return p.renderCache(w, r, status, name, "", v, cacheControl)
}

// renderCache rendert name; mit fallback ≠ "" ist name eine Modul-Seite
// (siehe Template).
func (p *Public) renderCache(w http.ResponseWriter, r *http.Request, status int, name, fallback string, v PublicView, cacheControl string) bool {
	ctx := r.Context()
	v.Lang, v.Status = Regions[0], status
	if v.NoStore {
		cacheControl = "no-store"
	}
	if p.settings != nil {
		all, err := p.settings.GetAll(ctx)
		if err != nil {
			slog.Error("public: Settings nicht lesbar", "err", err)
			p.fail(w, r)
			return false
		}
		v.SiteTitle = all[KeySiteTitle]
		if ValidRegion(all[KeySiteRegion]) {
			v.Lang = all[KeySiteRegion]
		}
		if status == http.StatusOK && !isAdminPath(r.URL.Path) {
			v.Canonical = AbsoluteURL(all[KeySiteURL], v.Path)
		}
	}
	now := time.Now
	if p.now != nil {
		now = p.now
	}
	p.siteData(ctx, &v, now())
	p.hooks(ctx, &v)
	src := p.source(ctx)
	pages, err := src.pagesFor(v.Lang)
	if err != nil && src != p.static { // kaputtes hochgeladenes Theme: eingebautes Layout
		slog.Error("public: hochgeladenes Theme", "err", err)
		src = p.static
		pages, err = src.pagesFor(v.Lang)
	}
	if err != nil {
		slog.Error("public: Templates", "err", err)
		p.fail(w, r)
		return false
	}
	if name == PublicContent && v.Path == "/" && src.home {
		name = PublicHome
	}
	var buf bytes.Buffer // erst komplett rendern: bei Fehlern eine saubere 500
	if fallback != "" {
		if err := p.execModule(&buf, src, name, fallback, v); err != nil {
			slog.Error("public: Template", "template", name, "err", err)
			p.fail(w, r)
			return false
		}
	} else if err := pages[name].ExecuteTemplate(&buf, PublicLayout, v); err != nil {
		slog.Error("public: Template", "template", name, "err", err)
		p.fail(w, r)
		return false
	}
	if !isAdminPath(r.URL.Path) { // die Vorschau unter /admin hat ihre eigene CSP
		w.Header().Set("Content-Security-Policy", p.csp(ctx))
	}
	writeHTML(w, r, status, cacheControl, buf.Bytes())
	return true
}

// execModule rendert eine Modul-Seite: zuerst das Template des Themes, bei
// Fehlern (Parsen oder Ausführen, z. B. falsche Felder) das des Moduls.
func (p *Public) execModule(buf *bytes.Buffer, src *tmplSource, name, fallback string, v PublicView) error {
	if _, ok := src.others[name]; ok {
		t, err := src.modulePage(v.Lang, name, fallback, true)
		if err == nil {
			err = t.ExecuteTemplate(buf, PublicLayout, v)
		}
		if err == nil {
			return nil
		}
		slog.Error("public: Theme-Template, nehme Standard", "template", name, "err", err)
		buf.Reset()
	}
	t, err := src.modulePage(v.Lang, name, fallback, false)
	if err != nil {
		return err
	}
	return t.ExecuteTemplate(buf, PublicLayout, v)
}

// fail rendert die 500-Seite ohne Settings. Scheitert auch sie (Theme-Fehler),
// bleibt schlichter Text – nie Details nach außen.
func (p *Public) fail(w http.ResponseWriter, r *http.Request) {
	var buf bytes.Buffer
	v := PublicView{Lang: Regions[0], Title: "Interner Fehler", Status: http.StatusInternalServerError}
	v.Site.Lang, v.Site.Region, v.Page.Title = v.Lang, v.Lang, v.Title
	pages, err := p.static.pagesFor(Regions[0]) // beim Start geparst, scheitert hier nicht
	if err == nil {
		err = pages[PublicError].ExecuteTemplate(&buf, PublicLayout, v)
	}
	if err != nil {
		slog.Error("public: 500-Template", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	writeHTML(w, r, http.StatusInternalServerError, "no-store", buf.Bytes())
}

// writeHTML schreibt eine HTML-Antwort (siehe writeBody).
func writeHTML(w http.ResponseWriter, r *http.Request, status int, cacheControl string, body []byte) {
	writeBody(w, r, status, cacheControl, "text/html; charset=utf-8", body)
}

// ServeGenerated liefert einen pro Anfrage erzeugten Text (Sitemap, robots.txt)
// mit ETag aus; passt If-None-Match, mit 304.
func ServeGenerated(w http.ResponseWriter, r *http.Request, contentType string, body []byte) {
	writeBody(w, r, http.StatusOK, "no-cache", contentType, body)
}

// writeBody schreibt eine Antwort. Bei 200 mit ETag (SHA-256 des Körpers,
// gekürzt); passt If-None-Match, antwortet sie mit 304 ohne Körper.
func writeBody(w http.ResponseWriter, r *http.Request, status int, cacheControl, contentType string, body []byte) {
	h := w.Header()
	h.Set("Cache-Control", cacheControl)
	if status == http.StatusOK {
		sum := sha256.Sum256(body)
		etag := `"` + hex.EncodeToString(sum[:8]) + `"`
		h.Set("ETag", etag)
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && etagMatch(r.Header.Get("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	h.Set("Content-Type", contentType)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		w.Write(body)
	}
}

// etagMatch: schwacher Vergleich nach RFC 9110 §13.1.2 (If-None-Match).
func etagMatch(header, etag string) bool {
	for _, t := range strings.Split(header, ",") {
		t = strings.TrimSpace(t)
		if t == "*" || strings.TrimPrefix(t, "W/") == etag {
			return true
		}
	}
	return false
}

// Recover fängt Panics ab und antwortet mit der 500-Seite (ohne Details).
// Im CGI-Modus würde der Prozess sonst ohne Antwort abbrechen.
func (p *Public) Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v == http.ErrAbortHandler {
				panic(v)
			}
			slog.Error("panic", "path", r.URL.Path, "err", v, "stack", string(debug.Stack()))
			p.Error(w, r, http.StatusInternalServerError)
		}()
		next.ServeHTTP(w, r)
	})
}

// SecurityHeaders setzt die Sicherheits-Header für alle Antworten: CSP überall
// (öffentlich siehe csp.go, ab Session 4.7), unter /admin/* zusätzlich
// no-store. Handler dürfen sie verschärfen oder (statische Admin-Dateien:
// immutable; öffentliche Seiten: Quellen der Module) gezielt überschreiben.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		if isAdminPath(r.URL.Path) {
			h.Set("Content-Security-Policy", adminCSP)
			h.Set("Cache-Control", "no-store")
		} else {
			h.Set("Content-Security-Policy", publicCSPDefault)
		}
		next.ServeHTTP(w, r)
	})
}
