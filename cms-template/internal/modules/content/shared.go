package content

import (
	"html/template"
	"strings"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Editor.js für Seiten anderer Module (Session 5.2, core.ExtBlockEditor und
// core.BlockContent), z. B. Produkttexte im Shop.

var (
	_ core.BlockContent    = (*module)(nil)
	_ core.AdminExtensions = (*module)(nil)
)

// blockEditorFiles: Reihenfolge zählt – editor-nonce.js zuerst, block-field.js zuletzt.
var blockEditorFiles = []string{
	"editor-nonce.js",
	"editorjs-2.31.7.umd.js",
	"editorjs-header-2.8.9.umd.js",
	"editorjs-list-2.0.9.umd.js",
	"editorjs-quote-2.7.6.umd.js",
	"editorjs-delimiter-1.4.2.umd.js",
	"editorjs-marker-1.4.0.umd.js",
	"editorjs-inline-code-1.5.2.umd.js",
	"editorjs-raw-2.5.1.umd.js", // Werkzeug nur mit data-allow-raw="1", der Server prüft die Rolle
	"editor-blocks.js",
	"block-field.js",
	"editor.css",
}

// AdminExtensions implementiert core.AdminExtensions.
func (*module) AdminExtensions() map[string][]string {
	return map[string][]string{core.ExtBlockEditor: blockEditorFiles}
}

// ValidateBlocks implementiert core.BlockContent.
func (*module) ValidateBlocks(body string, admin bool) error {
	if strings.TrimSpace(body) == "" {
		return nil
	}
	return Validate(body, FormatBlocks, admin)
}

// RenderBlocks implementiert core.BlockContent.
func (*module) RenderBlocks(body string) (template.HTML, error) {
	if strings.TrimSpace(body) == "" {
		return "", nil
	}
	return Render(body, FormatBlocks)
}
