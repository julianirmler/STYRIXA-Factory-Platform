package core

import (
	"context"
	"html/template"
)

// Gemeinsame Bausteine für Seiten anderer Module (Session 5.2): Editor.js-Felder
// aus dem Content-Modul und der Bildwähler der Mediathek. Die Module kennen sich
// nicht; sie treffen sich über diese Erweiterungspunkte und Schnittstellen.

// ExtBlockEditor ist der Erweiterungspunkt für Editor.js als Formularfeld
// (Content). Eine Seite bindet ihn so ein (die Nonce braucht editor-nonce.js;
// AdminPage.StyleNonce muss gesetzt sein):
//
//	{{range extensions "block-editor"}}{{if .Style}}<link rel="stylesheet" href="{{.URL}}">
//	{{else}}<script src="{{.URL}}" nonce="{{$.StyleNonce}}" defer></script>{{end}}{{end}}
//
// Markup des Felds: <div data-styrixa-blocks data-input="ID"><div class="editorjs"></div></div>
// und <input type="hidden" id="ID" name="…" value="{JSON}">. Beim Absenden steht
// der Inhalt als Editor.js-JSON im Feld; geprüft wird er mit BlockContent.
const ExtBlockEditor = "block-editor"

// ExtMediaPicker ist der Erweiterungspunkt für den Bildwähler der Mediathek auf
// Seiten anderer Module. Die Skripte setzen window.StyrixaMediaPicker (Vertrag
// wie bei ExtEditor; das Bild enthält zusätzlich „id“).
const ExtMediaPicker = "media-picker"

// BlockContent implementiert das Content-Modul: Editor.js-Inhalte anderer
// Module (z. B. Produkttexte) prüfen und XSS-sicher rendern – mit denselben
// Regeln wie Seiten. Ein leerer Inhalt ist gültig.
type BlockContent interface {
	// ValidateBlocks prüft body; Raw-HTML nur, wenn admin. Eingabefehler
	// implementieren UserMessager.
	ValidateBlocks(body string, admin bool) error
	// RenderBlocks rendert einen geprüften body als HTML.
	RenderBlocks(body string) (template.HTML, error)
}

// MediaImage ist ein Bild der Mediathek.
type MediaImage struct {
	ID            int64
	URL, Thumb    string // URL = mittlere Größe (src), Thumb = kleinste
	Alt           string
	Width, Height int // Maße der src-Variante
	Variants      []MediaVariant
}

// MediaVariant ist eine Größe eines Bilds.
type MediaVariant struct {
	URL   string
	Width int
}

// MediaSource implementiert das Media-Modul: Bilder nach ID für andere Module,
// die nur IDs speichern (z. B. Produktbilder). Fehlende IDs fehlen im Ergebnis.
type MediaSource interface {
	MediaImages(ctx context.Context, ids []int64) (map[int64]MediaImage, error)
}

// FindBlockContent liefert das Modul mit BlockContent oder nil.
func FindBlockContent(mods []Module) BlockContent {
	for _, m := range mods {
		if bc, ok := m.(BlockContent); ok {
			return bc
		}
	}
	return nil
}

// FindMediaSource liefert das Modul mit MediaSource oder nil.
func FindMediaSource(mods []Module) MediaSource {
	for _, m := range mods {
		if ms, ok := m.(MediaSource); ok {
			return ms
		}
	}
	return nil
}
