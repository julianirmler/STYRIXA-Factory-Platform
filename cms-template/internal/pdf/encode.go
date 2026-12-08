package pdf

import (
	"strings"
	"unicode"
)

// cp1252 sind die Zeichen 0x80–0x9F von WinAnsiEncoding (0xA0–0xFF = Latin-1).
var cp1252 = map[rune]byte{
	'€': 0x80, '‚': 0x82, 'ƒ': 0x83, '„': 0x84, '…': 0x85, '†': 0x86, '‡': 0x87, 'ˆ': 0x88, '‰': 0x89,
	'Š': 0x8A, '‹': 0x8B, 'Œ': 0x8C, 'Ž': 0x8E, '‘': 0x91, '’': 0x92, '“': 0x93, '”': 0x94, '•': 0x95,
	'–': 0x96, '—': 0x97, '˜': 0x98, '™': 0x99, 'š': 0x9A, '›': 0x9B, 'œ': 0x9C, 'ž': 0x9E, 'Ÿ': 0x9F,
}

// fold führt Buchstaben ohne WinAnsi-Zeichen auf den Grundbuchstaben zurück
// (Latin Extended-A: Namen aus allen EU-Ländern, z. B. „Dvořák“ → „Dvorák“).
var fold = func() map[rune]string {
	m := map[rune]string{}
	add := func(base string, rs string) {
		for _, r := range rs {
			m[r] = base
		}
	}
	add("A", "ĀĂĄ")
	add("a", "āăą")
	add("C", "ĆĈĊČ")
	add("c", "ćĉċč")
	add("D", "ĎĐ")
	add("d", "ďđ")
	add("E", "ĒĔĖĘĚ")
	add("e", "ēĕėęě")
	add("G", "ĜĞĠĢ")
	add("g", "ĝğġģ")
	add("H", "ĤĦ")
	add("h", "ĥħ")
	add("I", "ĨĪĬĮİ")
	add("i", "ĩīĭįı")
	add("J", "Ĵ")
	add("j", "ĵ")
	add("K", "Ķ")
	add("k", "ķĸ")
	add("L", "ĹĻĽĿŁ")
	add("l", "ĺļľŀł")
	add("N", "ŃŅŇŊ")
	add("n", "ńņňŉŋ")
	add("O", "ŌŎŐ")
	add("o", "ōŏő")
	add("R", "ŔŖŘ")
	add("r", "ŕŗř")
	add("S", "ŚŜŞȘ")
	add("s", "śŝşș")
	add("T", "ŢŤŦȚ")
	add("t", "ţťŧț")
	add("U", "ŨŪŬŮŰŲ")
	add("u", "ũūŭůűų")
	add("W", "Ŵ")
	add("w", "ŵ")
	add("Y", "Ŷ")
	add("y", "ŷ")
	add("Z", "ŹŻ")
	add("z", "źż")
	m['Ĳ'], m['ĳ'] = "IJ", "ij"
	m[' '], m[' '], m[' '] = " ", " ", " " // schmale Leerzeichen
	m['‑'], m['‐'], m['−'] = "-", "-", "-" // Bindestriche, Minus
	m['→'] = "->"
	return m
}()

// Encode wandelt Text in WinAnsi-Bytes. Nicht darstellbare Zeichen werden
// zurückgeführt (fold) oder durch „?“ ersetzt; Steuerzeichen außer \n fallen weg.
func Encode(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		switch {
		case r == '\n':
			out = append(out, '\n')
		case r == '\t':
			out = append(out, ' ')
		case r >= 0x20 && r < 0x7f:
			out = append(out, byte(r))
		case r >= 0xA0 && r <= 0xFF:
			out = append(out, byte(r))
		case cp1252[r] != 0:
			out = append(out, cp1252[r])
		case fold[r] != "":
			out = append(out, fold[r]...)
		case unicode.IsControl(r) || r == 0xFEFF || unicode.Is(unicode.Mn, r):
			// weglassen
		default:
			out = append(out, '?')
		}
	}
	return out
}

// Wrap bricht Text in Zeilen der Breite width (Punkt) um. Wörter länger als
// eine Zeile werden hart getrennt; Zeilenumbrüche im Text bleiben erhalten.
// Leere Absätze ergeben eine leere Zeile.
func Wrap(text string, bold bool, size, width float64) [][]byte {
	var lines [][]byte
	for _, para := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		var words []string // Encode zuerst: ein Byte = ein Zeichen; nur am Leerzeichen trennen (NBSP hält zusammen)
		for _, w := range strings.Split(string(Encode(para)), " ") {
			if w != "" {
				words = append(words, w)
			}
		}
		if len(words) == 0 {
			lines = append(lines, nil)
			continue
		}
		space := winWidth([]byte(" "), bold, size)
		var cur []byte
		var curW float64
		for _, w := range words {
			wb := []byte(w)
			ww := winWidth(wb, bold, size)
			if len(cur) > 0 && curW+space+ww <= width {
				cur = append(append(cur, ' '), wb...)
				curW += space + ww
				continue
			}
			if len(cur) > 0 {
				lines = append(lines, cur)
				cur, curW = nil, 0
			}
			for ww > width && len(wb) > 1 { // hart trennen
				n := 1
				for n < len(wb) && winWidth(wb[:n+1], bold, size) <= width {
					n++
				}
				lines = append(lines, wb[:n])
				wb = wb[n:]
				ww = winWidth(wb, bold, size)
			}
			cur, curW = append([]byte{}, wb...), ww
		}
		lines = append(lines, cur)
	}
	return lines
}
