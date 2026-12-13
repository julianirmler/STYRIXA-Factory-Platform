package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Abnahme F.2: Ein Tag ohne Changelog-Abschnitt lässt release.yml bzw.
// factory-release.yml scheitern. Geprüft wird beides: das Werkzeug endet mit
// Fehler, und beide Workflows rufen es für den Tag auf, bevor veröffentlicht
// wird (release.yml schon vor dem Bauen).
func TestTagWithoutSectionFails(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "changelog")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	cl := filepath.Join(t.TempDir(), "CHANGELOG.md")
	os.WriteFile(cl, []byte("# Changelog\n\n## [Unveröffentlicht]\n\n### Neu\n- [CMS] etwas\n\n## [v1.0.0] – 2026-12-01\n\n### Neu\n- [CMS] Seiten\n"), 0o644)

	for _, tt := range []struct {
		tag string
		ok  bool
	}{{"v1.0.0", true}, {"v1.0.1", false}, {"factory-v1.0.0", false}, {"Unveröffentlicht", false}} {
		out, err := exec.Command(bin, tt.tag, cl).Output()
		if tt.ok != (err == nil) {
			t.Errorf("%s: Fehler %v, erwartet ok=%v", tt.tag, err, tt.ok)
		}
		if tt.ok && string(out) != "### Neu\n- [CMS] Seiten\n" {
			t.Errorf("%s: Text %q", tt.tag, out)
		}
	}
	if err := exec.Command(bin, "v0.5.0", "../../../CHANGELOG.md").Run(); err != nil {
		t.Errorf("echte CHANGELOG.md, v0.5.0: %v", err)
	}

	call := `go run ./tools/changelog "$TAG" ../CHANGELOG.md`
	for _, tt := range []struct{ file, before string }{
		{"release.yml", "run: scripts/matrix-build.sh"},            // vor dem Bauen
		{"factory-release.yml", "run: scripts/factory-package.sh"}, // vor Paket und Release
	} {
		b, err := os.ReadFile("../../../.github/workflows/" + tt.file)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		i, j := strings.Index(s, call), strings.Index(s, tt.before)
		if i < 0 || j < 0 || i > j {
			t.Errorf("%s: Changelog-Prüfung fehlt oder kommt nach %s", tt.file, tt.before)
		}
		if !strings.Contains(s, "--notes-file release-notes.md") || strings.Contains(s, "--generate-notes") {
			t.Errorf("%s: Release-Text soll aus CHANGELOG.md kommen", tt.file)
		}
	}
	b, _ := os.ReadFile("../../../.github/workflows/release.yml")
	if !strings.Contains(string(b), "needs: changelog") {
		t.Error("release.yml: Bauen muss auf die Changelog-Prüfung warten (needs: changelog)")
	}
}
