package media

import (
	"context"
	"testing"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Session 5.2: Bilder nach ID für andere Module (core.MediaSource) und der
// Bildwähler am Erweiterungspunkt core.ExtMediaPicker.
func TestMediaImagesByID(t *testing.T) {
	e := newEnv(t)
	vs := three()
	p := e.mustUpload(map[string]string{"name": "Flasche", "alt": "Flasche Grüner Veltliner"}, vs...)
	imgs, err := e.m.MediaImages(context.Background(), []int64{p.ID, 999, p.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(imgs) != 1 {
		t.Fatalf("erwartet 1 Bild (fehlende IDs fehlen), bekommen %d", len(imgs))
	}
	img := imgs[p.ID]
	if img.URL != p.URL || img.Thumb != p.Thumb || img.Alt != "Flasche Grüner Veltliner" || len(img.Variants) != 3 || img.Width != p.Width {
		t.Fatalf("Bild: %+v, Auswahl: %+v", img, p)
	}
	if core.FindMediaSource([]core.Module{e.m}) == nil {
		t.Fatal("Media implementiert core.MediaSource nicht")
	}
	if got := e.m.AdminExtensions()[core.ExtMediaPicker]; len(got) == 0 {
		t.Fatal("kein Bildwähler am Erweiterungspunkt core.ExtMediaPicker")
	}
}
