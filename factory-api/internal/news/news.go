// Package news liest CHANGELOG.md für „Neuigkeiten“ in der Factory (F.2).
//
// Eigener kleiner Leser für genau das Format dieser Datei – kein
// Markdown-Parser, keine Abhängigkeit:
//
//	## [Unveröffentlicht]
//	## [v0.5.0] – 2026-12-13          (Factory-Releases: [factory-v1.0.0])
//	### Neu | Geändert | Behoben | Sicherheit
//	- [CMS|Shop|Factory|Betrieb] Text mit `Code` und **fett**
//	  - Unterpunkt
//
// Alles vor der ersten „## “-Überschrift (Einleitung, Regeln) wird
// übersprungen. Andere Zeilen in einem Abschnitt sind ein Fehler: ein Test
// liest die echte Datei, damit Formatfehler in der CI auffallen statt in der
// Anzeige. Die Ausgabe ist reiner Text in Stücken (Text, Code, fett); das UI
// rendert sie escaped.
package news

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Unreleased ist der Name des Abschnitts für noch nicht veröffentlichte Änderungen.
const Unreleased = "Unveröffentlicht"

// Groups: erlaubte Gruppen in dieser Reihenfolge.
var Groups = []string{"Neu", "Geändert", "Behoben", "Sicherheit"}

// Areas: erlaubte Bereiche (Badge in der Anzeige).
var Areas = []string{"CMS", "Shop", "Factory", "Betrieb"}

var (
	reRelease = regexp.MustCompile(`^## \[([^\]]+)\](?: [–-] ([0-9]{4}-[0-9]{2}-[0-9]{2}))?$`)
	reVersion = regexp.MustCompile(`^(?:factory-)?v[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.]+)?$`)
	reItem    = regexp.MustCompile(`^- \[(CMS|Shop|Factory|Betrieb)\] (.+)$`)
	reSubItem = regexp.MustCompile(`^  - (.+)$`)
)

// Span ist ein Stück Text: normal, Code (`…`) oder fett (**…**).
type Span struct {
	Text   string `json:"t"`
	Code   bool   `json:"code,omitempty"`
	Strong bool   `json:"strong,omitempty"`
}

// Item ist ein Punkt mit Bereich (nur oberste Ebene) und Unterpunkten.
type Item struct {
	Area     string `json:"area,omitempty"`
	Text     []Span `json:"text"`
	Children []Item `json:"children,omitempty"`
}

// Group ist eine Gruppe (Neu, Geändert, …) eines Abschnitts.
type Group struct {
	Name  string `json:"name"`
	Items []Item `json:"items"`
}

// Release ist ein Abschnitt „## [Version] – Datum“.
type Release struct {
	Version    string  `json:"version"`
	Date       string  `json:"date,omitempty"`
	Unreleased bool    `json:"unreleased,omitempty"`
	Groups     []Group `json:"groups"`
}

// Empty meldet, ob der Abschnitt keine Punkte hat.
func (r Release) Empty() bool {
	for _, g := range r.Groups {
		if len(g.Items) > 0 {
			return false
		}
	}
	return true
}

