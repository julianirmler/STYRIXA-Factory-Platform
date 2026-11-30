package seo

import (
	"net/url"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Prüfung aller Eingaben. Meldungen sind für Kunden (deutsch).

const (
	maxTitle       = 70
	maxDescription = 160
	maxPath        = 255
	maxTarget      = 1000
	maxRobotsBytes = 4096
	maxRobotsLines = 100
)

// Zeichenklassen statt regulärer Ausdrücke: Wiederholungen wie {10,100} werden
// beim Start expandiert und belegten 190 KB (M1: RSS < 20 MB).

// only meldet, ob s min bis max Zeichen hat und ok für jedes Byte gilt.
func only(s string, min, max int, ok func(c byte) bool) bool {
	if len(s) < min || len(s) > max {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !ok(s[i]) {
			return false
		}
	}
	return true
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isWord(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || isDigit(c) || c == '_' || c == '-'
}

// validVerification: [A-Za-z0-9_-], 10 bis 100 Zeichen – nur der Code, nie das ganze Tag.
func validVerification(s string) bool { return only(s, 10, 100, isWord) }

func checkVerification(in string) (string, error) {
	code := strings.TrimSpace(in)
	if code != "" && !validVerification(code) {
		return "", inputError("Bitte nur den Code aus content=\"…\" eintragen: 10 bis 100 Zeichen, nur Buchstaben, Ziffern, „-“ und „_“ – kein HTML, keine Anführungszeichen.")
	}
	return code, nil
}

// checkMeta normalisiert Leerraum und prüft die Längen.
func checkMeta(m pageMeta) (pageMeta, error) {
	for _, s := range []*string{&m.Title, &m.Description} {
		*s = strings.Join(strings.Fields(*s), " ")
		if !utf8.ValidString(*s) || strings.ContainsFunc(*s, unicode.IsControl) {
			return m, inputError("Der Text enthält unzulässige Zeichen.")
		}
	}
	if utf8.RuneCountInString(m.Title) > maxTitle {
		return m, inputError("Der SEO-Titel ist zu lang (höchstens 70 Zeichen).")
	}
	if utf8.RuneCountInString(m.Description) > maxDescription {
		return m, inputError("Die Beschreibung ist zu lang (höchstens 160 Zeichen).")
	}
	return m, nil
}

// checkRobots prüft die Zusatzzeilen einzeln und liefert sie normalisiert.
func checkRobots(in string) (string, error) {
	in = strings.TrimRight(strings.ReplaceAll(in, "\r\n", "\n"), " \t\n")
	if len(in) > maxRobotsBytes {
		return "", inputError("Die Zusatzzeilen sind zu lang (höchstens 4 KB).")
	}
	if in == "" {
		return "", nil
	}
	lines := strings.Split(in, "\n")
	if len(lines) > maxRobotsLines {
		return "", inputError("Höchstens 100 Zusatzzeilen.")
	}
	for i, l := range lines {
		l = strings.TrimSpace(l)
		if !robotsLine(l) {
			return "", inputError("Zeile " + itoa(i+1) + " der Zusatzzeilen ist ungültig. Erlaubt sind User-agent, Allow, Disallow, Crawl-delay, Sitemap (https) und Kommentare mit „#“.")
		}
		lines[i] = l
	}
	return strings.Join(lines, "\n"), nil
}

func robotsLine(l string) bool {
	if l == "" || strings.HasPrefix(l, "#") {
		return utf8.ValidString(l) && !strings.ContainsFunc(l, unicode.IsControl)
	}
	k, v, ok := strings.Cut(l, ":")
	if !ok {
		return false
	}
	v = strings.TrimSpace(v)
	switch strings.ToLower(k) {
	case "user-agent":
		return only(v, 1, 100, func(c byte) bool { return isWord(c) || c == '.' || c == '*' })
	case "allow", "disallow":
		return v == "" || (v[0] == '/' || v[0] == '*') && only(v, 1, maxRobotsBytes, func(c byte) bool { return c >= '!' && c <= '~' })
	case "crawl-delay":
		return only(v, 1, 4, isDigit)
	case "sitemap":
		u, err := url.Parse(v)
		return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && !strings.ContainsAny(v, " \t") && isASCII(v)
	}
	return false
}

// robotsBlocksAll: Sperren die Zusatzzeilen die ganze Website? Nur ein Hinweis.
func robotsBlocksAll(extra string) bool {
	for _, l := range strings.Split(extra, "\n") {
		k, v, _ := strings.Cut(l, ":")
		v = strings.TrimSpace(v)
		if strings.EqualFold(k, "disallow") && (v == "/" || v == "/*" || v == "*") {
			return true
		}
	}
	return false
}

// trimSlash entfernt abschließende „/“ (außer bei der Startseite).
func trimSlash(p string) string {
	if t := strings.TrimRight(p, "/"); t != "" {
		return t
	}
	return "/"
}

// badChars: Steuerzeichen, Leerraum oder Backslash (Browser werten „\“ wie „/“).
func badChars(s string) bool {
	return !utf8.ValidString(s) || strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r) || r == '\\'
	})
}

