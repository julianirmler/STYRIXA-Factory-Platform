package seo

import (
	"context"
	"errors"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Content-Import (Session T.1, core.PageMetaImporter): SEO-Titel und
// -Beschreibung aus einem Content-Paket, mit denselben Regeln wie im Editor.

var _ core.PageMetaImporter = (*module)(nil)

// ImportPageMeta implementiert core.PageMetaImporter.
func (m *module) ImportPageMeta(ctx context.Context, pageID int64, title, description string) error {
	if m.st == nil {
		return errors.New("seo: keine Datenbank")
	}
	pm, err := checkMeta(pageMeta{Title: title, Description: description})
	if err != nil {
		return err
	}
	if pm == (pageMeta{}) {
		return nil
	}
	return m.st.saveMeta(ctx, pageID, pm)
}
