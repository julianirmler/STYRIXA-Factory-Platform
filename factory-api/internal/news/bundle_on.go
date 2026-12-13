//go:build bundle

package news

import _ "embed"

// Im Paket-Build (Tag bundle, factory-release.yml) liegt eine Kopie der
// CHANGELOG.md aus dem Repo-Wurzelordner neben dieser Datei.
//
//go:embed CHANGELOG.md
var bundled []byte
