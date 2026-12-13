//go:build bundle

package ui

import (
	"embed"
	"io/fs"
)

// Im Paket-Build (Tag bundle, factory-release.yml) liegt der gebaute
// factory-ui-Ordner dist/ neben dieser Datei und wird eingebettet: Die Factory
// ist dann ein einziges Programm (F.2).
//
//go:embed all:dist
var dist embed.FS

// Bundled liefert das eingebettete UI (nil ohne Paket-Build).
func Bundled() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
