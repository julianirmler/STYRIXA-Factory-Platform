package core

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// Datenvertrag der Theme-Spezifikation v1 (Session 4.5): .Site, .Page, .Menu,
// .Year, .CSRF und die Funktionen asset, t, money. Die Werte kommen aus
// Settings und optionalen Schnittstellen; kein Modul kennt ein anderes.

// Link ist ein Verweis mit sichtbarem Titel (z. B. Impressum im Footer).
type Link struct {
	Title, URL string
}

// SiteInfo ist .Site im Theme.
type SiteInfo struct {
	Title  string
	Lang   string // HTML-Sprache, = Region
	Region string // de-AT | de-DE | de-CH
	Logo   string // URL des Logos; leer = keines
	// Maße des Logos in Pixeln (0 = unbekannt) – gegen Layout-Sprünge.
	LogoWidth, LogoHeight int
	Legal                 []Link // Rechtslinks (bis 5.1 freie Links aus dem Design-Modul)
}

// PageInfo ist .Page im Theme.
type PageInfo struct {
	Title   string
	Slug    string        // letztes Pfadsegment; leer = Startseite
	Summary string        // Answer-First-Kurztext; leer = keiner
	Content template.HTML // gerenderte Blöcke, bereits bereinigt
}

// MenuItem ist ein Eintrag in .Menu.
type MenuItem struct {
	Title    string
	URL      string // eigener Pfad mit führendem „/“
	Active   bool   // aktuelle Seite oder eine ihrer Unterseiten (setzt der Kern)
	Children []MenuItem
}

// MenuSource liefert das Hauptmenü (Content: oberste Seiten mit einer Ebene
// Unterseiten). Active setzt der Kern.
type MenuSource interface {
	Menu(ctx context.Context) ([]MenuItem, error)
}

// Branding sind Logo und Rechtslinks der Website.
type Branding struct {
	Logo                  string
	LogoWidth, LogoHeight int
	Legal                 []Link
}

// SiteBranding implementiert ein Modul, das Logo und Rechtslinks verwaltet
// (Design, Session 4.5). Leere Felder werden nicht überschrieben.
type SiteBranding interface {
	Branding(ctx context.Context) (Branding, error)
}

// ThemeAssets implementiert ein Modul, das Dateien für die öffentlichen
// Templates liefert. ThemeAsset bildet einen Namen wie „css/theme.css“ auf
// eine URL mit Cache-Hash ab ({{asset "css/theme.css"}}); unbekannt → Fehler.
type ThemeAssets interface {
	ThemeAsset(name string) (url string, err error)
}

// siteData ergänzt v um den Datenvertrag v1. Fehler einer Quelle lassen nur
// deren Daten weg – die Seite bleibt erreichbar.
func (p *Public) siteData(ctx context.Context, v *PublicView, now time.Time) {
	v.Site.Title, v.Site.Lang, v.Site.Region = v.SiteTitle, v.Lang, v.Lang
	v.Page.Title, v.Page.Content = v.Title, v.Body
	if i := strings.LastIndexByte(v.Path, '/'); i >= 0 {
		v.Page.Slug = v.Path[i+1:]
	}
	v.Year = now.Year()
	for _, b := range p.brandings {
		br, err := b.Branding(ctx)
		if err != nil {
			slog.Error("public: Branding", "err", err)
			continue
		}
		if br.Logo != "" {
			v.Site.Logo, v.Site.LogoWidth, v.Site.LogoHeight = br.Logo, br.LogoWidth, br.LogoHeight
		}
		if len(br.Legal) > 0 {
			v.Site.Legal = br.Legal
		}
	}
	for _, m := range p.menus {
		items, err := m.Menu(ctx)
		if err != nil {
			slog.Error("public: Menü", "err", err)
			continue
		}
		v.Menu = append(v.Menu, markActive(items, v.Path)...)
	}
}

