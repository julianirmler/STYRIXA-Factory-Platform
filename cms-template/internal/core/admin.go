package core

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// Admin-Shell (Session 1.4, ADR-002): html/template + vendortes htmx.
// Layout, Navigation und statische Dateien liegen im Kern; jedes Modul bettet
// seine eigenen Templates per embed im Modulpaket ein. Nicht gewählte Module
// sind nicht im Binary – ihre Templates also auch nicht.

//go:embed admin/static/* admin/templates/*.html admin/templates/core/*.html admin/help/*.html
var adminFS embed.FS

// htmxFile ist die vendorte htmx-Version (siehe admin/VENDOR.md).
const htmxFile = "htmx-2.0.11.min.js"

const (
	pathAdminStatic = "/admin/static/"
	// CSP des Admins: nur eigene Dateien, keine Inline-Skripte oder -Styles.
	adminCSP = "default-src 'self'; base-uri 'none'; object-src 'none'; form-action 'self'; frame-ancestors 'none'"
)

// AdminTemplates implementiert ein Modul, das Admin-Seiten mitbringt.
// Templates() liefert *.html-Dateien (auch in Unterordnern); der Kern legt jede
// Datei unter dem Namen „<modul-id>/<pfad>“ ab, z. B. „shop/placeholder.html“.
// Eine Datei ist der Inhalt einer Seite, das Layout kommt vom Kern.
type AdminTemplates interface {
	Templates() fs.FS
}

// AdminAssets implementiert ein Modul, das statische Admin-Dateien (JS, CSS)
// mitbringt – per embed im Modulpaket, also nur im Binary, wenn das Modul
// gewählt ist (ADR-002). Assets() liefert Dateien auf oberster Ebene; im
// Template heißen sie „<modul-id>/<datei>“, z. B. {{asset "content/editor.js"}}.
// Sie liegen unter /admin/static/ (wie die Kern-Dateien ohne Login abrufbar –
// nichts Geheimes) mit Inhalts-Hash im Namen.
type AdminAssets interface {
	Assets() fs.FS
}

// ExtEditor ist der Erweiterungspunkt der Editor-Seite (Content). Ein Skript
// an diesem Punkt darf window.StyrixaMediaPicker setzen:
//
//	{ pick(): Promise<Bild | null> }
//	Bild = {url, alt, width, height, variants: [{url, width}]}
//
// Der Bild-Block bietet dann „Aus Mediathek wählen“ an (Media, Session 4.1).
//
// Für eigene Felder zur Seite (SEO, Session 4.2) enthält die Editor-Seite genau
// ein Element [data-styrixa-panels] mit data-page-id (ID der Seite),
// data-page-path (öffentlicher Pfad, z. B. „/leistungen“, ab D.1) und
// data-csrf; Skripte hängen dort eigene Abschnitte an (am besten als
// <section class="card">) und speichern selbst.
//
// Im Block-Modus meldet der Editor den aktuellen Inhalt (beim Start und bei
// jeder Änderungsprüfung, also mindestens alle 5 s) als Ereignis an document:
//
//	"styrixa:editor-blocks", detail = {types: ["paragraph", "answer", …]}
//
// (GEO-Hinweis auf fehlende Antwort-Blöcke, Session 4.3). Im HTML-Modus kommt
// das Ereignis nie.
const ExtEditor = "editor"

// AdminExtensions implementiert ein Modul, das Skripte an Erweiterungspunkte
// fremder Admin-Seiten hängt, ohne dass sich die Module kennen. Die Werte
// sind Namen eigener Assets (AdminAssets, ohne „<id>/“), z. B.
// {core.ExtEditor: {"media-picker.js", "media.css"}}. Im Template der Seite:
//
//	{{range extensions "editor"}}{{if .Style}}<link rel="stylesheet" href="{{.URL}}">
//	{{else}}<script src="{{.URL}}" defer></script>{{end}}{{end}}
type AdminExtensions interface {
	AdminExtensions() map[string][]string
}

// ExtAsset ist eine Datei an einem Erweiterungspunkt.
type ExtAsset struct {
	URL   string
	Style bool // .css → <link rel="stylesheet">, sonst <script>
}

// AdminRenderer rendert eine Seite im Admin-Layout. Module erhalten ihn über
// Deps.Admin; er ist nil, wenn kein Admin gemountet ist (Tests).
type AdminRenderer interface {
	Render(w http.ResponseWriter, r *http.Request, status int, p AdminPage)
}

