package themes

import (
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"strings"
)

// Eigener kleiner Umwandler für die Markdown-Teilmenge der Content-Pakete
// (Session T.1) nach Editor.js-Blöcken. Kein Parser als Abhängigkeit.
// Erlaubt: # / ## / ### (→ Überschrift Ebene 2–4, Ebene 1 ist der
// Seitentitel), Absätze, „- “- und „1. “-Listen, **fett**, *kursiv*,
// [Text](Adresse), > Zitat, ---, ![Alt-Text](media/datei.jpg) in eigener
// Zeile. Alles andere wird mit Zeilennummer gemeldet, nie still verworfen.

// mdBlock ist ein Editor.js-Block (Daten als beliebiges JSON-Objekt).
type mdBlock struct {
	ID   string         `json:"id,omitempty"`
	Type string         `json:"type"`
	Data map[string]any `json:"data"`
}

var (
	mdHeadingRE = regexp.MustCompile(`^(#{1,6})\s+(.*)$`)
	mdOrderedRE = regexp.MustCompile(`^\d{1,4}\.\s+(.*)$`)
	mdImageRE   = regexp.MustCompile(`^!\[([^\]]*)\]\(([^)\s]+)\)$`)
	mdLinkRE    = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
	mdBoldRE    = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	mdItalicRE  = regexp.MustCompile(`\*([^*\s][^*]*)\*`)
	mdTagRE     = regexp.MustCompile(`<\s*/?\s*[A-Za-z!]`)
	mdTableRE   = regexp.MustCompile(`^\|`)
)

type mdError struct {
	line int
	msg  string
}

func (e mdError) Error() string { return fmt.Sprintf("Zeile %d: %s", e.line, e.msg) }

// markdownBlocks wandelt src in Blöcke. Bildadressen bleiben wie im Text
// (media/…); der Aufrufer prüft und ersetzt sie.
func markdownBlocks(src string) ([]mdBlock, error) {
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n"), "\n")
	var out []mdBlock
	var para []string
	var quote []string
	var list []string
	listStyle := ""
	paraLine := 0

	flushPara := func() error {
		if len(para) == 0 {
			return nil
		}
		t, err := mdInline(strings.Join(para, " "), paraLine)
		if err != nil {
			return err
		}
		out = append(out, mdBlock{Type: "paragraph", Data: map[string]any{"text": t}})
		para = nil
		return nil
	}
	flushQuote := func() {
		if len(quote) > 0 {
			out = append(out, mdBlock{Type: "quote", Data: map[string]any{"text": strings.Join(quote, "<br>"), "caption": ""}})
			quote = nil
		}
	}
	flushList := func() {
		if len(list) > 0 {
			items := make([]any, len(list))
			for i, s := range list {
				items[i] = map[string]any{"content": s, "items": []any{}}
			}
			out = append(out, mdBlock{Type: "list", Data: map[string]any{"style": listStyle, "items": items}})
			list, listStyle = nil, ""
		}
	}
	flushAll := func() error {
		flushQuote()
		flushList()
		return flushPara()
	}

	for i, raw := range lines {
		n := i + 1
		line := strings.TrimRight(raw, " \t")
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			if err := flushAll(); err != nil {
				return nil, err
			}
			continue
		case strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~"):
			return nil, mdError{n, "Code-Blöcke werden nicht unterstützt."}
		case strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "    ") || (line != trimmed && listStyle != ""):
			return nil, mdError{n, "Eingerückte Zeilen (Code-Blöcke oder verschachtelte Listen) werden nicht unterstützt."}
		case mdTableRE.MatchString(trimmed):
			return nil, mdError{n, "Tabellen werden nicht unterstützt."}
		case mdTagRE.MatchString(trimmed):
			return nil, mdError{n, "HTML wird nicht unterstützt – bitte nur die erlaubte Markdown-Schreibweise verwenden."}
		}

		if m := mdHeadingRE.FindStringSubmatch(trimmed); m != nil {
			if len(m[1]) > 3 {
				return nil, mdError{n, "Überschriften gibt es nur mit #, ## und ###."}
			}
			if err := flushAll(); err != nil {
				return nil, err
			}
			t, err := mdInline(m[2], n)
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(t) == "" {
				return nil, mdError{n, "Die Überschrift ist leer."}
			}
			out = append(out, mdBlock{Type: "header", Data: map[string]any{"text": t, "level": len(m[1]) + 1}})
			continue
		}
		if trimmed == "---" {
			if err := flushAll(); err != nil {
				return nil, err
			}
			out = append(out, mdBlock{Type: "delimiter", Data: map[string]any{}})
			continue
		}
		if strings.HasPrefix(trimmed, "***") || strings.HasPrefix(trimmed, "___") {
			return nil, mdError{n, "Trennlinien bitte als --- schreiben."}
		}
		if m := mdImageRE.FindStringSubmatch(trimmed); m != nil {
			if err := flushAll(); err != nil {
				return nil, err
			}
			out = append(out, mdBlock{Type: "image", Data: map[string]any{"url": m[2], "alt": strings.TrimSpace(m[1]), "caption": ""}})
			continue
		}
		if strings.HasPrefix(trimmed, ">") {
			flushList()
			if err := flushPara(); err != nil {
				return nil, err
			}
			t, err := mdInline(strings.TrimSpace(strings.TrimPrefix(trimmed, ">")), n)
			if err != nil {
				return nil, err
			}
			quote = append(quote, t)
			continue
		}
		style, item := "", ""
		if strings.HasPrefix(trimmed, "- ") {
			style, item = "unordered", trimmed[2:]
		} else if m := mdOrderedRE.FindStringSubmatch(trimmed); m != nil {
			style, item = "ordered", m[1]
		} else if strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "+ ") {
			return nil, mdError{n, "Aufzählungen bitte mit „- “ beginnen."}
		}
		if style != "" {
			flushQuote()
			if err := flushPara(); err != nil {
				return nil, err
			}
			if listStyle != "" && listStyle != style {
				flushList()
			}
			t, err := mdInline(item, n)
			if err != nil {
				return nil, err
			}
			listStyle = style
			list = append(list, t)
			continue
		}
		// Absatztext
		flushQuote()
		flushList()
		if len(para) == 0 {
			paraLine = n
		}
		para = append(para, trimmed)
	}
	if err := flushAll(); err != nil {
		return nil, err
	}
	return out, nil
}

