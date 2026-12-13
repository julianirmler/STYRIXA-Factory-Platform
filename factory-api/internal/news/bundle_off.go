//go:build !bundle

package news

// Ohne Paket-Build ist nichts eingebettet; die factory-api liest dann
// --changelog (Standard ../CHANGELOG.md, passend für go run im Ordner factory-api).
var bundled []byte