// AdminHome implementiert höchstens ein Modul (Dashboard, Session 3.4): Es
// registriert GET /admin selbst, der Kern lässt dann seine schlichte
// Willkommensseite weg. Ohne ein solches Modul bleibt sie (Tests, Builds ohne
// mod_dashboard).
type AdminHome interface {
	AdminHome()
}

// AdminPage beschreibt eine Admin-Seite.
type AdminPage struct {
	Title    string // Überschrift und Teil des <title>
	Template string // „<modul-id>/<datei>“
	Data     any    // im Template als .Data
	// StyleNonce erlaubt <style>-Elemente mit der Nonce .StyleNonce (pro
	// Anfrage neu) und data:-Bilder, z. B. für vendorte Skripte, die ihr CSS
	// selbst einfügen (Editor.js). Skripte bleiben auf 'self' beschränkt.
	StyleNonce bool
	// Focus rendert ohne Navigation (Fokusmodus, z. B. Editor): Die Seite
	// bringt ihre eigene Kopfzeile mit, die Überschrift kommt nicht vom Layout.
	Focus bool
}

// AdminPlaceholder liefert einen Handler für eine Seite, die noch nicht gebaut
// ist. Er benutzt das Kern-Template, das Modul braucht dafür keines.
func AdminPlaceholder(d Deps, title string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if d.Admin == nil {
			http.Error(w, "Diese Seite ist noch nicht verfügbar.", http.StatusNotImplemented)
			return
		}
		d.Admin.Render(w, r, http.StatusOK, AdminPage{Title: title, Template: "core/placeholder.html"})
	}
}

// Admin ist die Admin-Shell. Jedes Seiten-Template wird beim ersten Render
// geparst und behalten – es stammt aus dem Binary, ist also kein Zustand, der
// veralten kann. Beim Start alle zu parsen kostet Speicher (M1: RSS < 20 MB) und
// im CGI-Modus Zeit bei jeder Anfrage. Syntaxfehler findet CheckTemplates (Tests).
type Admin struct {
	mods     []Module // für Rechtliches (LegalPages, ShopReadiness)
	db       *sql.DB
	settings Settings
	nav      []NavItem
	layout   *template.Template
	mu       sync.Mutex             // schützt adminPage.tmpl und adminAsset.url
	pages    map[string]*adminPage  // Template-Name → Quelle, geparst beim ersten Render
	assets   map[string]*adminAsset // Dateiname ohne Hash („content-editor.js“) → Datei
	exts     map[string][]string    // Erweiterungspunkt → Dateien „<id>/<datei>“ (AdminExtensions)
	home     string                 // ID des Moduls mit AdminHome, "" = Kern-Startseite
	help     *Help                  // Lotse (L.1), Index lazy

	Mail Mailer // Testmail auf „Website“; nil = SMTPMailer aus den Settings
}

// adminAsset verweist auf eine eingebettete Datei. Der Inhalt bleibt im
// Binary (embed) und wird pro Anfrage gestreamt – nicht beim Start in den
// Heap kopiert (≈ 440 KB mit Editor.js, doppelt über das GC-Ziel; M1: RSS < 20 MB).
// Den Hash berechnet erst der erste Gebrauch: Alle Dateien beim Start zu lesen
// macht sie resident und kostet im CGI-Modus Zeit bei jeder Anfrage.
type adminAsset struct {
	fsys fs.FS
	name string
	stem string // Anfang des URL-Dateinamens, z. B. „content-editor“
	url  string // URL-Dateiname mit Inhalts-Hash; "" = noch nicht berechnet
}

