package core

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/template/parse"
)

// Hochgeladene Themes (Session 4.6). Das Themes-Modul legt sie im Datenordner
// ab; der Kern fragt pro Anfrage, welches aktiv ist, und parst jede Version
// einmal pro Prozess (CGI-tauglich: Wahrheit bleibt die Platte, ein Wechsel
// wirkt ab der nächsten Anfrage). Ohne aktives Theme gilt das eingebaute
// Layout (PublicTheme bzw. Kern).

// ActiveTheme ist das aktive hochgeladene Theme.
type ActiveTheme struct {
	// Key bestimmt die Identität (z. B. „<id>@<version>“): gleicher Key =
	// gleiche Dateien. Versionen sind unveränderlich.
	Key string
	ID  string // Theme-ID, z. B. für Design-Tokens je Theme
	// Name zur Anzeige.
	Name string
	// Templates ist der Ordner templates/ des Themes (layout.html, page.html,
	// home.html, 404.html, partials/…).
	Templates fs.FS
	// Asset bildet „css/theme.css“ (Pfad unter assets/) auf eine URL ab;
	// unbekannt → Fehler.
	Asset func(name string) (string, error)
	// Tokens aus theme.json (geprüft); nil = keine.
	Tokens *ThemeTokens
}

// ThemeTokens sind die Standard-Tokens eines Themes (Spezifikation v1). Das
// Design-Modul gibt sie aus, solange der Admin sie nicht überschreibt.
type ThemeTokens struct {
	Colors      map[string]string // primary, on-primary, … → #rrggbb
	FontHeading string            // CSS-Schriftstapel, geprüft mit FontStack
	FontBody    string
	Radius      string
	Space       string
	Container   string
}

// ThemeSource implementiert ein Modul, das hochgeladene Themes verwaltet.
// ok = false: keines aktiv. Höchstens ein Modul im Binary.
type ThemeSource interface {
	ActiveTheme(ctx context.Context) (t ActiveTheme, ok bool, err error)
}

// ActiveThemeOf fragt die Module nach dem aktiven hochgeladenen Theme (für
// Module, die sich danach richten, z. B. Design).
func ActiveThemeOf(ctx context.Context, mods []Module) (ActiveTheme, bool, error) {
	for _, m := range mods {
		if ts, ok := m.(ThemeSource); ok {
			return ts.ActiveTheme(ctx)
		}
	}
	return ActiveTheme{}, false, nil
}

// source liefert den Template-Satz für diese Anfrage. Fehler des Themes
// führen zum eingebauten Layout – die Website bleibt erreichbar.
func (p *Public) source(ctx context.Context) *tmplSource {
	if p.themes == nil {
		return p.static
	}
	at, ok, err := p.themes.ActiveTheme(ctx)
	if err != nil {
		slog.Error("public: aktives Theme", "err", err)
		return p.static
	}
	if !ok {
		return p.static
	}
	p.themeMu.Lock()
	defer p.themeMu.Unlock()
	if p.dynKey != at.Key {
		p.dynKey, p.dyn = at.Key, nil
		src, _, err := readTheme(p.static, at.Templates, at.Asset, false)
		if err != nil {
			slog.Error("public: Theme nicht ladbar", "theme", at.Key, "err", err)
		} else {
			p.dyn = src
		}
	}
	if p.dyn == nil {
		return p.static
	}
	return p.dyn
}

// themeFile sind die Seiten, die ein Theme liefern darf (500 nicht: die
// Fehlerseite bleibt die des Kerns im Theme-Layout).
var themePages = []string{PublicContent, PublicHome, PublicNotFound, PublicImprint}

