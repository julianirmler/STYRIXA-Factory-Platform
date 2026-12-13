package content

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Content-Import (Session T.1, core.PageImporter): Das Themes-Modul legt
// Seiten aus einem Content-Paket an – immer als Entwurf, nie überschreibend.

var _ core.PageImporter = (*module)(nil)

const maxNoteLen = 200

// legalSlugs sind Adressen, unter denen Pflichtseiten stehen (core.LegalKind,
// Impressum, Online-Widerruf). Sie kommen nie aus einem Paket.
var legalSlugs = []string{"impressum", "vertrag-widerrufen", "versand-zahlung", "barrierefreiheit"}

// legalPrefixes erfassen auch Varianten wie „datenschutzerklaerung“.
var legalPrefixes = []string{"datenschutz", "widerruf", "agb"}

func isLegalSlug(slug string) bool {
	s := strings.ToLower(slug)
	for _, l := range legalSlugs {
		if s == l {
			return true
		}
	}
	for _, k := range core.LegalKinds {
		if s == string(k.Kind) {
			return true
		}
	}
	for _, p := range legalPrefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

const msgImportLegal = "Pflichtseiten (Impressum, Datenschutz, AGB, Widerruf u. a.) gehören nicht in ein Inhaltspaket – sie werden unter Einstellungen → Rechtliches gepflegt."

// CheckImportPage implementiert core.PageImporter.
func (*module) CheckImportPage(_ context.Context, p core.ImportPage) error {
	if _, err := checkTitle(p.Title); err != nil {
		return err
	}
	if err := checkImportSlug(p.ParentPath, p.Slug); err != nil {
		return err
	}
	if utf8Len(p.Note) > maxNoteLen {
		return badInput("Der Import-Vermerk ist zu lang.")
	}
	return checkImportBody(p.Body)
}

func utf8Len(s string) int { return len([]rune(s)) }

func checkImportSlug(parentPath, slug string) error {
	switch {
	case !validSlug.MatchString(slug) || len(slug) > maxSlugLen:
		return badInput("Die Adresse „%s“ darf nur Kleinbuchstaben, Ziffern und einzelne Bindestriche enthalten (höchstens %d Zeichen).", slug, maxSlugLen)
	case isLegalSlug(slug):
		return badInput("„%s“: %s", slug, msgImportLegal)
	case parentPath == "" && isReserved(slug):
		return badInput("Die Adresse „%s“ ist für das System reserviert.", slug)
	case parentPath != "" && depth(parentPath)+1 > maxDepth:
		return badInput(msgTooDeep)
	case len(joinPath(parentPath, slug)) > maxPathLen:
		return badInput(msgPathTooLong)
	}
	return nil
}

// checkImportBody prüft wie beim Speichern eines Autors (kein Raw-HTML) und
// zusätzlich streng: HTML, das der Sanitizer entfernen oder entschärfen
// würde, ist ein Fehler statt still zu verschwinden.
func checkImportBody(body string) error {
	if err := Validate(body, FormatBlocks, false); err != nil {
		if errors.Is(err, errRawForbidden) {
			return badInput("Raw-HTML-Blöcke sind in Inhaltspaketen nicht erlaubt.")
		}
		return err
	}
	doc, err := parseDoc(body)
	if err != nil {
		return err
	}
	for i, b := range doc.Blocks {
		v, err := decodeBlock(b)
		if err != nil {
			return err
		}
		for _, s := range blockTexts(v) {
			if err := strictInline(s); err != nil {
				return badInput("Block %d: %s", i+1, err.(*InputError).Msg)
			}
		}
		if d, ok := v.(imageData); ok && !ownPath(d.url()) {
			return badInput("Block %d: Bilder müssen aus dem Paket kommen (media/…), externe Bild-Adressen sind nicht erlaubt.", i+1)
		}
	}
	return nil
}

// blockTexts liefert alle Inline-HTML-Felder eines Blocks.
func blockTexts(v any) []string {
	switch d := v.(type) {
	case paragraphData:
		return []string{d.Text}
	case headerData:
		return []string{d.Text}
	case listData:
		var out []string
		var walk func([]listItem)
		walk = func(items []listItem) {
			for _, it := range items {
				out = append(out, it.Content)
				walk(it.Items)
			}
		}
		walk(d.Items)
		return out
	case quoteData:
		return []string{d.Text, d.Caption}
	case imageData:
		return []string{d.Caption, d.Alt}
	case faqData:
		var out []string
		for _, it := range d.Items {
			out = append(out, it.Question, it.Answer)
		}
		return out
	case answerData:
		return []string{d.Question, d.Answer, d.Details}
	case ctaData:
		return []string{d.Text, d.Label}
	}
	return nil
}

// strictInline: nur erlaubte Inline-Tags, keine Attribute außer einem
// sicheren href an <a>. Ein „<“, das kein Tag ist, bleibt Text.
func strictInline(s string) error {
	for i := 0; i < len(s); i++ {
		if s[i] != '<' {
			continue
		}
		t, n, ok := parseTag(s[i:])
		if !ok {
			continue
		}
		if !inlineTags[t.name] {
			return badInput("HTML-Tag <%s> ist nicht erlaubt (erlaubt: fett, kursiv, Links).", t.name)
		}
		for a, val := range t.attrs {
			if strings.HasPrefix(a, "on") {
				return badInput("Event-Handler „%s=“ sind nicht erlaubt.", a)
			}
			if a != "href" || t.name != "a" {
				return badInput("Das Attribut „%s“ an <%s> ist nicht erlaubt.", a, t.name)
			}
			if _, _, ok := safeHref(val); !ok {
				return badInput("Die Link-Adresse „%s“ ist nicht erlaubt (https://, mailto:, tel: oder /…).", shortText(val))
			}
		}
		i += n - 1
	}
	return nil
}

func shortText(s string) string {
	if r := []rune(s); len(r) > 40 {
		return string(r[:40]) + "…"
	}
	return s
}

// PlanImportPath implementiert core.PageImporter.
func (m *module) PlanImportPath(ctx context.Context, parentPath, slug string) (string, error) {
	if m.st == nil {
		return "", errors.New("content: keine Datenbank")
	}
	return freePath(ctx, m.st.db, parentPath, slug)
}

// freePath: parentPath/slug oder mit -2, -3 … (nie eine bestehende Seite).
func freePath(ctx context.Context, q querier, parentPath, slug string) (string, error) {
	s := slug
	for n := 2; ; n++ {
		taken, err := pathExists(ctx, q, joinPath(parentPath, s), 0)
		if err != nil {
			return "", err
		}
		if !taken && !(parentPath == "" && isReserved(s)) {
			return joinPath(parentPath, s), nil
		}
		if n > 999 {
			return "", badInput("Für „%s“ ist keine freie Adresse zu finden.", slug)
		}
		s = withSuffix(slug, n)
	}
}

// ImportPage implementiert core.PageImporter.
func (m *module) ImportPage(ctx context.Context, p core.ImportPage, author int64) (out core.ImportedPage, err error) {
	if m.st == nil {
		return out, errors.New("content: keine Datenbank")
	}
	title, err := checkTitle(p.Title)
	if err != nil {
		return out, err
	}
	tx, err := m.st.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer rollback(tx, &err)
	pp, err := parentPath(ctx, tx, p.ParentID)
	if err != nil {
		return out, err
	}
	if err = checkImportSlug(pp, p.Slug); err != nil {
		return out, err
	}
	if err = checkImportBody(p.Body); err != nil {
		return out, err
	}
	path, err := freePath(ctx, tx, pp, p.Slug)
	if err != nil {
		return out, err
	}
	home := false
	if p.Home {
		var n int
		if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM content_pages WHERE is_home = 1`).Scan(&n); err != nil {
			return out, err
		}
		home = n == 0
	}
	now := m.st.unix()
	var parent, owner any
	if p.ParentID != 0 {
		parent = p.ParentID
	}
	if author != 0 {
		owner = author
	}
	slug := path[strings.LastIndexByte(path, '/')+1:]
	res, err := tx.ExecContext(ctx, `INSERT INTO content_pages (parent_id, slug, path, title, is_home, created_at, updated_at, owner_id, imported)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1)`, parent, slug, path, title, home, now, now, owner)
	if err != nil {
		return out, err
	}
	if out.ID, err = res.LastInsertId(); err != nil {
		return out, err
	}
	if out.RevisionID, err = addRevision(ctx, tx, out.ID, title, FormatBlocks, compact(p.Body), author, now); err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE content_revisions SET note = ? WHERE id = ?`, shortNote(p.Note), out.RevisionID); err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM content_redirects WHERE from_path = ?`, path); err != nil {
		return out, err
	}
	out.Path, out.Home = path, home
	return out, tx.Commit()
}

func shortNote(s string) string {
	if r := []rune(strings.TrimSpace(s)); len(r) > maxNoteLen {
		return string(r[:maxNoteLen])
	}
	return strings.TrimSpace(s)
}

// compact speichert das JSON ohne Einrückung (wie der Editor).
func compact(body string) string {
	var b bytes.Buffer
	if json.Compact(&b, []byte(body)) != nil {
		return body
	}
	return b.String()
}

// ImportedPageState implementiert core.PageImporter.
func (m *module) ImportedPageState(ctx context.Context, pageID, revisionID int64) (core.ImportedPageState, error) {
	var st core.ImportedPageState
	if m.st == nil {
		return st, nil
	}
	var status string
	var latest, children int64
	err := m.st.db.QueryRowContext(ctx, `SELECT title, status,
		IFNULL((SELECT MAX(id) FROM content_revisions WHERE page_id = p.id), 0),
		(SELECT COUNT(*) FROM content_pages c WHERE c.parent_id = p.id)
		FROM content_pages p WHERE id = ?`, pageID).Scan(&st.Title, &status, &latest, &children)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	st.Exists = true
	st.Edited = latest != revisionID
	st.Published = status == statusPublished
	st.HasChildren = children > 0
	return st, nil
}

// DeleteImportedPage implementiert core.PageImporter (gleiche Regeln wie
// Löschen im Admin: keine Unterseiten, keine Rechtstext-Historie).
func (m *module) DeleteImportedPage(ctx context.Context, pageID int64) error {
	if m.st == nil {
		return nil
	}
	return m.st.delete(ctx, pageID)
}