// NewAdmin baut die Shell aus Kern-Layout und den Templates aller Module.
func NewAdmin(db *sql.DB, settings Settings, mods []Module) (*Admin, error) {
	a := &Admin{mods: mods, db: db, settings: settings, pages: map[string]*adminPage{},
		assets: map[string]*adminAsset{}, help: NewHelp(mods)}
	for _, m := range mods {
		if _, ok := m.(AdminHome); ok {
			if a.home != "" {
				return nil, fmt.Errorf("admin: Module %q und %q liefern beide die Admin-Startseite", a.home, m.ID())
			}
			a.home = m.ID()
		}
	}
	if err := a.loadAssets(mods); err != nil {
		return nil, err
	}
	a.exts = map[string][]string{}
	for _, m := range mods {
		ae, ok := m.(AdminExtensions)
		if !ok {
			continue
		}
		for point, files := range ae.AdminExtensions() {
			for _, f := range files {
				name := m.ID() + "/" + f
				if a.assets[assetKey(name)] == nil {
					return nil, fmt.Errorf("admin: Erweiterung %q von %s: unbekannte Datei %q", point, m.ID(), name)
				}
				a.exts[point] = append(a.exts[point], name)
			}
		}
	}

	a.nav = []NavItem{{Label: "Übersicht", Path: "/admin", Icon: "layout-dashboard", Role: RoleAuthor, Order: 0},
		{Label: "Rechtliches", Path: PathLegal, Icon: "scale", Order: 89},
		{Label: "Datenschutz", Path: PathPrivacy, Icon: "shield", Order: 89},
		{Label: "Website", Path: PathSite, Icon: "globe", Order: 90}}
	for _, m := range mods {
		a.nav = append(a.nav, m.AdminNav()...)
	}
	sort.SliceStable(a.nav, func(i, j int) bool { return a.nav[i].Order < a.nav[j].Order })

	layout, err := template.New("layout.html").Funcs(template.FuncMap{"asset": a.assetURL, "extensions": a.extensionURLs, "icon": adminIcon}).
		ParseFS(adminFS, "admin/templates/layout.html")
	if err != nil {
		return nil, fmt.Errorf("admin: Layout: %w", err)
	}
	a.layout = layout
	coreFS, _ := fs.Sub(adminFS, "admin/templates/core")
	if err := a.addPages(CoreID, coreFS); err != nil {
		return nil, err
	}
	for _, m := range mods {
		at, ok := m.(AdminTemplates)
		if !ok {
			continue
		}
		if fsys := at.Templates(); fsys != nil {
			if err := a.addPages(m.ID(), fsys); err != nil {
				return nil, err
			}
		}
	}
	return a, nil
}

// adminPage ist die Quelle eines Seiten-Templates; tmpl = nil bis zum ersten Render.
type adminPage struct {
	fsys fs.FS
	file string
	tmpl *template.Template
}

// addPages merkt jede *.html-Datei von fsys unter „<id>/<pfad>“ vor.
func (a *Admin) addPages(id string, fsys fs.FS) error {
	return fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path.Ext(p) != ".html" {
			return err
		}
		a.pages[id+"/"+p] = &adminPage{fsys: fsys, file: p}
		return nil
	})
}

// page liefert ein Template; beim ersten Mal wird die Datei als Inhalt
// („content“) in eine eigene Kopie des Layouts geparst. So kollidieren
// gleichnamige Hilfs-Templates verschiedener Module nicht.
func (a *Admin) page(name string) (*template.Template, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p, ok := a.pages[name]
	if !ok {
		return nil, fmt.Errorf("admin: Template %s fehlt", name)
	}
	if p.tmpl != nil {
		return p.tmpl, nil
	}
	src, err := fs.ReadFile(p.fsys, p.file)
	if err != nil {
		return nil, err
	}
	t, err := a.layout.Clone()
	if err != nil {
		return nil, err
	}
	if _, err := t.New("content").Parse(string(src)); err != nil {
		return nil, fmt.Errorf("admin: Template %s: %w", name, err)
	}
	p.tmpl = t
	return t, nil
}

// CheckTemplates parst alle Templates (Tests, nicht beim Start).
func (a *Admin) CheckTemplates() error {
	for name := range a.pages {
		if _, err := a.page(name); err != nil {
			return err
		}
	}
	return nil
}

// loadAssets legt alle statischen Dateien unter einem Namen mit Inhalts-Hash ab
// (admin.css → admin.3f2a…9c.css). Damit dürfen Browser sie für immer cachen.
// Modul-Dateien heißen im Template „<id>/<datei>“, in der URL „<id>-<datei>“.
func (a *Admin) loadAssets(mods []Module) error {
	core, _ := fs.Sub(adminFS, "admin/static")
	if err := a.addAssets(core, ""); err != nil {
		return err
	}
	for _, m := range mods {
		am, ok := m.(AdminAssets)
		if !ok {
			continue
		}
		if fsys := am.Assets(); fsys != nil {
			if err := a.addAssets(fsys, m.ID()); err != nil {
				return fmt.Errorf("admin: Dateien von %s: %w", m.ID(), err)
			}
		}
	}
	return nil
}

