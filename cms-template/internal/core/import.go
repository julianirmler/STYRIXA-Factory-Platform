package core

import "context"

// Content-Import (Session T.1): Das Themes-Modul liest Content-ZIPs und legt
// Seiten, Bilder und SEO-Felder über diese Schnittstellen an. Es importiert
// weder Content noch Media noch SEO.

// ImportPage ist eine Seite aus einem Content-Paket. Body ist Editor.js-JSON;
// Bildadressen sind beim Prüfen Platzhalter auf eigene Pfade.
type ImportPage struct {
	Title      string
	Slug       string // gewünschtes letztes Segment
	ParentID   int64  // 0 = oberste Ebene (ImportPage)
	ParentPath string // Pfad der Elternseite ohne „/“ (CheckImportPage, PlanImportPath)
	Home       bool   // als Startseite markieren, wenn noch keine existiert
	Body       string
	Note       string // Vermerk an der Revision, z. B. „Importiert aus …“
}

// ImportedPage ist das Ergebnis von ImportPage.
type ImportedPage struct {
	ID, RevisionID int64
	Path           string // ohne führenden „/“
	Home           bool   // wirklich Startseite geworden
}

// ImportedPageState beschreibt eine importierte Seite für „Import rückgängig
// machen“.
type ImportedPageState struct {
	Exists, Edited, Published, HasChildren bool
	Title                                  string
}

// PageImporter implementiert das Content-Modul.
type PageImporter interface {
	// CheckImportPage prüft Titel, Slug und Body streng: Was der Sanitizer
	// ändern würde, ist ein Fehler (UserMessager). Pflichtseiten und
	// reservierte Adressen werden abgelehnt.
	CheckImportPage(ctx context.Context, p ImportPage) error
	// PlanImportPath liefert den Pfad, den die Seite heute bekäme (belegt → -2, -3 …).
	PlanImportPath(ctx context.Context, parentPath, slug string) (string, error)
	// ImportPage legt die Seite als Entwurf an (eine Transaktion).
	ImportPage(ctx context.Context, p ImportPage, author int64) (ImportedPage, error)
	ImportedPageState(ctx context.Context, pageID, revisionID int64) (ImportedPageState, error)
	DeleteImportedPage(ctx context.Context, pageID int64) error
}

// ImportImage ist ein im Browser verkleinertes Bild aus einem Content-Paket
// (ADR-001): 1–3 Varianten im Upload-Format der Mediathek.
type ImportImage struct {
	Name, Alt  string
	Decorative bool
	Folder     string // Ordnerpfad „a/b“, wird bei Bedarf angelegt; leer = Wurzel
	Variants   [][]byte
}

// ImportedImageState beschreibt ein importiertes Bild für „rückgängig machen“.
type ImportedImageState struct {
	Exists, Edited bool
	Name           string
	Refs           []string // Fundstellen (MediaReferrer)
}

// MediaImporter implementiert das Media-Modul.
type MediaImporter interface {
	ImportImage(ctx context.Context, img ImportImage, author int64) (MediaImage, error)
	ImportedImageState(ctx context.Context, id int64) (ImportedImageState, error)
	DeleteImportedImage(ctx context.Context, id int64) error
}

// PageMetaImporter implementiert das SEO-Modul: Meta-Titel und -Beschreibung
// einer importierten Seite. Fehler implementieren UserMessager.
type PageMetaImporter interface {
	ImportPageMeta(ctx context.Context, pageID int64, title, description string) error
}

// FindPageImporter liefert das Modul mit PageImporter oder nil.
func FindPageImporter(mods []Module) PageImporter {
	for _, m := range mods {
		if v, ok := m.(PageImporter); ok {
			return v
		}
	}
	return nil
}

// FindMediaImporter liefert das Modul mit MediaImporter oder nil.
func FindMediaImporter(mods []Module) MediaImporter {
	for _, m := range mods {
		if v, ok := m.(MediaImporter); ok {
			return v
		}
	}
	return nil
}

// FindPageMetaImporter liefert das Modul mit PageMetaImporter oder nil.
func FindPageMetaImporter(mods []Module) PageMetaImporter {
	for _, m := range mods {
		if v, ok := m.(PageMetaImporter); ok {
			return v
		}
	}
	return nil
}