// mdInline: **fett**, *kursiv*, [Text](Adresse); alles andere ist Text.
func mdInline(s string, line int) (string, error) {
	if strings.Contains(s, "`") {
		return "", mdError{line, "Code (`…`) wird nicht unterstützt."}
	}
	if strings.Contains(s, "![") {
		return "", mdError{line, "Bilder bitte in eine eigene Zeile schreiben: ![Alt-Text](media/datei.jpg)"}
	}
	if mdTagRE.MatchString(s) {
		return "", mdError{line, "HTML wird nicht unterstützt."}
	}
	var b strings.Builder
	last := 0
	for _, m := range mdLinkRE.FindAllStringSubmatchIndex(s, -1) {
		b.WriteString(mdEmphasis(s[last:m[0]]))
		text, href := s[m[2]:m[3]], s[m[4]:m[5]]
		if !mdHrefOK(href) {
			return "", mdError{line, fmt.Sprintf("Die Link-Adresse „%s“ ist nicht erlaubt (erlaubt: https://, http://, mailto:, tel:, /… oder #…).", shorten(href))}
		}
		b.WriteString(`<a href="` + html.EscapeString(href) + `">` + mdEmphasis(text) + `</a>`)
		last = m[1]
	}
	b.WriteString(mdEmphasis(s[last:]))
	return b.String(), nil
}

func mdEmphasis(s string) string {
	s = html.EscapeString(s)
	s = mdBoldRE.ReplaceAllString(s, "<b>$1</b>")
	return mdItalicRE.ReplaceAllString(s, "<i>$1</i>")
}

func mdHrefOK(h string) bool {
	l := strings.ToLower(h)
	switch {
	case strings.HasPrefix(l, "https://"), strings.HasPrefix(l, "http://"), strings.HasPrefix(l, "mailto:"), strings.HasPrefix(l, "tel:"), strings.HasPrefix(h, "#"):
		return true
	case strings.HasPrefix(h, "/") && !strings.HasPrefix(h, "//") && !strings.HasPrefix(h, `/\`):
		return true
	}
	return false
}

// blocksJSON liefert ein Editor.js-Dokument.
func blocksJSON(blocks []mdBlock) (string, error) {
	if blocks == nil {
		blocks = []mdBlock{}
	}
	b, err := json.Marshal(map[string]any{"blocks": blocks})
	return string(b), err
}