func (a *Admin) addAssets(fsys fs.FS, id string) error {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		key := e.Name()
		if id != "" {
			key = id + "-" + key
		}
		if a.assets[key] != nil {
			return fmt.Errorf("doppelte Datei %s", key)
		}
		a.assets[key] = &adminAsset{fsys: fsys, name: e.Name(), stem: strings.TrimSuffix(key, path.Ext(key))}
	}
	return nil
}

// assetKey: „<id>/<datei>“ → „<id>-<datei>“ (Schlüssel in assets).
func assetKey(name string) string { return strings.Replace(name, "/", "-", 1) }

// urlName liefert den URL-Dateinamen mit Hash; gerechnet wird beim ersten Mal.
func (a *Admin) urlName(f *adminAsset) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if f.url != "" {
		return f.url, nil
	}
	src, err := f.fsys.Open(f.name)
	if err != nil {
		return "", err
	}
	defer src.Close()
	h := sha256.New()
	if _, err := io.Copy(h, src); err != nil {
		return "", err
	}
	f.url = f.stem + "." + hex.EncodeToString(h.Sum(nil)[:5]) + path.Ext(f.name)
	return f.url, nil
}

func (a *Admin) assetURL(name string) (string, error) {
	f := a.assets[assetKey(name)]
	if f == nil {
		return "", fmt.Errorf("admin: unbekannte Datei %q", name)
	}
	u, err := a.urlName(f)
	return pathAdminStatic + u, err
}

// extensionURLs liefert die Dateien aller Module an einem Erweiterungspunkt
// (Modul-Reihenfolge); leer, wenn niemand ihn nutzt.
func (a *Admin) extensionURLs(point string) ([]ExtAsset, error) {
	var out []ExtAsset
	for _, name := range a.exts[point] {
		u, err := a.assetURL(name)
		if err != nil {
			return nil, err
		}
		out = append(out, ExtAsset{URL: u, Style: path.Ext(name) == ".css"})
	}
	return out, nil
}

// Mount registriert Startseite und statische Dateien.
func (a *Admin) Mount(mux *http.ServeMux) {
	if a.home == "" {
		mux.Handle("GET /admin", RequireRole(RoleAuthor, a.dashboard))
		mux.Handle("GET /admin/{$}", RequireRole(RoleAuthor, a.dashboard))
	}
	mux.HandleFunc("GET "+PathSite, a.siteAdmin(a.site))
	mux.HandleFunc("POST "+PathSite, a.siteAdmin(a.saveSite))
	mux.HandleFunc("POST "+PathSite+"/mail", a.siteAdmin(a.saveMail))
	mux.HandleFunc("POST "+PathSite+"/mail/test", a.siteAdmin(a.testMail))
	mux.HandleFunc("POST "+PathSite+"/cron", a.siteAdmin(a.saveCron))
	mux.HandleFunc("GET /admin/rechtliches", a.siteAdmin(a.legal))
	mux.HandleFunc("POST /admin/rechtliches/betreiber", a.siteAdmin(a.saveOperator))
	mux.HandleFunc("POST /admin/rechtliches/register", a.siteAdmin(a.assignLegal))
	mux.HandleFunc("POST /admin/rechtliches/vorlage", a.siteAdmin(a.createLegal))
	mux.HandleFunc("GET /admin/datenschutz", a.siteAdmin(a.privacy))
	mux.HandleFunc("POST /admin/datenschutz/auskunft", a.siteAdmin(a.privacyExport))
	mux.HandleFunc("POST /admin/datenschutz/anonymisieren", a.siteAdmin(a.privacyAnonymize))
	mux.Handle("GET "+PathHelp, RequireRole(RoleAuthor, a.helpCenter))
	mux.Handle("GET "+PathHelp+"/{id}", RequireRole(RoleAuthor, a.helpArticle))
	mux.HandleFunc("GET "+pathAdminStatic+"{file}", a.static)
}

func (a *Admin) dashboard(w http.ResponseWriter, r *http.Request) {
	a.Render(w, r, http.StatusOK, AdminPage{Title: "Übersicht", Template: "core/dashboard.html",
		Data: map[string]any{"Tasks": CollectTasks(r.Context(), a.mods, CurrentRole(r.Context()))}})
}

