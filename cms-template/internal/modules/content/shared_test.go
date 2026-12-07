package content

import (
	"errors"
	"strings"
	"testing"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Session 5.2: Editor.js-Inhalte anderer Module (core.BlockContent) mit den
// Regeln der Seiten; Editor-Feld am Erweiterungspunkt core.ExtBlockEditor.
func TestBlockContentForOtherModules(t *testing.T) {
	var bc core.BlockContent = &module{}
	if err := bc.ValidateBlocks("  ", false); err != nil {
		t.Fatalf("leerer Inhalt: %v", err)
	}
	raw := `{"blocks":[{"type":"raw","data":{"html":"<script>alert(1)</script>"}}]}`
	var um core.UserMessager
	if err := bc.ValidateBlocks(raw, false); err == nil || !errors.As(err, &um) {
		t.Fatalf("Raw-HTML ohne Admin: %v", err)
	}
	if err := bc.ValidateBlocks(raw, true); err != nil {
		t.Fatalf("Raw-HTML als Admin: %v", err)
	}
	if err := bc.ValidateBlocks(`{"blocks":[{"type":"unbekannt","data":{}}]}`, true); err == nil {
		t.Fatal("unbekannter Block angenommen")
	}
	html, err := bc.RenderBlocks(`{"blocks":[{"type":"paragraph","data":{"text":"Hallo <img src=x onerror=alert(1)> <b>Welt</b>"}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(html), "<img") || !strings.Contains(string(html), "<b>Welt</b>") {
		t.Fatalf("Render: %s", html)
	}

	// Alle Dateien am Erweiterungspunkt existieren (sonst scheitert NewAdmin),
	// editor-nonce.js zuerst, block-field.js zuletzt vor dem CSS.
	if _, err := core.NewAdmin(nil, nil, []core.Module{&module{}}); err != nil {
		t.Fatal(err)
	}
	files := (&module{}).AdminExtensions()[core.ExtBlockEditor]
	if files[0] != "editor-nonce.js" || files[len(files)-2] != "block-field.js" {
		t.Fatalf("Reihenfolge: %v", files)
	}
}
