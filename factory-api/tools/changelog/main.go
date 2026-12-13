// changelog gibt den Abschnitt einer Version aus CHANGELOG.md aus – als Text
// des GitHub-Releases (release.yml, factory-release.yml). Fehlt der Abschnitt
// oder ist er leer, endet es mit Fehler: ein Tag ohne Changelog-Eintrag
// bricht das Release ab (F.2). Gleicher Leser wie „Neuigkeiten“ in der Factory.
//
//	go run ./tools/changelog <tag> [../CHANGELOG.md]
package main

import (
	"fmt"
	"os"

	"github.com/julianirmler/styrixa-factory-platform/factory-api/internal/news"
)

func main() {
	if len(os.Args) < 2 || len(os.Args) > 3 {
		fmt.Fprintln(os.Stderr, "Aufruf: changelog <tag> [CHANGELOG.md]")
		os.Exit(2)
	}
	file := "../CHANGELOG.md"
	if len(os.Args) == 3 {
		file = os.Args[2]
	}
	b, err := os.ReadFile(file)
	if err == nil {
		var s string
		if s, err = news.Section(b, os.Args[1]); err == nil {
			fmt.Print(s)
			return
		}
	}
	fmt.Fprintln(os.Stderr, "changelog:", err)
	os.Exit(1)
}
