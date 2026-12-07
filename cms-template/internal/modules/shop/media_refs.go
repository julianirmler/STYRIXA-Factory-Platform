package shop

import (
	"context"
	"strings"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

var _ core.MediaReferrer = (*module)(nil)

// MediaRefs implementiert core.MediaReferrer: Die Mediathek fragt vor dem
// Löschen eines Bilds, welche Produkte es verwenden. Der Shop speichert nur
// Medien-IDs; die URLs liefert die Mediathek selbst (core.MediaSource).
func (m *module) MediaRefs(ctx context.Context, urlPrefix string) ([]string, error) {
	ms := core.FindMediaSource(m.d.Modules)
	if m.d.DB == nil || ms == nil {
		return nil, nil
	}
	rows, err := m.d.DB.QueryContext(ctx, `SELECT pm.media_id, p.title FROM shop_product_media pm
		JOIN shop_products p ON p.id = pm.product_id ORDER BY p.title`)
	if err != nil {
		return nil, err
	}
	type use struct {
		media int64
		title string
	}
	var uses []use
	var ids []int64
	for rows.Next() {
		var u use
		if err := rows.Scan(&u.media, &u.title); err != nil {
			rows.Close()
			return nil, err
		}
		uses = append(uses, u)
		ids = append(ids, u.media)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(ids) == 0 {
		return nil, err
	}
	imgs, err := ms.MediaImages(ctx, ids)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, u := range uses {
		img, ok := imgs[u.media]
		if !ok {
			continue
		}
		hit := strings.HasPrefix(img.URL, urlPrefix) || strings.HasPrefix(img.Thumb, urlPrefix)
		for _, v := range img.Variants {
			hit = hit || strings.HasPrefix(v.URL, urlPrefix)
		}
		if hit {
			out = append(out, "Produkt: "+u.title)
		}
	}
	return out, nil
}
