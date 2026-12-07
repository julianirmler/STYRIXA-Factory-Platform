package shop

import (
	"strconv"
	"strings"
)

// Cents ist ein Geldbetrag in der kleinsten Einheit. Niemals float für Geld.
type Cents int64

// Format liefert DACH-Formatierung, z. B. "€ 1.234,56" (de-AT) oder "CHF 1'234.56" (de-CH).
func (c Cents) Format(currency, locale string) string {
	neg := c < 0
	if neg {
		c = -c
	}
	euros, cents := int64(c)/100, int64(c)%100
	thou, dec := ".", ","
	if locale == "de-CH" {
		thou, dec = "'", "."
	}
	s := groupThousands(strconv.FormatInt(euros, 10), thou) + dec + pad2(cents)
	sym := map[string]string{"EUR": "€", "CHF": "CHF"}[currency]
	if sym == "" {
		sym = currency
	}
	out := sym + " " + s
	if locale == "de-DE" {
		out = s + " " + sym
	}
	if neg {
		out = "-" + out
	}
	return out
}

func pad2(n int64) string {
	if n < 10 {
		return "0" + strconv.FormatInt(n, 10)
	}
	return strconv.FormatInt(n, 10)
}

func groupThousands(s, sep string) string {
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	pre := len(s) % 3
	if pre > 0 {
		b.WriteString(s[:pre])
	}
	for i := pre; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteString(sep)
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

// divRound teilt mit kaufmännischer Rundung (half away from zero).
func divRound(a, b int64) int64 {
	if (a < 0) != (b < 0) {
		return (a - b/2) / b
	}
	return (a + b/2) / b
}

// ParseCents liest einen Betrag aus dem Admin, de-AT wie international:
// „12“, „12,9“, „12,90“, „1.234,56“, „1234.56“, „€ 12,90“. Ein Punkt mit genau
// drei Ziffern dahinter („1.234“) ist ein Tausenderpunkt. Negative Beträge und
// mehr als zwei Nachkommastellen sind ungültig.
func ParseCents(s string) (Cents, bool) {
	s = strings.Map(func(r rune) rune {
		switch r {
		case ' ', ' ', ' ', '€', '\'':
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	s = strings.TrimSuffix(strings.TrimPrefix(s, "EUR"), "EUR")
	if s == "" {
		return 0, false
	}
	dec := -1 // Index des Dezimaltrenners
	if i := strings.LastIndexAny(s, ".,"); i >= 0 {
		comma, dot := strings.Contains(s, ","), strings.Contains(s, ".")
		switch {
		case comma && dot, s[i] == ',':
			dec = i
		case len(s)-i-1 != 3: // nur Punkte: „12.90“ dezimal, „1.234“ Tausender
			dec = i
		}
	}
	intPart, frac := s, ""
	if dec >= 0 {
		intPart, frac = s[:dec], s[dec+1:]
	}
	if dec >= 0 && strings.ContainsAny(frac, ".,") {
		return 0, false
	}
	// Tausendertrenner: nur der jeweils andere Trenner, in Dreiergruppen
	if strings.ContainsAny(intPart, ".,") {
		groups := strings.FieldsFunc(intPart, func(r rune) bool { return r == '.' || r == ',' })
		if strings.Count(intPart, ".")+strings.Count(intPart, ",") != len(groups)-1 || len(groups[0]) > 3 || len(groups[0]) == 0 {
			return 0, false
		}
		for _, g := range groups[1:] {
			if len(g) != 3 {
				return 0, false
			}
		}
		intPart = strings.Join(groups, "")
	}
	if intPart == "" || len(intPart) > 12 || len(frac) > 2 || (dec >= 0 && frac == "") {
		return 0, false
	}
	for _, c := range intPart + frac {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	whole, _ := strconv.ParseInt(intPart, 10, 64)
	frac += strings.Repeat("0", 2-len(frac))
	f, _ := strconv.ParseInt(frac, 10, 64)
	return Cents(whole*100 + f), true
}

// Input formatiert einen Betrag für ein Eingabefeld: „1234,50“ (ohne Symbol
// und Tausenderpunkt, damit ParseCents ihn eindeutig zurückliest).
func (c Cents) Input() string {
	neg := ""
	if c < 0 {
		neg, c = "-", -c
	}
	return neg + strconv.FormatInt(int64(c)/100, 10) + "," + pad2(int64(c)%100)
}