func (a *Admin) static(w http.ResponseWriter, r *http.Request) {
	// „content-editor.3f2a…9c.js“ → Schlüssel „content-editor.js“; der Hash muss passen.
	// Schriften (.woff2) gibt es zusätzlich unter ihrem Namen ohne Hash: admin.css
	// verweist relativ auf sie, und der Name trägt bereits die Version.
	file := r.PathValue("file")
	ext := path.Ext(file)
	stem := strings.TrimSuffix(file, ext)
	f := a.assets[strings.TrimSuffix(stem, path.Ext(stem))+ext]
	var u string
	var err error
	if ff := a.assets[file]; ext == ".woff2" && ff != nil {
		f, u = ff, file
	} else if f != nil {
		u, err = a.urlName(f)
	}
	if f == nil {
		http.NotFound(w, r)
		return
	}
	var src fs.File
	var info fs.FileInfo
	if err == nil && u == file {
		if src, err = f.fsys.Open(f.name); err == nil {
			defer src.Close()
			info, err = src.Stat()
		}
	}
	if err != nil {
		slog.Error("admin: Datei nicht lesbar", "file", f.name, "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	if u != file {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	ct := mime.TypeByExtension(ext)
	if ext == ".woff2" {
		ct = "font/woff2" // fehlt in Gos eingebauter Tabelle
	}
	h.Set("Content-Type", ct)
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	if r.Method == http.MethodHead {
		return
	}
	io.Copy(w, src)
}

type adminNavView struct {
	NavItem
	Active bool
	Badge  string // aus NavBadges, z. B. „3 offen“
}

type adminView struct {
	SiteTitle, Title, Email, CSRF, HtmxConfig string
	StyleNonce                                string // nur bei AdminPage.StyleNonce
	Nav                                       []adminNavView
	Data                                      any
	Focus                                     bool         // AdminPage.Focus
	Role, RoleLabel                           string       // Rolle des Kontos
	Initials                                  string       // aus der E-Mail, z. B. „JI“
	TwoFA                                     bool         // zweiter Faktor eingerichtet
	Help                                      *HelpArticle // Kontexthilfe der Seite (L.1); nil = Hilfe-Center
}

// htmxConfig: keine Inline-Styles (CSP), kein eval, keine Skripte aus Antworten.
const htmxConfig = `{"includeIndicatorStyles":false,"allowEval":false,"allowScriptTags":false}`

// Render rendert p im Layout. Nur hinter Auth.Require aufrufen.
func (a *Admin) Render(w http.ResponseWriter, r *http.Request, status int, p AdminPage) {
	ctx := r.Context()
	t, err := a.page(p.Template)
	if err != nil {
		slog.Error("admin: Template", "template", p.Template, "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	v := adminView{Title: p.Title, CSRF: CSRFToken(ctx), HtmxConfig: htmxConfig, Data: p.Data, Focus: p.Focus}
	csp := adminCSP
	if p.StyleNonce {
		v.StyleNonce = newNonce()
		csp = adminCSPWithStyleNonce(v.StyleNonce)
	}
	if id, ok := CurrentUser(ctx); ok && a.db != nil { // db = nil nur in Tests
		if err := a.db.QueryRowContext(ctx, `SELECT email FROM core_users WHERE id = ?`, id).Scan(&v.Email); err != nil {
			slog.Error("admin: Benutzer nicht lesbar", "err", err)
			http.Error(w, msgInternal, http.StatusInternalServerError)
			return
		}
		v.Initials = initials(v.Email)
		if sf := secondFactor(a.mods); sf != nil {
			on, err := sf.TwoFactorEnabled(ctx, id)
			if err != nil {
				slog.Error("admin: 2FA-Status nicht lesbar", "err", err) // nur Anzeige
			}
			v.TwoFA = on
		}
	}
	if a.settings != nil {
		if title, err := a.settings.Get(ctx, KeySiteTitle); err == nil {
			v.SiteTitle = title
		}
	}
	if v.SiteTitle == "" {
		v.SiteTitle = "STYRIXA"
	}
	role := CurrentRole(ctx)
	v.Role, v.RoleLabel = role, RoleLabel(role)
	if art := a.help.ForPattern(r.Pattern); art != nil && RoleAtLeast(role, art.Role) {
		v.Help = art
	}
	badges := a.navBadges(r)
	for _, n := range a.nav {
		if !RoleAtLeast(role, n.Role) {
			continue // Mindestrolle nicht erreicht (leer = Admin)
		}
		active := r.URL.Path == n.Path || (n.Path != "/admin" && strings.HasPrefix(r.URL.Path, n.Path+"/"))
		v.Nav = append(v.Nav, adminNavView{NavItem: n, Active: active, Badge: badges[n.Path]})
	}

	var buf bytes.Buffer // erst komplett rendern: bei Fehlern eine saubere 500
	if err := t.ExecuteTemplate(&buf, "layout.html", v); err != nil {
		slog.Error("admin: Template", "template", p.Template, "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	h.Set("Content-Security-Policy", csp)
	w.WriteHeader(status)
	w.Write(buf.Bytes())
}

// navBadges sammelt die Badges aller Module. Fehler kosten nur das Badge.
func (a *Admin) navBadges(r *http.Request) map[string]string {
	out := map[string]string{}
	for _, m := range a.mods {
		nb, ok := m.(NavBadges)
		if !ok {
			continue
		}
		got, err := nb.NavBadges(r.Context())
		if err != nil {
			slog.Error("admin: Navigations-Hinweise nicht lesbar", "module", m.ID(), "err", err)
			continue
		}
		for k, v := range got {
			out[k] = v
		}
	}
	return out
}

// initials: „julian.irmler@…“ → „JI“, „office@…“ → „O“.
func initials(email string) string {
	local, _, _ := strings.Cut(email, "@")
	var out []rune
	for _, part := range strings.FieldsFunc(local, func(r rune) bool { return r == '.' || r == '_' || r == '-' || r == '+' }) {
		for _, c := range part {
			if unicode.IsLetter(c) || unicode.IsDigit(c) {
				out = append(out, unicode.ToUpper(c))
				break
			}
		}
		if len(out) == 2 {
			break
		}
	}
	return string(out)
}

// AdminStyleURL ist die URL von admin.css mit Inhalts-Hash – für Seiten außerhalb
// der Admin-Shell (Anmeldung, Einrichtung). Gleich wie {{asset "admin.css"}}.
var AdminStyleURL = sync.OnceValue(func() string {
	b, err := fs.ReadFile(adminFS, "admin/static/admin.css")
	if err != nil {
		panic("admin: admin.css fehlt im Binary") // eingebettet, kann nicht fehlen
	}
	h := sha256.Sum256(b)
	return pathAdminStatic + "admin." + hex.EncodeToString(h[:5]) + ".css"
})

// standaloneCSP gilt für Anmeldung und Einrichtung: nur eigenes Stylesheet und
// eigene Schriften, keine Skripte, keine Inline-Stile (Session D.1).
const standaloneCSP = "default-src 'none'; style-src 'self'; font-src 'self'; img-src 'self'; form-action 'self'; frame-ancestors 'none'"

// standaloneFuncs: Template-Funktionen der Seiten außerhalb der Shell.
var standaloneFuncs = template.FuncMap{"style": AdminStyleURL}

// newNonce liefert 128 Bit Zufall, Base64url ohne Padding – pro Anfrage neu
// (CSP-Nonce; keine Zeichen, die html/template in Attributen maskiert).
func newNonce() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // crypto/rand scheitert nicht (Go ≥ 1.24 bricht sonst ab)
	return base64.RawURLEncoding.EncodeToString(b)
}

// adminCSPWithStyleNonce: wie adminCSP, zusätzlich <style> mit dieser Nonce
// und data:-Bilder (vendortes CSS nutzt SVG-Masken als data:-URL).
func adminCSPWithStyleNonce(nonce string) string {
	return adminCSP + "; style-src 'self' 'nonce-" + nonce + "'; img-src 'self' data:"
}

// FontInterFile ist die vendorte Inter-Schrift (variabel, latin, OFL; siehe
// admin/VENDOR.md).
const FontInterFile = "inter-latin-wght-5.3.0.woff2"

// FontInter liefert die vendorte Inter-Schrift (woff2) – für Grafiken, die
// ihre Schrift eingebettet brauchen (EU-Garantielabel als SVG, Session 5.3).
func FontInter() ([]byte, error) {
	return fs.ReadFile(adminFS, "admin/static/"+FontInterFile)
}
