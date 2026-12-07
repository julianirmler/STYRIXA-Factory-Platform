package media

import (
	"context"
	"errors"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Bilder für andere Module (Session 5.2): Bildwähler auf fremden Admin-Seiten
// (core.ExtMediaPicker) und Bilder nach ID (core.MediaSource), z. B. für
// Produktbilder im Shop.

var _ core.MediaSource = (*module)(nil)

// MediaImages implementiert core.MediaSource.
func (m *module) MediaImages(ctx context.Context, ids []int64) (map[int64]core.MediaImage, error) {
	out := map[int64]core.MediaImage{}
	if m.st == nil {
		return out, nil
	}
	for _, id := range ids {
		if _, seen := out[id]; seen {
			continue
		}
		f, err := m.st.file(ctx, id)
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		p := toPick(f)
		img := core.MediaImage{ID: f.ID, URL: p.URL, Thumb: p.Thumb, Alt: p.Alt, Width: p.Width, Height: p.Height}
		for _, v := range p.Variants {
			img.Variants = append(img.Variants, core.MediaVariant{URL: v.URL, Width: v.Width})
		}
		out[id] = img
	}
	return out, nil
}
