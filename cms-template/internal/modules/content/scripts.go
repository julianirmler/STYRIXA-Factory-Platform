package content

import (
	"regexp"
	"strings"
)

// Hinweis auf Skripte in Raw-HTML (Session 4.7): Die öffentlichen Seiten haben
// eine CSP mit „script-src 'self'“ – eingebettete Skripte laufen dort nicht.
// Der Editor sagt das beim Speichern; gespeichert wird trotzdem.

const msgScriptsBlocked = "Hinweis: Das Raw-HTML enthält Skripte (<script>, on…-Attribute oder javascript:-Links). " +
	"Aus Sicherheitsgründen führt die öffentliche Website nur Skripte von diesem Server aus – eingebettete und fremde Skripte laufen dort nicht. " +
	"Gespeichert wurde trotzdem."

var (
	scriptTagRE = regexp.MustCompile(`(?i)<script\b[^>]*>`)
	dataTypeRE  = regexp.MustCompile(`(?i)\btype\s*=\s*["']?application/(ld\+)?json\b`)
	srcSelfRE   = regexp.MustCompile(`(?i)\bsrc\s*=\s*["']?/[^/\\]`)
	handlerRE   = regexp.MustCompile(`(?i)<[a-z][^>]*\son[a-z]+\s*=`)
	jsURLRE     = regexp.MustCompile(`(?i)\b(href|src|action|formaction)\s*=\s*["']?\s*javascript:`)
)

// rawHTML liefert das Raw-HTML eines (gültigen) Bodys.
func rawHTML(body, format string) []string {
	if format == FormatHTML {
		return []string{body}
	}
	doc, err := parseDoc(body)
	if err != nil {
		return nil
	}
	var out []string
	for _, b := range doc.Blocks {
		if v, err := decodeBlock(b); err == nil {
			if d, ok := v.(rawData); ok {
				out = append(out, d.HTML)
			}
		}
	}
	return out
}

// blockedScripts: Enthält das HTML etwas, das die öffentliche CSP blockiert?
// Datenblöcke (JSON-LD) und Skripte vom eigenen Server („/…“) laufen weiter.
func blockedScripts(html string) bool {
	for _, tag := range scriptTagRE.FindAllString(html, -1) {
		if !dataTypeRE.MatchString(tag) && !srcSelfRE.MatchString(tag) {
			return true
		}
	}
	return handlerRE.MatchString(html) || jsURLRE.MatchString(html)
}

// scriptNotice liefert den Hinweis oder "".
func scriptNotice(body, format string) string {
	for _, h := range rawHTML(body, format) {
		if blockedScripts(h) {
			return msgScriptsBlocked
		}
	}
	return ""
}

// joinNotices verbindet mehrere Hinweise zu einem Text.
func joinNotices(n ...string) string {
	var out []string
	for _, s := range n {
		if s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, " ")
}
