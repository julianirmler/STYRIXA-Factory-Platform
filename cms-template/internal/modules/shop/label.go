package shop

import (
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// EU-Garantielabel (DVO (EU) 2025/1960, R-LBL-2): Die offiziellen SVG-Vorlagen
// (assets/eu-label, siehe VENDOR.md) werden nur in den drei vorgesehenen
// Textfeldern ausgefüllt – „XX“ (Jahre), Marke, Modellkennung. Alles andere
// bleibt byte-gleich. Keine Bildverarbeitung am Server (ADR-001): nur Text.

// Pfade der Labels und des Gewährleistungshinweises.
const (
	pathGuaranteeSVG   = "/shop/static/eu-label/gewaehrleistung-de.svg"
	pathLabelPrefix    = "/shop/garantielabel/"
	urlGuaranteeInfo   = "https://europa.eu/youreurope/garantien"                                 // Ziel des QR-Codes im Hinweis (de)
	urlCommercialGuara = "https://europa.eu/youreurope/commercial-guarantee-durability/index.htm" // Pflicht-Link zum Garantielabel
)

// labelYears formatiert die Garantiedauer für „XX“: ganze Jahre oder
// ,5-Schritte mit Dezimalkomma („2,5“). Nur > 24 Monate in 6er-Schritten.
func labelYears(months int) (string, bool) {
	if months <= labelWarrantyMin || months%6 != 0 {
		return "", false
	}
	s := strconv.Itoa(months / 12)
	if months%12 == 6 {
		s += ",5"
	}
	return s, true
}

// Platzhalter in den Vorlagen (Test prüft, dass sie genau einmal vorkommen).
var (
	reLabelBrand = regexp.MustCompile(`<text class="cls-5" transform="translate\(([0-9.]+) ([0-9.]+)\)"><tspan x="0" y="0">Brand/</tspan>.*?</text>`)
	reLabelModel = regexp.MustCompile(`<text class="cls-5" transform="translate\(([0-9.]+) ([0-9.]+)\)"><tspan x="0" y="0">Model identifier</tspan></text>`)
	reLabelXX    = regexp.MustCompile(`<text class="(cls-[0-9]+)" transform="translate\(([0-9.]+) ([0-9.]+)\)"><tspan x="0" y="0">XX</tspan></text>`)
)

// Geometrie der Vorlagen (Einheiten der viewBox): rechter Rand der Zeile
// Marke/Modell (rechte Kante des QR-Codes) und Platz für „XX“ bis zum
// Kalender-Symbol.
const (
	labelRight     = 262.97
	labelTextSize  = 9.0   // cls-5
	labelLineWidth = 246.0 // Platz für Marke + Abstand + Modell
	labelXXSize    = 80.0  // cls-3 (volles Label)
	labelXXWidth   = 112.0
	nestedXXSize   = 41.56 // cls-1 (verschachtelte Anzeige)
	nestedXXWidth  = 58.0
)

var errLabelTemplate = errors.New("shop: Garantielabel-Vorlage passt nicht (Platzhalter fehlen)")

// fillLabel füllt die volle Vorlage aus.
func fillLabel(svg []byte, years, brand, model string, font []byte) ([]byte, error) {
	s := string(svg)
	if len(reLabelBrand.FindAllStringIndex(s, -1)) != 1 || len(reLabelModel.FindAllStringIndex(s, -1)) != 1 ||
		len(reLabelXX.FindAllStringIndex(s, -1)) != 1 {
		return nil, errLabelTemplate
	}
	// Marke links, Modell rechtsbündig am QR-Code; zu lange Werte kleiner.
	size := labelTextSize
	if w := estWidth(brand+model, labelTextSize) + 2*labelTextSize; w > labelLineWidth {
		size = max(labelTextSize*labelLineWidth/w, 4.5)
	}
	style := ""
	if size < labelTextSize {
		style = fmt.Sprintf(` style="font-size:%.2fpx"`, size)
	}
	s = reLabelBrand.ReplaceAllStringFunc(s, func(m string) string {
		g := reLabelBrand.FindStringSubmatch(m)
		return fmt.Sprintf(`<text class="cls-5" transform="translate(%s %s)"%s>%s</text>`, g[1], g[2], style, html.EscapeString(brand))
	})
	s = reLabelModel.ReplaceAllStringFunc(s, func(m string) string {
		g := reLabelModel.FindStringSubmatch(m)
		return fmt.Sprintf(`<text class="cls-5" transform="translate(%.2f %s)" text-anchor="end"%s>%s</text>`, labelRight, g[2], style, html.EscapeString(model))
	})
	s = fillXX(s, years, labelXXSize, labelXXWidth)
	return embedFont(s, font), nil
}

// fillNested füllt die verschachtelte Anzeige (nur „XX“) aus.
func fillNested(svg []byte, years string, font []byte) ([]byte, error) {
	s := string(svg)
	if len(reLabelXX.FindAllStringIndex(s, -1)) != 1 {
		return nil, errLabelTemplate
	}
	return embedFont(fillXX(s, years, nestedXXSize, nestedXXWidth), font), nil
}

func fillXX(s, years string, size, width float64) string {
	return reLabelXX.ReplaceAllStringFunc(s, func(m string) string {
		g := reLabelXX.FindStringSubmatch(m)
		style := ""
		if w := estWidth(years, size); w > width {
			style = fmt.Sprintf(` style="font-size:%.2fpx"`, size*width/w)
		}
		return fmt.Sprintf(`<text class="%s" transform="translate(%s %s)"%s><tspan x="0" y="0">%s</tspan></text>`,
			g[1], g[2], g[3], style, html.EscapeString(years))
	})
}

// estWidth schätzt die Breite eines Textes in Inter (Mittelwerte je Zeichen in em).
func estWidth(s string, size float64) float64 {
	em := 0.0
	for _, r := range s {
		switch {
		case r == ',' || r == '.' || r == ' ' || r == 'i' || r == 'l' || r == 'I' || r == 'j':
			em += 0.3
		case r >= '0' && r <= '9':
			em += 0.62
		case r >= 'A' && r <= 'Z' || r == 'm' || r == 'w' || r == 'M' || r == 'W':
			em += 0.68
		default:
			em += 0.56
		}
	}
	return em * size
}

// embedFont setzt die Inter-Schrift als data:-URI in den ersten <style>-Block:
// Ein SVG in <img> darf keine fremden Schriften laden.
func embedFont(s string, font []byte) []byte {
	if len(font) == 0 {
		return []byte(s)
	}
	face := `@font-face{font-family:Inter;font-style:normal;font-weight:100 900;src:url(data:font/woff2;base64,` +
		base64.StdEncoding.EncodeToString(font) + `) format("woff2")}`
	if i := strings.Index(s, "<style>"); i >= 0 {
		i += len("<style>")
		return []byte(s[:i] + face + s[i:])
	}
	return []byte(s)
}

// labelSource sind die Werte, aus denen ein Garantielabel-Bild entsteht.
// Stimmt der gespeicherte Wert nicht mehr, ist das Bild veraltet.
func labelSource(p Product) string {
	years, ok := labelYears(p.Warranty)
	if !ok || p.Type != TypePhysical {
		return ""
	}
	return years + "|" + p.WarrantyBr + "|" + p.WarrantyMod
}

// labelImage ist das passende Garantielabel-JPEG (SHA-256) oder "".
func (p Product) labelImage() string {
	if src := labelSource(p); src != "" && p.LabelSrc == src {
		return p.LabelJPEG
	}
	return ""
}

// labelAlt ist der Text für Screenreader und ohne Bilder.
func labelAlt(years, brand, model string) string {
	return fmt.Sprintf("EU-Garantielabel: Herstellergarantie %s Jahre (kostenlose Haltbarkeitsgarantie), Marke %s, Modell %s",
		years, brand, model)
}

// interFont lädt die vendorte Schrift; ohne Schrift fallen die Felder auf
// eine Systemschrift zurück (Log, kein Fehler für den Kunden).
func interFont() []byte {
	b, err := core.FontInter()
	if err != nil {
		return nil
	}
	return b
}
