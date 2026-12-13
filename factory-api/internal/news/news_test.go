package news

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
)

func realChangelog(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Abnahme F.2: Leser-Test mit der echten CHANGELOG.md.
func TestRealChangelog(t *testing.T) {
	all, err := Parse(realChangelog(t))
	if err != nil {
		t.Fatal(err)
	}
	if !all[0].Unreleased {
		t.Errorf("erster Abschnitt %q, erwartet „Unveröffentlicht“", all[0].Version)
	}
	var v050 *Release
	for i := range all {
		if all[i].Version == "v0.5.0" {
			v050 = &all[i]
		}
		for _, g := range all[i].Groups {
			if len(g.Items) == 0 {
				t.Errorf("%s: leere Gruppe %s", all[i].Version, g.Name)
			}
			for _, it := range g.Items {
				if it.Area == "" || len(it.Text) == 0 {
					t.Errorf("%s: Punkt ohne Bereich/Text: %+v", all[i].Version, it)
				}
			}
		}
	}
	if v050 == nil || v050.Date != "2026-12-13" || v050.Groups[0].Name != "Neu" {
		t.Fatalf("v0.5.0 fehlt oder falsch: %+v", v050)
	}
	// verschachtelte Punkte und Code-Stücke kommen an
	first := v050.Groups[0].Items[0]
	if first.Area != "Shop" || len(first.Children) != 3 {
		t.Errorf("erster Punkt v0.5.0: %+v", first)
	}
	if !hasCode(all, "--env local|test|prod") {
		t.Error("Code-Stück `--env local|test|prod` nicht erkannt")
	}
}

func hasCode(all []Release, code string) bool {
	for _, r := range all {
		for _, g := range r.Groups {
			for _, it := range g.Items {
				for _, sp := range it.Text {
					if sp.Code && sp.Text == code {
						return true
					}
				}
			}
		}
	}
	return false
}

// Abnahme F.2: Test- und Produktiv-Ansicht unterscheiden sich nur im Abschnitt
// „Unveröffentlicht“.
func TestViewsDifferOnlyInUnreleased(t *testing.T) {
	for _, src := range []struct {
		name string
		b    []byte
	}{
		{"echte Datei", realChangelog(t)},
		{"mit Unveröffentlicht", []byte("# Changelog\n\n## [Unveröffentlicht]\n\n### Neu\n- [Factory] Neuigkeiten\n\n## [v1.0.0] – 2026-12-01\n\n### Behoben\n- [CMS] etwas\n")},
	} {
		t.Run(src.name, func(t *testing.T) {
			all, err := Parse(src.b)
			if err != nil {
				t.Fatal(err)
			}
			test, prod := View(all, true), View(all, false)
			for _, r := range prod {
				if r.Unreleased {
					t.Error("Produktiv zeigt „Unveröffentlicht“")
				}
			}
			rest := test
			if len(test) > 0 && test[0].Unreleased {
				rest = test[1:]
			} else if !all[0].Empty() {
				t.Error("Test zeigt „Unveröffentlicht“ nicht, obwohl Einträge da sind")
			}
			if !reflect.DeepEqual(rest, prod) {
				t.Error("Test und Produktiv unterscheiden sich auch außerhalb von „Unveröffentlicht“")
			}
			for _, r := range test[len(test)-len(prod):] {
				if r.Unreleased {
					t.Error("„Unveröffentlicht“ nicht am Anfang")
				}
			}
		})
	}
}

func TestHandlerByEnv(t *testing.T) {
	src := []byte("## [Unveröffentlicht]\n### Neu\n- [Factory] <script>alert(1)</script> `x`\n\n## [factory-v1.0.0] – 2026-12-14\n### Neu\n- [Betrieb] Selbst-Update\n")
	for _, tt := range []struct {
		env  string
		want int
	}{{"test", 2}, {"local", 2}, {"prod", 1}} {
		rec := httptest.NewRecorder()
		Handler(tt.env, "1.0.0", src).ServeHTTP(rec, httptest.NewRequest("GET", "/api/news", nil))
		var r Response
		if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		if len(r.Releases) != tt.want || r.Env != tt.env || r.Version != "1.0.0" {
			t.Errorf("%s: %d Abschnitte (erwartet %d), %+v", tt.env, len(r.Releases), tt.want, r)
		}
		if strings.Contains(rec.Body.String(), "<script>") {
			t.Error("HTML nicht escaped im JSON") // json.Marshal escapt < > &
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("Content-Type %q", ct)
		}
	}
	// ohne Datei: leere Liste statt null
	rec := httptest.NewRecorder()
	Handler("prod", "dev", nil).ServeHTTP(rec, httptest.NewRequest("GET", "/api/news", nil))
	if !strings.Contains(rec.Body.String(), `"releases":[]`) {
		t.Errorf("ohne Datei: %s", rec.Body)
	}
}

func TestParseRejects(t *testing.T) {
	for _, tt := range []struct{ name, src, want string }{
		{"Überschrift ohne Klammern", "## v1.0.0 – 2026-12-01\n", "Format"},
		{"Version ohne Datum", "## [v1.0.0]\n", "mit Datum"},
		{"falsche Version", "## [1.0] – 2026-12-01\n", "Version"},
		{"Unveröffentlicht mit Datum", "## [Unveröffentlicht] – 2026-12-01\n", "kein Datum"},
		{"Unveröffentlicht nicht oben", "## [v1.0.0] – 2026-12-01\n### Neu\n- [CMS] a\n## [Unveröffentlicht]\n", "erste Abschnitt"},
		{"doppelte Version", "## [v1.0.0] – 2026-12-01\n## [v1.0.0] – 2026-12-02\n", "doppelt"},
		{"unbekannte Gruppe", "## [v1.0.0] – 2026-12-01\n### Features\n", "unbekannte Gruppe"},
		{"Punkt ohne Gruppe", "## [v1.0.0] – 2026-12-01\n- [CMS] a\n", "ohne Gruppe"},
		{"Punkt ohne Bereich", "## [v1.0.0] – 2026-12-01\n### Neu\n- a\n", "ohne Bereich"},
		{"unbekannter Bereich", "## [v1.0.0] – 2026-12-01\n### Neu\n- [Blog] a\n", "ohne Bereich"},
		{"Unterpunkt ohne Punkt", "## [v1.0.0] – 2026-12-01\n### Neu\n  - a\n", "Unterpunkt ohne Punkt"},
		{"freier Text", "## [v1.0.0] – 2026-12-01\n### Neu\nBlabla\n", "unerwartete Zeile"},
		{"leer", "# Changelog\n", "kein Abschnitt"},
	} {
		if _, err := Parse([]byte(tt.src)); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: Fehler mit %q erwartet, bekommen %v", tt.name, tt.want, err)
		}
	}
}