// readTheme liest alle *.html unter fsys. Seiten und Partials kommen in den
// Satz, fehlende Seiten aus base. strict (Upload): layout.html und page.html
// sind Pflicht. Weitere Dateien (shop/…) liefert others.
func readTheme(base *tmplSource, fsys fs.FS, asset func(string) (string, error), strict bool) (*tmplSource, map[string]string, error) {
	if fsys == nil {
		return nil, nil, errors.New("keine Templates")
	}
	if asset == nil {
		asset = func(string) (string, error) { return "", errNoThemeAssets }
	}
	s := newTmplSource(asset)
	others := map[string]string{}
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || path.Ext(name) != ".html" {
			return nil
		}
		b, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		switch {
		case name == PublicLayout:
			s.srcs[name], s.origin[name] = string(b), name
		case contains(themePages, name):
			s.srcs[name], s.origin[name] = string(b), name
			s.home = s.home || name == PublicHome
		case strings.HasPrefix(name, "partials/"):
			s.partials[name] = string(b)
		default:
			others[name] = string(b)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	for _, need := range []string{PublicLayout, PublicContent} {
		if _, ok := s.srcs[need]; !ok && (strict || need == PublicLayout) {
			return nil, nil, fmt.Errorf("templates/%s fehlt", need)
		}
	}
	for _, name := range append([]string{PublicLayout}, publicPages...) {
		if _, ok := s.srcs[name]; !ok {
			s.srcs[name], s.origin[name] = base.srcs[name], base.origin[name]
		}
	}
	s.others = others
	return s, others, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ThemeError ist ein Prüffehler mit deutscher Meldung für den Admin.
type ThemeError string

func (e ThemeError) Error() string { return string(e) }

// maxProbeOutput begrenzt die Ausgabe des Probelaufs (gegen Templates, die
// sich gegenseitig vervielfachen).
const maxProbeOutput = 2 << 20

// CheckTheme prüft die Templates eines hochgeladenen Themes wie zur Laufzeit:
// Pflichtdateien, Pflicht-Hooks im Parse-Baum von layout.html, keine eigenen
// „stx:“-Definitionen, Parsen aller Dateien und ein Probelauf jeder Seite mit
// Beispieldaten in jeder Region. Fehler sind ThemeError (deutsch).
func CheckTheme(fsys fs.FS, asset func(string) (string, error)) error {
	base := newTmplSource(nil)
	coreFS, _ := fs.Sub(publicFS, "public/templates")
	for _, name := range append([]string{PublicLayout}, publicPages...) {
		b, err := fs.ReadFile(coreFS, name)
		if err != nil {
			return err
		}
		base.srcs[name], base.origin[name] = string(b), "core/"+name
	}
	src, others, err := readTheme(base, fsys, asset, true)
	if err != nil {
		return ThemeError("Theme: " + err.Error())
	}
	all := map[string]string{PublicLayout: src.srcs[PublicLayout]}
	for _, n := range themePages {
		if src.origin[n] == n {
			all[n] = src.srcs[n]
		}
	}
	for n, s := range src.partials {
		all[n] = s
	}
	for n, s := range others {
		all[n] = s
	}
	for _, name := range sortedKeys(all) {
		t, err := template.New(name).Funcs(publicFuncs(Regions[0], src.asset)).Parse(all[name])
		if err != nil {
			return ThemeError(fmt.Sprintf("templates/%s: %s", name, cleanTmplErr(err)))
		}
		for _, d := range t.Templates() {
			if strings.HasPrefix(d.Name(), "stx:") || d.Name() == "stx" {
				return ThemeError(fmt.Sprintf("templates/%s: „%s“ ist für das CMS reserviert.", name, d.Name()))
			}
		}
		if need := ShopHooks[name]; need != nil { // Preisangaben und Pflichtangaben (5.3)
			calls := map[string]bool{}
			for _, d := range t.Templates() {
				if d.Tree != nil {
					templateCalls(d.Tree.Root, calls)
				}
			}
			for _, hook := range need {
				if !calls[hook] {
					return ThemeError(fmt.Sprintf("templates/%s: Pflicht-Hook {{ template \"%s\" … }} fehlt (Preis- und Pflichtangaben gibt das CMS aus).", name, hook))
				}
			}
		}
		if name == PublicLayout {
			calls := map[string]bool{}
			templateCalls(t.Tree.Root, calls)
			for _, hook := range []struct{ name, syntax string }{
				{"stx:head", `{{ template "stx:head" . }}`},
				{"stx:foot", `{{ template "stx:foot" . }}`},
				{"content", `{{ block "content" . }}{{ end }}`},
			} {
				if !calls[hook.name] {
					return ThemeError(fmt.Sprintf("templates/layout.html: Pflicht-Hook %s fehlt.", hook.syntax))
				}
			}
		}
	}
	for _, region := range Regions {
		layout, err := src.parseLayout(region)
		if err != nil {
			return ThemeError(cleanTmplErr(err))
		}
		for _, name := range sortedKeys(others) {
			if _, err := src.withContent(layout, others[name], name); err != nil {
				return ThemeError(cleanTmplErr(err))
			}
		}
		pages, err := src.parse(region)
		if err != nil {
			return ThemeError(cleanTmplErr(err))
		}
		for _, name := range []string{PublicContent, PublicHome, PublicNotFound, PublicError} {
			for _, v := range sampleViews(region, name) {
				w := &limitWriter{max: maxProbeOutput}
				if err := pages[name].ExecuteTemplate(w, PublicLayout, v); err != nil {
					file := src.origin[name]
					if errors.Is(err, errProbeTooLarge) {
						return ThemeError(fmt.Sprintf("templates/%s: Ausgabe über 2 MB – Templates rufen sich zu oft gegenseitig auf.", file))
					}
					return ThemeError(fmt.Sprintf("templates/%s (Probelauf, %s): %s", strings.TrimPrefix(file, "core/"), region, cleanTmplErr(err)))
				}
			}
		}
	}
	return nil
}

// cleanTmplErr kürzt „public: “ und „html/template:“-Präfixe.
func cleanTmplErr(err error) string {
	s := strings.TrimPrefix(err.Error(), "public: ")
	return strings.TrimPrefix(s, "html/template:")
}

// templateCalls sammelt die Namen aller {{template}}-Aufrufe (auch {{block}}).
func templateCalls(n parse.Node, out map[string]bool) {
	switch n := n.(type) {
	case *parse.ListNode:
		if n == nil {
			return
		}
		for _, c := range n.Nodes {
			templateCalls(c, out)
		}
	case *parse.TemplateNode:
		out[n.Name] = true
	case *parse.IfNode:
		templateCalls(n.List, out)
		templateCalls(n.ElseList, out)
	case *parse.RangeNode:
		templateCalls(n.List, out)
		templateCalls(n.ElseList, out)
	case *parse.WithNode:
		templateCalls(n.List, out)
		templateCalls(n.ElseList, out)
	}
}

var errProbeTooLarge = errors.New("Ausgabe zu groß")

type limitWriter struct{ n, max int }

func (w *limitWriter) Write(b []byte) (int, error) {
	w.n += len(b)
	if w.n > w.max {
		return 0, errProbeTooLarge
	}
	return len(b), nil
}

var _ io.Writer = (*limitWriter)(nil)

// sampleOperator: Beispiel-Betreiber für den Probelauf von impressum.html.
var sampleOperator = Operator{Name: "Beispiel GmbH", LegalForm: "gmbh", Street: "Hauptplatz 1", Zip: "8010", City: "Graz",
	Country: "AT", Phone: "+43 316 123456", Email: "office@example.at", RegisterNo: "FN 123456a",
	RegisterCourt: "Landesgericht für ZRS Graz", VATID: "ATU12345678", Chamber: "WKO Steiermark",
	Authority: "Magistrat Graz", ProfessionLaw: "Gewerbeordnung", Purpose: "Handel mit Waren aller Art",
	EditorialLine: "Information über Produkte", ADR: "yes", ADRBody: "Internetombudsstelle"}

// sampleViews sind Beispieldaten für den Probelauf: einmal voll, einmal leer.
func sampleViews(region, name string) []PublicView {
	status, title := 200, "Beispielseite"
	switch name {
	case PublicNotFound:
		status, title = 404, "Seite nicht gefunden"
	case PublicError:
		status, title = 500, "Interner Fehler"
	case PublicHome:
		title = ""
	}
	full := PublicView{Lang: region, SiteTitle: "Beispiel GmbH", Title: title, Status: status,
		Body: "<p>Beispielinhalt</p>", Description: "Kurzbeschreibung", Path: "/beispiel",
		Site: SiteInfo{Title: "Beispiel GmbH", Lang: region, Region: region, Logo: "/design/logo/beispiel.png",
			LogoWidth: 200, LogoHeight: 60, Legal: []Link{{"Impressum", "/impressum"}, {"Datenschutz", "/datenschutz"}}},
		Page: PageInfo{Title: title, Slug: "beispiel", Summary: "Kurz und klar beantwortet.", Content: "<p>Beispielinhalt</p>"},
		Menu: []MenuItem{{Title: "Leistungen", URL: "/leistungen", Active: true,
			Children: []MenuItem{{Title: "Webdesign", URL: "/leistungen/webdesign"}}}, {Title: "Kontakt", URL: "/kontakt"}},
		Year: 2026}
	full.LegalHook = LegalHook{Withdraw: PathWithdraw}
	empty := PublicView{Lang: region, Status: status, Site: SiteInfo{Lang: region, Region: region}}
	if name == PublicImprint { // .Data ist hier ImprintData (Session 5.1)
		full.Data = sampleOperator.Imprint("123456789")
		empty.Data = ImprintData{}
	}
	return []PublicView{full, empty}
}

// fontStackRE: kommagetrennte Familien, je in einfachen oder doppelten
// Anführungszeichen oder als Wörter (Georgia, system-ui, Segoe UI).
var fontStackRE = regexp.MustCompile(`^\s*(?:'[A-Za-z0-9 -]{1,40}'|"[A-Za-z0-9 -]{1,40}"|[A-Za-z][A-Za-z0-9-]*(?: [A-Za-z0-9-]+){0,3})(?:\s*,\s*(?:'[A-Za-z0-9 -]{1,40}'|"[A-Za-z0-9 -]{1,40}"|[A-Za-z][A-Za-z0-9-]*(?: [A-Za-z0-9-]+){0,3})){0,7}\s*$`)

// FontStack prüft einen CSS-Schriftstapel aus theme.json und schreibt ihn in
// einheitlicher Form (einfache Anführungszeichen, „, “ als Trenner).
func FontStack(s string) (string, bool) {
	if len(s) > 300 || !fontStackRE.MatchString(s) {
		return "", false
	}
	parts := strings.Split(s, ",")
	for i, f := range parts {
		parts[i] = strings.ReplaceAll(strings.TrimSpace(f), `"`, `'`)
	}
	return strings.Join(parts, ", "), true
}

// ThemeColorKeys sind die Farb-Tokens der Spezifikation v1 (Reihenfolge der
// Ausgabe) mit deutscher Bezeichnung.
var ThemeColorKeys = []struct{ Key, Label string }{
	{"primary", "Primärfarbe"},
	{"on-primary", "Text auf Primärfarbe"},
	{"surface", "Hintergrund"},
	{"on-surface", "Text"},
	{"muted", "Gedämpfter Text"},
	{"border", "Rahmen"},
	{"accent", "Akzent"},
}

// ThemeContrastPairs müssen WCAG AA (4,5 : 1) erfüllen: Text auf Fläche.
var ThemeContrastPairs = [][2]string{{"on-primary", "primary"}, {"on-surface", "surface"}, {"muted", "surface"}}

var (
	themeColorRE  = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	themeLengthRE = regexp.MustCompile(`^(\d{1,4})(\.\d{1,3})?(px|rem)$`)
)

// ThemeLengthLimits in px (rem × 16), inklusive.
var ThemeLengthLimits = map[string]struct {
	Label    string
	Min, Max float64
}{
	"radius":    {"Eckenradius", 0, 64},
	"space":     {"Abstand", 4, 64},
	"container": {"Containerbreite", 320, 1920},
}

// CheckThemeLength prüft eine Länge (radius, space, container).
func CheckThemeLength(key, v string) (string, error) {
	v = strings.TrimSpace(v)
	lim := ThemeLengthLimits[key]
	m := themeLengthRE.FindStringSubmatch(v)
	if m == nil {
		return "", ThemeError(fmt.Sprintf("%s: bitte eine Zahl mit px oder rem angeben, z. B. 16px oder 1rem.", lim.Label))
	}
	n, _ := strconv.ParseFloat(m[1]+m[2], 64)
	if m[3] == "rem" {
		n *= 16
	}
	if n < lim.Min || n > lim.Max {
		return "", ThemeError(fmt.Sprintf("%s: erlaubt sind %g bis %g px (%g bis %g rem).", lim.Label, lim.Min, lim.Max, lim.Min/16, lim.Max/16))
	}
	return v, nil
}

// CheckThemeTokens prüft Tokens aus theme.json und liefert sie normalisiert
// (Farben klein, Schriftstapel einheitlich). Leere Felder bleiben leer (=
// Standard des Design-Moduls); Farben nur vollständig oder gar nicht.
func CheckThemeTokens(t ThemeTokens) (ThemeTokens, error) {
	out := ThemeTokens{}
	if len(t.Colors) > 0 {
		out.Colors = map[string]string{}
		for k := range t.Colors {
			known := false
			for _, c := range ThemeColorKeys {
				known = known || c.Key == k
			}
			if !known {
				return ThemeTokens{}, ThemeError(fmt.Sprintf("Unbekannte Farbe „%s“ (erlaubt: primary, on-primary, surface, on-surface, muted, border, accent).", k))
			}
		}
		for _, c := range ThemeColorKeys {
			v := strings.TrimSpace(t.Colors[c.Key])
			if !themeColorRE.MatchString(v) {
				return ThemeTokens{}, ThemeError(fmt.Sprintf("Farbe „%s“ (%s): bitte als #RRGGBB angeben.", c.Key, c.Label))
			}
			out.Colors[c.Key] = strings.ToLower(v)
		}
		for _, p := range ThemeContrastPairs {
			if r := ContrastRatio(out.Colors[p[0]], out.Colors[p[1]]); r < 4.5 {
				return ThemeTokens{}, ThemeError(fmt.Sprintf("Kontrast zu gering: „%s“ auf „%s“ hat %s : 1, nötig sind mindestens 4,5 : 1 (WCAG AA).",
					p[0], p[1], strings.Replace(strconv.FormatFloat(math.Floor(r*100)/100, 'f', 2, 64), ".", ",", 1)))
			}
		}
	}
	for _, f := range []struct {
		in   string
		out  *string
		name string
	}{{t.FontHeading, &out.FontHeading, "heading"}, {t.FontBody, &out.FontBody, "body"}} {
		if f.in == "" {
			continue
		}
		s, ok := FontStack(f.in)
		if !ok {
			return ThemeTokens{}, ThemeError(fmt.Sprintf("Schrift „%s“: nur Schriftnamen mit Buchstaben, Ziffern, Leerzeichen und Bindestrich, durch Kommas getrennt (z. B. 'Inter', system-ui, sans-serif).", f.name))
		}
		*f.out = s
	}
	var err error
	for _, l := range []struct {
		key string
		in  string
		out *string
	}{{"radius", t.Radius, &out.Radius}, {"space", t.Space, &out.Space}, {"container", t.Container, &out.Container}} {
		if l.in == "" {
			continue
		}
		if *l.out, err = CheckThemeLength(l.key, l.in); err != nil {
			return ThemeTokens{}, err
		}
	}
	return out, nil
}

// ContrastRatio nach WCAG 2.x (relative Luminanz); a, b als #rrggbb.
func ContrastRatio(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func luminance(hex string) float64 {
	ch := func(i int) float64 {
		n, _ := strconv.ParseUint(hex[i:i+2], 16, 8)
		c := float64(n) / 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(1) + 0.7152*ch(3) + 0.0722*ch(5)
}