// checkFrom: alte Adresse als Pfad dieser Website, dekodiert und ohne „/“ am Ende.
func checkFrom(in string) (string, error) {
	in = strings.TrimSpace(in)
	bad := inputError("Die alte Adresse muss ein Pfad dieser Website sein, z. B. „/alte-seite“ – ohne Domain, „?“ und „#“.")
	if !strings.HasPrefix(in, "/") || strings.HasPrefix(in, "//") || strings.ContainsAny(in, "?#") || badChars(in) {
		return "", bad
	}
	p, err := url.PathUnescape(in)
	if err != nil || !utf8.ValidString(p) || strings.ContainsFunc(p, unicode.IsControl) || strings.Contains(p, `\`) {
		return "", bad
	}
	p = trimSlash(p)
	switch {
	case p == "/":
		return "", inputError("Die Startseite kann nicht weitergeleitet werden.")
	case path.Clean(p) != p:
		return "", bad
	case len(p) > maxPath:
		return "", inputError("Die alte Adresse ist zu lang (höchstens 255 Zeichen).")
	}
	return p, nil
}

// checkTo: Ziel als eigener Pfad oder https-Adresse. Adressen dieser Website
// (hosts) werden zum Pfad, damit Schleifen auffallen. own ist der Pfad des
// Ziels in Vergleichsform, "" bei fremden Adressen.
func checkTo(in string, hosts ...string) (to, own string, err error) {
	in = strings.TrimSpace(in)
	bad := inputError("Das Ziel muss ein Pfad dieser Website („/neue-seite“) oder eine Adresse mit „https://“ sein.")
	if in == "" || len(in) > maxTarget || badChars(in) {
		return "", "", bad
	}
	u, perr := url.Parse(in)
	if perr != nil || u.User != nil || u.Opaque != "" {
		return "", "", bad
	}
	if strings.ContainsFunc(u.Path, unicode.IsControl) || strings.Contains(u.Path, `\`) {
		return "", "", bad
	}
	if u.Scheme != "" {
		if u.Scheme != "https" || u.Hostname() == "" {
			return "", "", bad
		}
		for _, h := range hosts {
			if sameHost(u.Host, h) {
				u.Scheme, u.Host = "", ""
				if u.Path == "" {
					u.Path = "/"
				}
				break
			}
		}
	}
	if u.Scheme == "https" {
		return u.String(), "", nil
	}
	if u.Host != "" || !strings.HasPrefix(u.Path, "/") || path.Clean(trimSlash(u.Path)) != trimSlash(u.Path) {
		return "", "", bad
	}
	return u.String(), trimSlash(u.Path), nil
}

// pathOf: Vergleichsform eines gespeicherten Ziels ("" bei fremder Adresse).
func pathOf(to string) string {
	u, err := url.Parse(to)
	if err != nil || u.Host != "" || !strings.HasPrefix(u.Path, "/") {
		return ""
	}
	return trimSlash(u.Path)
}

func sameHost(a, b string) bool {
	n := func(h string) string {
		return strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(h), ":443"), "www.")
	}
	return b != "" && n(a) == n(b)
}

func isASCII(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r > unicode.MaxASCII || unicode.IsControl(r) })
}