// markActive setzt Active für den Eintrag der aktuellen Seite und alle
// Einträge, unter denen sie liegt.
func markActive(items []MenuItem, path string) []MenuItem {
	out := make([]MenuItem, len(items))
	for i, it := range items {
		it.Children = markActive(it.Children, path)
		it.Active = path != "" && it.URL != "" &&
			(strings.EqualFold(path, it.URL) || strings.HasPrefix(strings.ToLower(path), strings.ToLower(strings.TrimSuffix(it.URL, "/"))+"/"))
		out[i] = it
	}
	return out
}

// publicFuncs sind die Template-Funktionen der Spezifikation v1 für eine Region.
func publicFuncs(region string, asset func(string) (string, error)) template.FuncMap {
	return template.FuncMap{
		"asset": asset,
		"t":     func(key string) string { return Translate(region, key) },
		"money": func(v any) (string, error) { return moneyAny(region, v) },
	}
}

var errNoThemeAssets = errors.New("asset: kein Modul liefert Theme-Dateien")

func (p *Public) asset(name string) (string, error) {
	if p.assets == nil {
		return "", errNoThemeAssets
	}
	return p.assets.ThemeAsset(name)
}

// translations: Texte für Themes ({{t "nav.skip"}}). Regionen überschreiben
// einzelne Schlüssel des Standards (de-AT).
var translations = map[string]map[string]string{
	"de-AT": {
		"nav.skip":        "Zum Inhalt springen",
		"nav.menu":        "Menü",
		"nav.home":        "Startseite",
		"footer.legal":    "Rechtliches",
		"cookie.settings": "Cookie-Einstellungen",
		"page.notfound":   "Seite nicht gefunden",
		"page.back_home":  "Zur Startseite",
		"shop.cart":       "Warenkorb",
		"shop.checkout":   "Zur Kasse",
		"shop.add":        "In den Warenkorb",
		"shop.tax_note":   "inkl. USt., zzgl. Versand",
		"shop.shipping":   "Versand",
		"shop.total":      "Summe",
	},
	"de-DE": {
		"shop.tax_note": "inkl. MwSt., zzgl. Versand",
	},
	"de-CH": {
		"shop.tax_note": "inkl. MWST, zzgl. Versand",
	},
}

// Translate liefert den Text zu key in der Region; unbekannt → key selbst
// (sichtbar, aber kein Renderfehler).
func Translate(region, key string) string {
	if s, ok := translations[region][key]; ok {
		return s
	}
	if s, ok := translations[Regions[0]][key]; ok {
		return s
	}
	return key
}

// moneyAny nimmt jeden ganzzahligen Typ (z. B. shop.Cents) – Beträge sind
// immer Cent (int64), nie float.
func moneyAny(region string, v any) (string, error) {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return FormatMoney(region, rv.Int()), nil
	}
	return "", fmt.Errorf("money: Betrag in Cent (Ganzzahl) erwartet, nicht %T", v)
}

// FormatMoney formatiert Cent als Euro-Betrag nach Region:
// de-AT „€ 1.234,56“, de-DE „1.234,56 €“, de-CH „€ 1’234.56“
// (geschütztes Leerzeichen zwischen Zeichen und Zahl).
func FormatMoney(region string, cents int64) string {
	sign := ""
	u := uint64(cents)
	if cents < 0 {
		sign, u = "-", uint64(-(cents+1))+1 // auch für MinInt64
	}
	group, dec := ".", ","
	if region == "de-CH" {
		group, dec = "’", "."
	}
	units := strconv.FormatUint(u/100, 10)
	var b strings.Builder
	for i, c := range units {
		if i > 0 && (len(units)-i)%3 == 0 {
			b.WriteString(group)
		}
		b.WriteRune(c)
	}
	frac := u % 100
	num := sign + b.String() + dec + string(rune('0'+frac/10)) + string(rune('0'+frac%10))
	if region == "de-DE" {
		return num + " €"
	}
	return "€ " + num
}
