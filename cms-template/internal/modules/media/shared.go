package media

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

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

// ---------- Content-Import (Session T.1, core.MediaImporter) ----------

var _ core.MediaImporter = (*module)(nil)

// ImportImage implementiert core.MediaImporter: dieselben Prüfungen wie ein
// Upload (Varianten aus dem Browser, Alt-Text), Ordner per Pfad.
func (m *module) ImportImage(ctx context.Context, img core.ImportImage, author int64) (core.MediaImage, error) {
	if m.st == nil {
		return core.MediaImage{}, errors.New("media: keine Datenbank")
	}
	if len(img.Variants) == 0 || len(img.Variants) > len(widths) {
		return core.MediaImage{}, importError("Es wurden keine gültigen Bildgrößen übertragen.")
	}
	var vs []variant
	for _, b := range img.Variants {
		if len(b) > maxVariantBytes {
			return core.MediaImage{}, importError(fmt.Sprintf("Eine Bildgröße ist zu groß (höchstens %d MB).", maxVariantBytes>>20))
		}
		mime, w, h, ok := sniff(b)
		if !ok {
			return core.MediaImage{}, importError("Nur WebP- und JPEG-Bilder sind erlaubt.")
		}
		vs = append(vs, variant{Mime: mime, Width: w, Height: h, Data: b})
	}
	if msg := checkVariants(vs); msg != "" {
		return core.MediaImage{}, importError(msg)
	}
	folderID, err := m.st.folderPath(ctx, img.Folder)
	if err != nil {
		return core.MediaImage{}, err
	}
	f, err := m.st.create(ctx, meta{Name: img.Name, Alt: img.Alt, Decorative: img.Decorative, FolderID: folderID}, vs, author)
	var in errInput
	if errors.As(err, &in) {
		return core.MediaImage{}, importError(string(in))
	}
	if err != nil {
		return core.MediaImage{}, err
	}
	out, err := m.MediaImages(ctx, []int64{f.ID})
	if err != nil {
		return core.MediaImage{}, err
	}
	return out[f.ID], nil
}

// ImportedImageState implementiert core.MediaImporter. Bearbeitet = Name,
// Alt-Text oder Ordner wurden seit dem Import geändert.
func (m *module) ImportedImageState(ctx context.Context, id int64) (core.ImportedImageState, error) {
	var st core.ImportedImageState
	if m.st == nil {
		return st, nil
	}
	var created, updated string
	err := m.st.db.QueryRowContext(ctx, `SELECT name, created_at, updated_at FROM media_files WHERE id = ?`, id).
		Scan(&st.Name, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	st.Exists, st.Edited = true, created != updated
	f, err := m.st.file(ctx, id)
	if err != nil {
		return st, err
	}
	st.Refs, err = m.refs(ctx, f)
	return st, err
}

// DeleteImportedImage implementiert core.MediaImporter.
func (m *module) DeleteImportedImage(ctx context.Context, id int64) error {
	if m.st == nil {
		return nil
	}
	_, err := m.st.remove(ctx, id)
	if errors.Is(err, errNotFound) {
		return nil
	}
	return err
}

// importError ist eine Meldung für den Kunden (core.UserMessager).
type importError string

func (e importError) Error() string       { return string(e) }
func (e importError) UserMessage() string { return string(e) }

// folderPath sucht oder legt den Ordnerpfad „a/b/c“ an (höchstens
// maxFolderDepth Ebenen); leer = Wurzel.
func (s *store) folderPath(ctx context.Context, p string) (int64, error) {
	var parent int64
	segs := strings.Split(p, "/")
	if strings.TrimSpace(p) == "" {
		return 0, nil
	}
	if len(segs) > maxFolderDepth {
		return 0, importError(fmt.Sprintf("Ordner dürfen höchstens %d Ebenen tief sein.", maxFolderDepth))
	}
	for _, seg := range segs {
		name := cleanName(seg, maxFolderName)
		if name == "" {
			return 0, importError("Ein Ordnername ist leer.")
		}
		var id int64
		err := s.db.QueryRowContext(ctx, `SELECT id FROM media_folders WHERE ifnull(parent_id, 0) = ? AND name = ?`, parent, name).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			id, err = s.createFolder(ctx, parent, name)
			var in errInput
			if errors.As(err, &in) {
				return 0, importError(string(in))
			}
		}
		if err != nil {
			return 0, err
		}
		parent = id
	}
	return parent, nil
}
