package design

import (
	"encoding/json"
	"fmt"
	"github.com/julianirmler/styrixa-cms/internal/core"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Design-Tokens (Theme-Spezifikation v1): Farben, Schriften, Radius, Abstand,
// Container. Gespeichert als ein geprüfter JSON-Wert unter keyTokens; jede
// Ausgabe prüft erneut – ungültige Werte (z. B. von Hand in der DB) fallen auf
// den Standard zurück, statt ungeprüft ins CSS zu gelangen.

// colorKeys in Ausgabe-Reihenfolge, mit deutscher Bezeichnung für Meldungen.
var colorKeys = []struct{ Key, Label string }{
	{"primary", "Primärfarbe"},
	{"on-primary", "Text auf Primärfarbe"},
	{"surface", "Hintergrund"},
	{"on-surface", "Text"},
	{"muted", "Gedämpfter Text"},
	{"border", "Rahmen"},
	{"accent", "Akzent"},
}

// contrastPairs müssen WCAG AA (4,5 : 1) erfüllen: Text auf Fläche.
var contrastPairs = [][2]string{{"on-primary", "primary"}, {"on-surface", "surface"}, {"muted", "surface"}}

const minContrast = 4.5

// Systemschriften: feste Stapel ohne Anführungszeichen (keine Fremdladung).
var systemFonts = []struct{ ID, Label, Stack string }{
	{"system-sans", "Systemschrift (serifenlos)", "system-ui, -apple-system, Segoe UI, Roboto, Helvetica Neue, Arial, sans-serif"},
	{"system-serif", "Systemschrift (mit Serifen)", "Iowan Old Style, Palatino Linotype, Georgia, Cambria, serif"},
	{"system-mono", "Systemschrift (Festbreite)", "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace"},
}

// Tokens sind die gespeicherten Werte.
type Tokens struct {
	Colors    map[string]string `json:"color"`
	Heading   string            `json:"heading"` // ID einer Systemschrift oder Name eines hochgeladenen Fonts
	Body      string            `json:"body"`
	Radius    string            `json:"radius"`
	Space     string            `json:"space"`
	Container string            `json:"container"`
}

// defaultTokens entsprechen dem bisherigen Kern-Aussehen.
func defaultTokens() Tokens {
	return Tokens{
		Colors: map[string]string{
			"primary": "#1d4ed8", "on-primary": "#ffffff", "surface": "#fafafa", "on-surface": "#1c1f24",
			"muted": "#555b65", "border": "#e2e4e8", "accent": "#b45309",
		},
		Heading: "system-sans", Body: "system-sans",
		Radius: "6px", Space: "1rem", Container: "72rem",
	}
}

type inputError string

func (e inputError) Error() string { return string(e) }

var (
	colorRE  = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	lengthRE = regexp.MustCompile(`^(\d{1,4})(\.\d{1,3})?(px|rem)$`)
)

// lengthLimits in px (rem × 16), inklusive.
var lengthLimits = map[string]struct {
	Label    string
	Min, Max float64
}{
	"radius":    {"Eckenradius", 0, 64},
	"space":     {"Abstand", 4, 64},
	"container": {"Containerbreite", 320, 1920},
}

func checkLength(key, v string) (string, error) {
	v = strings.TrimSpace(v)
	lim := lengthLimits[key]
	m := lengthRE.FindStringSubmatch(v)
	if m == nil {
		return "", inputError(fmt.Sprintf("%s: bitte eine Zahl mit px oder rem angeben, z. B. 16px oder 1rem.", lim.Label))
	}
	n, _ := strconv.ParseFloat(m[1]+m[2], 64)
	px := n
	if m[3] == "rem" {
		px = n * 16
	}
	if px < lim.Min || px > lim.Max {
		return "", inputError(fmt.Sprintf("%s: erlaubt sind %g bis %g px (%g bis %g rem).", lim.Label, lim.Min, lim.Max, lim.Min/16, lim.Max/16))
	}
	return v, nil
}

// themeFont wählt die Schrift aus theme.json des aktiven Themes (Session 4.6).
const themeFont = "theme"

// themeCtx ist das aktive hochgeladene Theme aus Sicht des Design-Moduls:
// Tokens werden je Theme gespeichert (Entscheidung 02.12.2026), die Werte aus
// theme.json sind Standard. ID "" = eingebautes Layout (Vorlagen).
type themeCtx struct {
	ID, Name string
	Tokens   *core.ThemeTokens
}

// stack liefert den Schriftstapel des Themes für Überschriften oder Text.
func (c themeCtx) stack(heading bool) string {
	if c.Tokens == nil {
		return ""
	}
	if heading {
		return c.Tokens.FontHeading
	}
	return c.Tokens.FontBody
}

// checkTokens prüft alle Werte; families sind die hochgeladenen Schriften.
// Farben werden klein geschrieben gespeichert.
func checkTokens(t Tokens, families []string, th themeCtx) (Tokens, error) {
	out := Tokens{Colors: map[string]string{}}
	for _, c := range colorKeys {
		v := strings.TrimSpace(t.Colors[c.Key])
		if !colorRE.MatchString(v) {
			return Tokens{}, inputError(fmt.Sprintf("%s: bitte eine Farbe als #RRGGBB angeben.", c.Label))
		}
		out.Colors[c.Key] = strings.ToLower(v)
	}
	for _, p := range contrastPairs {
		if r := contrast(out.Colors[p[0]], out.Colors[p[1]]); r < minContrast {
			return Tokens{}, inputError(fmt.Sprintf("Kontrast zu gering: „%s“ auf „%s“ hat %s : 1, nötig sind mindestens 4,5 : 1 (WCAG AA).",
				label(p[0]), label(p[1]), strings.Replace(strconv.FormatFloat(math.Floor(r*100)/100, 'f', 2, 64), ".", ",", 1)))
		}
	}
	var err error
	for _, f := range []struct {
		in    string
		out   *string
		lbl   string
		stack string
	}{{t.Heading, &out.Heading, "Überschriften", th.stack(true)}, {t.Body, &out.Body, "Fließtext", th.stack(false)}} {
		if f.in == themeFont && f.stack != "" {
			*f.out = themeFont
			continue
		}
		if *f.out, err = checkFont(f.in, families); err != nil {
			return Tokens{}, inputError(fmt.Sprintf("Schrift für %s: %s", f.lbl, err))
		}
	}
	if out.Radius, err = checkLength("radius", t.Radius); err != nil {
		return Tokens{}, err
	}
	if out.Space, err = checkLength("space", t.Space); err != nil {
		return Tokens{}, err
	}
	if out.Container, err = checkLength("container", t.Container); err != nil {
		return Tokens{}, err
	}
	return out, nil
}

func label(key string) string {
	for _, c := range colorKeys {
		if c.Key == key {
			return c.Label
		}
	}
	return key
}

func checkFont(v string, families []string) (string, error) {
	for _, s := range systemFonts {
		if v == s.ID {
			return v, nil
		}
	}
	for _, f := range families {
		if v == f {
			return v, nil
		}
	}
	return "", inputError("bitte eine Systemschrift oder eine hochgeladene Schrift wählen.")
}

// fontStack bildet den CSS-Wert: hochgeladene Familie in Anführungszeichen
// (Name ist per familyRE geprüft) vor dem serifenlosen Systemstapel.
func fontStack(v, themeStack string) string {
	if v == themeFont {
		if s, ok := core.FontStack(themeStack); ok {
			return s
		}
		return systemFonts[0].Stack
	}
	for _, s := range systemFonts {
		if v == s.ID {
			return s.Stack
		}
	}
	return "'" + v + "', " + systemFonts[0].Stack
}

// contrast nach WCAG 2.x (relative Luminanz); a, b als #rrggbb.
func contrast(a, b string) float64 { return core.ContrastRatio(a, b) }

// tokenSets sind die gespeicherten Tokens je Theme-ID ("" = eingebautes
// Layout). Gespeichert als {"sets": {…}}; ein einzelner Tokens-Wert (vor
// Session 4.6) gilt als Eintrag "".
type tokenSets map[string]Tokens

func parseSets(raw string) tokenSets {
	out := tokenSets{}
	if raw == "" {
		return out
	}
	var v struct {
		Sets tokenSets `json:"sets"`
	}
	if json.Unmarshal([]byte(raw), &v) == nil && v.Sets != nil {
		return v.Sets
	}
	var t Tokens
	if json.Unmarshal([]byte(raw), &t) == nil && t.Colors != nil {
		out[""] = t
	}
	return out
}

func (s tokenSets) String() string {
	b, _ := json.Marshal(struct {
		Sets tokenSets `json:"sets"`
	}{s})
	return string(b)
}

// themeDefaults: Standard des Design-Moduls, überschrieben mit theme.json.
func themeDefaults(th themeCtx) Tokens {
	d := defaultTokens()
	if tt := th.Tokens; tt != nil {
		if len(tt.Colors) > 0 {
			d.Colors = map[string]string{}
			for k, v := range tt.Colors {
				d.Colors[k] = v
			}
		}
		if tt.FontHeading != "" {
			d.Heading = themeFont
		}
		if tt.FontBody != "" {
			d.Body = themeFont
		}
		for _, l := range []struct {
			in, key string
			out     *string
		}{{tt.Radius, "radius", &d.Radius}, {tt.Space, "space", &d.Space}, {tt.Container, "container", &d.Container}} {
			if l.in != "" {
				*l.out = l.in
			}
		}
	}
	if t, err := checkTokens(d, nil, th); err == nil {
		return t
	}
	return defaultTokens()
}

// loadTokens liest die Tokens des aktiven Themes; fehlen sie, gelten die
// Standardwerte des Themes. Ungültig → Standard.
func loadTokens(raw string, families []string, th themeCtx) Tokens {
	t, ok := parseSets(raw)[th.ID]
	if !ok {
		return themeDefaults(th)
	}
	t, err := checkTokens(t, families, th)
	if err != nil {
		// z. B. eine gelöschte Schrift: Standardschrift statt Standard für alles.
		d := themeDefaults(th)
		if t2, err2 := checkTokens(Tokens{Colors: t.Colors, Heading: d.Heading, Body: d.Body, Radius: t.Radius, Space: t.Space, Container: t.Container}, families, th); err2 == nil {
			return t2
		}
		return d
	}
	return t
}

// templates: mitgelieferte Vorlagen als Layout-Variablen über demselben
// v1-Layout (Session 4.5). frame = Breite von Kopf- und Fußzeile.
var layoutTemplates = []struct {
	ID, Label, Hint string
	Vars            [][2]string
}{
	{"schlicht", "Schlicht", "Eine ruhige Spalte: Name über dem Menü, alles in Lesebreite.",
		[][2]string{{"--stx-frame", "42rem"}, {"--stx-measure", "42rem"}, {"--stx-header-direction", "column"}, {"--stx-header-align", "flex-start"}}},
	{"breit", "Breit", "Kopf- und Fußzeile über die Containerbreite, Menü rechts neben dem Namen.",
		[][2]string{{"--stx-frame", "var(--stx-container)"}, {"--stx-measure", "48rem"}, {"--stx-header-direction", "row"}, {"--stx-header-align", "center"}}},
}

func validTemplate(id string) bool {
	for _, t := range layoutTemplates {
		if t.ID == id {
			return true
		}
	}
	return false
}

// rootCSS baut „:root{…}“ aus geprüften Tokens und der Vorlage.
func rootCSS(t Tokens, tmpl string, th themeCtx) string {
	var b strings.Builder
	b.WriteString(":root{")
	for _, c := range colorKeys {
		b.WriteString("--stx-color-" + c.Key + ":" + t.Colors[c.Key] + ";")
	}
	b.WriteString("--stx-font-heading:" + fontStack(t.Heading, th.stack(true)) + ";")
	b.WriteString("--stx-font-body:" + fontStack(t.Body, th.stack(false)) + ";")
	b.WriteString("--stx-radius:" + t.Radius + ";--stx-space:" + t.Space + ";--stx-container:" + t.Container + ";")
	for _, lt := range layoutTemplates {
		if lt.ID == tmpl {
			for _, v := range lt.Vars {
				b.WriteString(v[0] + ":" + v[1] + ";")
			}
		}
	}
	b.WriteString("}")
	return b.String()
}
