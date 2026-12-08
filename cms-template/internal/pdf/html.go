package pdf

import (
	"html"
	"regexp"
	"strings"
)

// Block ist ein Textabsatz aus HTML: Überschrift, Absatz oder Listenpunkt.
type Block struct {
	Text    string
	Heading bool
}

var (
	tagRe   = regexp.MustCompile(`(?s)<(/?)([a-zA-Z][a-zA-Z0-9]*)[^>]*>|<!--.*?-->`)
	spaceRe = regexp.MustCompile(`[ \t\r\n\f]+`)
)

var blockTags = map[string]bool{"p": true, "div": true, "section": true, "article": true, "blockquote": true,
	"ul": true, "ol": true, "li": true, "table": true, "tr": true, "figure": true, "figcaption": true, "pre": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "hr": true}

// HTMLText wandelt gerendertes Seiten-HTML (Editor.js-Ausgabe) in Absätze für
// das PDF: Überschriften fett, Listenpunkte mit „•“, <br> als Zeilenumbruch.
// Skripte und Stile werden verworfen. Kein vollständiger HTML-Parser – reicht
// für die eigene, bereinigte Ausgabe des Content-Moduls.
func HTMLText(src string) []Block {
	var out []Block
	var cur strings.Builder
	heading, skip := false, ""
	flush := func() {
		t := strings.TrimSpace(cur.String())
		if t != "" {
			lines := strings.Split(t, "\n")
			for i := range lines {
				lines[i] = strings.TrimSpace(lines[i])
			}
			out = append(out, Block{Text: strings.Join(lines, "\n"), Heading: heading})
		}
		cur.Reset()
		heading = false
	}
	text := func(s string) {
		if skip != "" {
			return
		}
		cur.WriteString(spaceRe.ReplaceAllString(html.UnescapeString(s), " "))
	}
	pos := 0
	for _, m := range tagRe.FindAllStringSubmatchIndex(src, -1) {
		text(src[pos:m[0]])
		pos = m[1]
		if m[4] < 0 { // Kommentar
			continue
		}
		closing := m[3] > m[2]
		name := strings.ToLower(src[m[4]:m[5]])
		switch {
		case name == "script" || name == "style":
			if closing {
				skip = ""
			} else {
				skip = name
			}
		case skip != "":
		case name == "br":
			cur.WriteString("\n")
		case blockTags[name]:
			flush()
			if !closing {
				switch {
				case len(name) == 2 && name[0] == 'h' && name[1] >= '1' && name[1] <= '6':
					heading = true
				case name == "li":
					cur.WriteString("• ")
				}
			}
		case name == "td" || name == "th":
			if !closing && cur.Len() > 0 {
				cur.WriteString("  ")
			}
		}
	}
	text(src[pos:])
	flush()
	return out
}
