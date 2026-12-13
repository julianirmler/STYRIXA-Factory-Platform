//go:build !bundle

package ui

import "io/fs"

// Bundled liefert das eingebettete UI – ohne Paket-Build nil (dann --ui).
func Bundled() fs.FS { return nil }