// Parse liest die Abschnitte der Datei in ihrer Reihenfolge (neueste zuerst).
func Parse(b []byte) ([]Release, error) {
	var (
		out  []Release
		rel  *Release
		grp  *Group
		seen = map[string]bool{}
	)
	sc := bufio.NewScanner(bytes.NewReader(b))
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimRight(sc.Text(), " \t\r")
		fail := func(msg string) error { return fmt.Errorf("CHANGELOG.md Zeile %d: %s: %q", n, msg, line) }
		switch {
		case strings.HasPrefix(line, "## "):
			m := reRelease.FindStringSubmatch(line)
			if m == nil {
				return nil, fail("Überschrift nicht im Format „## [Version] – JJJJ-MM-TT“")
			}
			r := Release{Version: m[1], Date: m[2], Unreleased: m[1] == Unreleased}
			switch {
			case r.Unreleased && r.Date != "":
				return nil, fail("„Unveröffentlicht“ hat kein Datum")
			case r.Unreleased && len(out) > 0:
				return nil, fail("„Unveröffentlicht“ muss der erste Abschnitt sein")
			case !r.Unreleased && (!reVersion.MatchString(r.Version) || r.Date == ""):
				return nil, fail("Version (vX.Y.Z bzw. factory-vX.Y.Z) mit Datum erwartet")
			case seen[r.Version]:
				return nil, fail("Version doppelt")
			}
			seen[r.Version] = true
			out = append(out, r)
			rel, grp = &out[len(out)-1], nil
		case rel == nil:
			// Einleitung und Regeln vor dem ersten Abschnitt
		case line == "":
		case strings.HasPrefix(line, "### "):
			name := strings.TrimPrefix(line, "### ")
			if !contains(Groups, name) {
				return nil, fail("unbekannte Gruppe (erlaubt: Neu, Geändert, Behoben, Sicherheit)")
			}
			for _, g := range rel.Groups {
				if g.Name == name {
					return nil, fail("Gruppe doppelt")
				}
			}
			rel.Groups = append(rel.Groups, Group{Name: name})
			grp = &rel.Groups[len(rel.Groups)-1]
		case grp == nil:
			return nil, fail("Punkt ohne Gruppe (### Neu, …)")
		case strings.HasPrefix(line, "- "):
			m := reItem.FindStringSubmatch(line)
			if m == nil {
				return nil, fail("Punkt ohne Bereich [CMS], [Shop], [Factory] oder [Betrieb]")
			}
			grp.Items = append(grp.Items, Item{Area: m[1], Text: Spans(m[2])})
		case reSubItem.MatchString(line):
			if len(grp.Items) == 0 {
				return nil, fail("Unterpunkt ohne Punkt")
			}
			it := &grp.Items[len(grp.Items)-1]
			it.Children = append(it.Children, Item{Text: Spans(reSubItem.FindStringSubmatch(line)[1])})
		default:
			return nil, fail("unerwartete Zeile")
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errors.New("CHANGELOG.md: kein Abschnitt „## […]“ gefunden")
	}
	return out, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Spans zerlegt Text in Stücke: `Code` und **fett**; alles andere bleibt
// wörtlicher Text. Ein nicht geschlossenes Zeichen bleibt einfach stehen.
func Spans(s string) []Span {
	var out []Span
	add := func(sp Span) {
		if sp.Text != "" {
			out = append(out, sp)
		}
	}
	for s != "" {
		i := strings.IndexAny(s, "`*")
		if i < 0 {
			add(Span{Text: s})
			break
		}
		switch {
		case s[i] == '`':
			if j := strings.IndexByte(s[i+1:], '`'); j > 0 {
				add(Span{Text: s[:i]})
				add(Span{Text: s[i+1 : i+1+j], Code: true})
				s = s[i+2+j:]
				continue
			}
		case strings.HasPrefix(s[i:], "**"):
			if j := strings.Index(s[i+2:], "**"); j > 0 {
				add(Span{Text: s[:i]})
				add(Span{Text: s[i+2 : i+2+j], Strong: true})
				s = s[i+4+j:]
				continue
			}
		}
		add(Span{Text: s[:i+1]})
		s = s[i+1:]
	}
	return mergeText(out)
}

// mergeText fügt aufeinanderfolgende normale Stücke zusammen.
func mergeText(in []Span) []Span {
	var out []Span
	for _, sp := range in {
		if n := len(out); n > 0 && !sp.Code && !sp.Strong && !out[n-1].Code && !out[n-1].Strong {
			out[n-1].Text += sp.Text
			continue
		}
		out = append(out, sp)
	}
	return out
}

// View liefert die Abschnitte für eine Betriebsart: Das Testsystem (und
// local) zeigt zusätzlich „Unveröffentlicht“, das Produktivsystem nur
// veröffentlichte Releases. Ein leerer Abschnitt „Unveröffentlicht“ entfällt.
func View(all []Release, withUnreleased bool) []Release {
	out := make([]Release, 0, len(all))
	for _, r := range all {
		if r.Unreleased && (!withUnreleased || r.Empty()) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// Section liefert den Rohtext des Abschnitts version (ohne Überschrift) –
// für den Text des GitHub-Releases. Fehlt der Abschnitt oder ist er leer,
// ist das ein Fehler: ein Tag ohne Changelog-Eintrag bricht das Release ab.
func Section(b []byte, version string) (string, error) {
	if !reVersion.MatchString(version) {
		return "", fmt.Errorf("Tag %q: erwartet vX.Y.Z oder factory-vX.Y.Z", version)
	}
	all, err := Parse(b)
	if err != nil {
		return "", err
	}
	found := false
	for _, r := range all {
		if r.Version == version {
			if r.Empty() {
				return "", fmt.Errorf("CHANGELOG.md: Abschnitt [%s] ist leer", version)
			}
			found = true
		}
	}
	if !found {
		return "", fmt.Errorf("CHANGELOG.md: kein Abschnitt „## [%s] – JJJJ-MM-TT“ – vor dem Tag „Unveröffentlicht“ in diese Version umbenennen", version)
	}
	var sb strings.Builder
	in := false
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), " \t\r")
		if strings.HasPrefix(line, "## ") {
			m := reRelease.FindStringSubmatch(line)
			in = m != nil && m[1] == version
			continue
		}
		if in {
			sb.WriteString(line + "\n")
		}
	}
	return strings.TrimSpace(sb.String()) + "\n", nil
}