func TestSpans(t *testing.T) {
	for _, tt := range []struct {
		in   string
		want []Span
	}{
		{"einfach", []Span{{Text: "einfach"}}},
		{"mit `code` hier", []Span{{Text: "mit "}, {Text: "code", Code: true}, {Text: " hier"}}},
		{"**fett** und *nicht*", []Span{{Text: "fett", Strong: true}, {Text: " und *nicht*"}}},
		{"offen ` bleibt", []Span{{Text: "offen ` bleibt"}}},
		{"`**kein fett im code**`", []Span{{Text: "**kein fett im code**", Code: true}}},
		{"<b>", []Span{{Text: "<b>"}}},
	} {
		if got := Spans(tt.in); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("Spans(%q) = %+v, erwartet %+v", tt.in, got, tt.want)
		}
	}
}

// Abnahme F.2: Ein Tag ohne Changelog-Abschnitt bricht das Release ab; mit
// Abschnitt wird dessen Text zum Text des GitHub-Releases.
func TestSection(t *testing.T) {
	b := realChangelog(t)
	s, err := Section(b, "v0.5.0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(s, "### Neu\n") || strings.Contains(s, "## [v0.4.0]") || !strings.Contains(s, "### Sicherheit") {
		t.Errorf("Abschnitt v0.5.0:\n%s", s)
	}
	for _, tag := range []string{"v9.9.9", "factory-v9.9.9", "v0.5", Unreleased} {
		if _, err := Section(b, tag); err == nil {
			t.Errorf("%s: Fehler erwartet", tag)
		}
	}
	if _, err := Section([]byte("## [factory-v1.0.0] – 2026-12-14\n"), "factory-v1.0.0"); err == nil || !strings.Contains(err.Error(), "leer") {
		t.Errorf("leerer Abschnitt: %v", err)
	}
	if s, err := Section([]byte("## [factory-v1.0.0] – 2026-12-14\n### Neu\n- [Factory] Selbst-Update\n"), "factory-v1.0.0"); err != nil || s != "### Neu\n- [Factory] Selbst-Update\n" {
		t.Errorf("factory-Abschnitt: %q %v", s, err)
	}
}
