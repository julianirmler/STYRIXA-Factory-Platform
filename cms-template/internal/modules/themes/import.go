package themes

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Content-Import unter Themes (Session T.1): Upload → Prüfung → Vorschau →
// Import Schritt für Schritt (Bilder im Browser verkleinert, ADR-001; Seiten
// per htmx, eine je Anfrage) → „Import rückgängig machen“. Content, Media
// und SEO erreicht das Modul nur über Kern-Schnittstellen.

const (
	importBase      = "/admin/themes/import"
	maxVariantBytes = 10 << 20
)

func (m *module) pages() core.PageImporter   { return core.FindPageImporter(m.d.Modules) }
func (m *module) media() core.MediaImporter  { return core.FindMediaImporter(m.d.Modules) }
func (m *module) seo() core.PageMetaImporter { return core.FindPageMetaImporter(m.d.Modules) }
func importURL(id int64) string              { return importBase + "/" + strconv.FormatInt(id, 10) }
func importNote(r importRow) string          { return "Importiert aus " + r.Name + " " + r.Version }

// ---------- Übersicht und Upload ----------

type importListView struct {
	Error   string
	Imports []importRow
}

func (m *module) importHome(w http.ResponseWriter, r *http.Request) {
	m.renderImports(w, r, http.StatusOK, "")
}

func (m *module) renderImports(w http.ResponseWriter, r *http.Request, status int, msg string) {
	list, err := m.im.list(r.Context())
	if err != nil {
		slog.Error("themes: Importe", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	m.d.Admin.Render(w, r, status, core.AdminPage{Title: "Content-Import", Template: "themes/import.html",
		Data: importListView{Error: msg, Imports: list}})
}

// importUpload nimmt das ZIP per fetch entgegen (CSRF im Header wie beim
// Theme-Upload) und antwortet mit JSON {url} oder {error}.
func (m *module) importUpload(w http.ResponseWriter, r *http.Request) {
	pi := m.pages()
	if pi == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Seiten sind in diesem CMS nicht verfügbar."})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxContentZip+64<<10)
	data, err := readUpload(r, maxContentZip, "50 MB", "das Inhaltspaket")
	var p *cpkg
	if err == nil {
		p, err = checkContentZip(data, func(ip core.ImportPage) error { return pi.CheckImportPage(r.Context(), ip) })
	}
	var id int64
	if err == nil {
		uid, _ := core.CurrentUser(r.Context())
		id, err = m.im.create(r.Context(), p, uid)
	}
	var ie inputError
	switch {
	case errors.As(err, &ie):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": ie.Error()})
	case err != nil:
		slog.Error("themes: Content-Import Upload", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Das Paket konnte nicht gespeichert werden. Bitte später erneut versuchen."})
	default:
		writeJSON(w, http.StatusCreated, map[string]string{"url": importURL(id)})
	}
}

// ---------- Vorschau, Fortschritt, Ergebnis ----------

type previewPage struct {
	Title, Path, Parent, Source string
	Renamed, Home               bool
	State                       string
	Link                        string // nach dem Import: Editor
}

type previewImage struct {
	Seq                 int
	Source, Alt, Folder string
	Decorative          bool
	State               string
}

type importView struct {
	Import     importRow
	Pages      []previewPage
	Images     []previewImage
	Notes      []string // Hinweise der Vorschau (zusätzlich zu Import.Warnings)
	Error      string
	Media      bool  // Bilder werden importiert (mod_media)
	PendingImg []int // noch zu verkleinernde Bilder
	PagesTotal int
	PagesDone  int
	Base       string
	Running    bool
	CanUndo    bool
}

func (m *module) importID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func (m *module) importShow(w http.ResponseWriter, r *http.Request) {
	id, ok := m.importID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	m.renderImport(w, r, http.StatusOK, id, "")
}

func (m *module) importView(r *http.Request, id int64) (importView, error) {
	ctx := r.Context()
	im, err := m.im.get(ctx, id)
	if err != nil {
		return importView{}, err
	}
	items, err := m.im.items(ctx, id)
	if err != nil {
		return importView{}, err
	}
	v := importView{Import: im, Media: m.media() != nil, Base: importURL(id), Running: im.Status == imStatusRunning,
		CanUndo: im.Status == imStatusDone}
	planned := map[int]string{} // seq → geplanter bzw. echter Pfad
	titles := map[int]string{}
	pi := m.pages()
	seoMissing := false
	for _, it := range items {
		switch it.Kind {
		case "image":
			v.Images = append(v.Images, previewImage{Seq: it.Seq, Source: it.Source, Alt: it.Alt, Folder: it.Folder,
				Decorative: it.Decorative, State: it.State})
			if v.Media && it.State == itemPending {
				v.PendingImg = append(v.PendingImg, it.Seq)
			}
		case "page":
			pp := previewPage{Title: it.Title, Source: it.Source, Home: it.Home, State: it.State}
			parentPath := ""
			if it.ParentSeq >= 0 {
				parentPath = planned[it.ParentSeq]
				pp.Parent = titles[it.ParentSeq]
			}
			want := it.Slug
			if parentPath != "" {
				want = parentPath + "/" + it.Slug
			}
			switch {
			case it.State == itemPending && pi != nil:
				if pp.Path, err = pi.PlanImportPath(ctx, parentPath, it.Slug); err != nil {
					return importView{}, err
				}
				pp.Renamed = pp.Path != want
			case it.Target != "":
				pp.Path = it.Target
			default:
				pp.Path = want
			}
			if it.TargetID != 0 && it.State == itemDone {
				pp.Link = "/admin/content/pages/" + strconv.FormatInt(it.TargetID, 10)
			}
			planned[it.Seq], titles[it.Seq] = pp.Path, it.Title
			v.Pages = append(v.Pages, pp)
			v.PagesTotal++
			if it.State != itemPending {
				v.PagesDone++
			}
			if it.SEOTitle != "" || it.SEODesc != "" {
				seoMissing = seoMissing || m.seo() == nil
			}
		}
	}
	if im.Status == imStatusChecked {
		for _, p := range v.Pages {
			if p.Renamed {
				v.Notes = append(v.Notes, fmt.Sprintf("Die Adresse für „%s“ ist schon vergeben – die Seite bekommt /%s.", p.Title, p.Path))
			}
		}
		if len(v.Images) > 0 && !v.Media {
			v.Notes = append(v.Notes, "Dieses CMS hat keine Mediathek: Die Bilder werden übersprungen, Bild-Blöcke entfallen.")
		}
		if seoMissing {
			v.Notes = append(v.Notes, "Dieses CMS hat kein SEO-Modul: SEO-Titel und -Beschreibungen werden übersprungen.")
		}
	}
	return v, nil
}

func (m *module) renderImport(w http.ResponseWriter, r *http.Request, status int, id int64, msg string) {
	v, err := m.importView(r, id)
	var ie inputError
	if errors.As(err, &ie) {
		m.renderImports(w, r, http.StatusNotFound, ie.Error())
		return
	}
	if err != nil {
		slog.Error("themes: Import anzeigen", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	v.Error = msg
	m.d.Admin.Render(w, r, status, core.AdminPage{Title: "Content-Import: " + v.Import.Name, Template: "themes/import-detail.html", Data: v})
}

// ---------- Ablauf ----------

func (m *module) importStart(w http.ResponseWriter, r *http.Request) {
	id, ok := m.importID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	changed, err := m.im.setStatus(ctx, id, imStatusChecked, imStatusRunning)
	if err == nil && changed && m.media() == nil {
		err = m.skipImages(r, id)
	}
	if err != nil {
		slog.Error("themes: Import starten", "err", err)
		m.renderImport(w, r, http.StatusInternalServerError, id, msgInternal)
		return
	}
	http.Redirect(w, r, importURL(id), http.StatusSeeOther)
}

// skipImages markiert alle Bilder als übersprungen (ohne mod_media).
func (m *module) skipImages(r *http.Request, id int64) error {
	items, err := m.im.items(r.Context(), id)
	if err != nil {
		return err
	}
	n := 0
	for _, it := range items {
		if it.Kind == "image" && it.State == itemPending {
			it.State = itemSkipped
			if err := m.im.setItem(r.Context(), id, it); err != nil {
				return err
			}
			n++
		}
	}
	if n > 0 {
		return m.im.addResult(r.Context(), id, fmt.Sprintf("%d Bilder übersprungen – dieses CMS hat keine Mediathek.", n))
	}
	return nil
}

func (m *module) importDiscard(w http.ResponseWriter, r *http.Request) {
	id, ok := m.importID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := m.im.discard(r.Context(), id); err != nil {
		var ie inputError
		if errors.As(err, &ie) {
			m.renderImport(w, r, http.StatusConflict, id, ie.Error())
			return
		}
		slog.Error("themes: Import verwerfen", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, importBase, http.StatusSeeOther)
}

// runningItem liefert einen Bestandteil eines laufenden Imports.
func (m *module) runningItem(w http.ResponseWriter, r *http.Request, kind string) (int64, importItem, bool) {
	id, ok := m.importID(r)
	seq, err := strconv.Atoi(r.PathValue("seq"))
	if !ok || err != nil {
		http.NotFound(w, r)
		return 0, importItem{}, false
	}
	it, err := m.im.item(r.Context(), id, seq)
	if err != nil || it.Kind != kind {
		http.NotFound(w, r)
		return 0, importItem{}, false
	}
	return id, it, true
}

// importImageFile liefert das Original für die Verkleinerung im Browser.
func (m *module) importImageFile(w http.ResponseWriter, r *http.Request) {
	id, it, ok := m.runningItem(w, r, "image")
	if !ok {
		return
	}
	ctype := allowedExt[strings.ToLower(pathExt(it.Source))]
	if ctype == "" || !strings.HasPrefix(ctype, "image/") {
		http.NotFound(w, r)
		return
	}
	serveFile(w, r, m.im.imageFile(id, it), ctype, "default-src 'none'; sandbox", "private, no-store")
}

func pathExt(p string) string {
	if i := strings.LastIndexByte(p, '.'); i >= 0 {
		return p[i:]
	}
	return ""
}

// importImage nimmt die im Browser erzeugten Varianten entgegen.
func (m *module) importImage(w http.ResponseWriter, r *http.Request) {
	id, it, ok := m.runningItem(w, r, "image")
	if !ok {
		return
	}
	mi := m.media()
	im, err := m.im.get(r.Context(), id)
	switch {
	case err != nil:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Diesen Import gibt es nicht (mehr)."})
		return
	case im.Status != imStatusRunning || mi == nil:
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Der Import läuft nicht."})
		return
	case it.State != itemPending:
		writeJSON(w, http.StatusOK, map[string]string{"state": it.State})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 3*maxVariantBytes+64<<10)
	vs, err := readVariants(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	uid, _ := core.CurrentUser(r.Context())
	img, err := mi.ImportImage(r.Context(), core.ImportImage{Name: it.Title, Alt: it.Alt, Decorative: it.Decorative,
		Folder: it.Folder, Variants: vs}, uid)
	if err != nil {
		var um core.UserMessager
		if errors.As(err, &um) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "„" + it.Source + "“: " + um.UserMessage()})
			return
		}
		slog.Error("themes: Import-Bild", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Das Bild konnte nicht gespeichert werden. Bitte erneut versuchen."})
		return
	}
	b, _ := json.Marshal(img)
	it.State, it.TargetID, it.Target = itemDone, img.ID, string(b)
	if err := m.im.setItem(r.Context(), id, it); err != nil {
		slog.Error("themes: Import-Bild speichern", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": msgInternal})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"state": itemDone})
}

func readVariants(r *http.Request) ([][]byte, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, errors.New("Ungültige Anfrage.")
	}
	var out [][]byte
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errors.New("Die Anfrage ist unvollständig oder zu groß.")
		}
		if part.FormName() != "variant" {
			continue
		}
		if len(out) == 3 {
			return nil, errors.New("Zu viele Bildgrößen (höchstens drei).")
		}
		b, err := io.ReadAll(io.LimitReader(part, maxVariantBytes+1))
		if err != nil || len(b) > maxVariantBytes {
			return nil, errors.New("Eine Bildgröße ist zu groß.")
		}
		out = append(out, b)
	}
	if len(out) == 0 {
		return nil, errors.New("Es wurde kein Bild übertragen.")
	}
	return out, nil
}

// importStep legt die nächste Seite an (htmx) und liefert das
// Fortschritts-Fragment; solange Seiten fehlen, lädt es den nächsten Schritt.
func (m *module) importStep(w http.ResponseWriter, r *http.Request) {
	id, ok := m.importID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	errMsg := ""
	if err := m.step(r, id); err != nil {
		var ie inputError
		if errors.As(err, &ie) {
			errMsg = ie.Error()
		} else {
			slog.Error("themes: Import-Schritt", "err", err)
			errMsg = "Beim Import ist ein Fehler aufgetreten. Bitte erneut versuchen."
		}
	}
	v, err := m.importView(r, id)
	if err != nil {
		slog.Error("themes: Import-Schritt anzeigen", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	v.Error = errMsg
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := stepTmpl().Execute(w, v); err != nil {
		slog.Error("themes: Import-Fragment", "err", err)
	}
}

// step führt genau einen Schritt aus.
func (m *module) step(r *http.Request, id int64) error {
	ctx := r.Context()
	im, err := m.im.get(ctx, id)
	if err != nil {
		return err
	}
	if im.Status != imStatusRunning {
		return nil
	}
	items, err := m.im.items(ctx, id)
	if err != nil {
		return err
	}
	bySeq := map[int]importItem{}
	var next *importItem
	for i, it := range items {
		bySeq[it.Seq] = it
		if it.Kind == "image" && it.State == itemPending {
			return inputError("Die Bilder sind noch nicht alle verarbeitet. Bitte die Seite neu laden.")
		}
		if next == nil && it.Kind == "page" && it.State == itemPending {
			next = &items[i]
		}
	}
	if next == nil {
		if ok, err := m.im.setStatus(ctx, id, imStatusRunning, imStatusDone); err != nil || !ok {
			return err
		}
		return m.im.cleanup(id)
	}
	pi := m.pages()
	if pi == nil {
		return errors.New("themes: kein PageImporter")
	}
	it := *next
	parentID := int64(0)
	if it.ParentSeq >= 0 {
		parent := bySeq[it.ParentSeq]
		if parent.State != itemDone {
			it.State = itemSkipped
			if err := m.im.setItem(ctx, id, it); err != nil {
				return err
			}
			return m.im.addResult(ctx, id, fmt.Sprintf("„%s“ übersprungen, weil die Elternseite fehlt.", it.Title))
		}
		parentID = parent.TargetID
	}
	body, err := resolveImages(it.Body, bySeq)
	if err != nil {
		return err
	}
	uid, _ := core.CurrentUser(ctx)
	res, err := pi.ImportPage(ctx, core.ImportPage{Title: it.Title, Slug: it.Slug, ParentID: parentID, Home: it.Home,
		Body: body, Note: importNote(im)}, uid)
	if err != nil {
		var um core.UserMessager
		if !errors.As(err, &um) {
			return err
		}
		it.State = itemSkipped
		if err := m.im.setItem(ctx, id, it); err != nil {
			return err
		}
		return m.im.addResult(ctx, id, fmt.Sprintf("„%s“ übersprungen: %s", it.Source, err.Error()))
	}
	it.State, it.TargetID, it.TargetRev, it.Target = itemDone, res.ID, res.RevisionID, res.Path
	if err := m.im.setItem(ctx, id, it); err != nil {
		return err
	}
	var notes []string
	if it.Home && !res.Home {
		notes = append(notes, fmt.Sprintf("„%s“ wurde nicht zur Startseite, weil es schon eine gibt.", it.Title))
	}
	if it.SEOTitle != "" || it.SEODesc != "" {
		if mi := m.seo(); mi != nil {
			if err := mi.ImportPageMeta(ctx, res.ID, it.SEOTitle, it.SEODesc); err != nil {
				var um core.UserMessager
				if !errors.As(err, &um) {
					return err
				}
				notes = append(notes, fmt.Sprintf("SEO-Felder von „%s“ übersprungen: %s", it.Title, um.UserMessage()))
			}
		}
	}
	return m.im.addResult(ctx, id, notes...)
}

// resolveImages ersetzt Platzhalter /__import__/<n> durch die Bilder der
// Mediathek; übersprungene Bilder fallen weg.
func resolveImages(body string, bySeq map[int]importItem) (string, error) {
	var doc struct {
		Blocks []mdBlock `json:"blocks"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		return "", err
	}
	out := doc.Blocks[:0]
	for _, b := range doc.Blocks {
		if b.Type == "image" {
			u, _ := b.Data["url"].(string)
			n, err := strconv.Atoi(strings.TrimPrefix(u, imgPlaceholder))
			it, ok := bySeq[n]
			if !strings.HasPrefix(u, imgPlaceholder) || err != nil || !ok || it.Kind != "image" || it.State != itemDone {
				continue
			}
			var img core.MediaImage
			if err := json.Unmarshal([]byte(it.Target), &img); err != nil {
				return "", err
			}
			alt, _ := b.Data["alt"].(string)
			if strings.TrimSpace(alt) == "" {
				alt = img.Alt
			}
			vars := make([]map[string]any, 0, len(img.Variants))
			for _, v := range img.Variants {
				vars = append(vars, map[string]any{"url": v.URL, "width": v.Width})
			}
			b.Data = map[string]any{"file": map[string]any{"url": img.URL}, "url": img.URL, "alt": alt,
				"caption": b.Data["caption"], "width": img.Width, "height": img.Height, "variants": vars}
		}
		out = append(out, b)
	}
	return blocksJSON(out)
}

// ---------- Rückgängig ----------

func (m *module) importUndo(w http.ResponseWriter, r *http.Request) {
	id, ok := m.importID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := m.undo(r, id); err != nil {
		var ie inputError
		if errors.As(err, &ie) {
			m.renderImport(w, r, http.StatusConflict, id, ie.Error())
			return
		}
		slog.Error("themes: Import rückgängig", "err", err)
		m.renderImport(w, r, http.StatusInternalServerError, id, msgInternal)
		return
	}
	http.Redirect(w, r, importURL(id), http.StatusSeeOther)
}

// undo löscht unbearbeitete Seiten (von innen nach außen) und danach
// unbearbeitete, nirgends verwendete Bilder; die übrigen werden genannt.
func (m *module) undo(r *http.Request, id int64) error {
	ctx := r.Context()
	ok, err := m.im.setStatus(ctx, id, imStatusDone, imStatusUndone)
	if err != nil {
		return err
	}
	if !ok {
		return inputError("Nur ein abgeschlossener Import kann rückgängig gemacht werden.")
	}
	items, err := m.im.items(ctx, id)
	if err != nil {
		return err
	}
	var removed int
	var kept []string
	pi, mi := m.pages(), m.media()
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if it.Kind != "page" || it.State != itemDone || pi == nil {
			continue
		}
		st, err := pi.ImportedPageState(ctx, it.TargetID, it.TargetRev)
		if err != nil {
			return err
		}
		reason := ""
		switch {
		case !st.Exists:
		case st.Edited:
			reason = "seit dem Import bearbeitet"
		case st.Published:
			reason = "veröffentlicht"
		case st.HasChildren:
			reason = "hat Unterseiten, die nicht aus diesem Import stammen oder bearbeitet wurden"
		default:
			if err := pi.DeleteImportedPage(ctx, it.TargetID); err != nil {
				var um core.UserMessager
				if !errors.As(err, &um) {
					return err
				}
				reason = um.UserMessage()
			}
		}
		if reason != "" {
			it.State = itemKept
			kept = append(kept, fmt.Sprintf("Seite „%s“ bleibt: %s.", st.Title, reason))
		} else {
			it.State = itemRemoved
			removed++
		}
		if err := m.im.setItem(ctx, id, it); err != nil {
			return err
		}
	}
	for _, it := range items {
		if it.Kind != "image" || it.State != itemDone || mi == nil {
			continue
		}
		st, err := mi.ImportedImageState(ctx, it.TargetID)
		if err != nil {
			return err
		}
		reason := ""
		switch {
		case !st.Exists:
		case st.Edited:
			reason = "seit dem Import bearbeitet"
		case len(st.Refs) > 0:
			reason = "wird verwendet auf: " + strings.Join(st.Refs, ", ")
		default:
			if err := mi.DeleteImportedImage(ctx, it.TargetID); err != nil {
				return err
			}
		}
		if reason != "" {
			it.State = itemKept
			kept = append(kept, fmt.Sprintf("Bild „%s“ bleibt: %s.", st.Name, reason))
		} else {
			it.State = itemRemoved
			removed++
		}
		if err := m.im.setItem(ctx, id, it); err != nil {
			return err
		}
	}
	msgs := []string{fmt.Sprintf("Rückgängig gemacht: %d Seiten und Bilder gelöscht.", removed)}
	return m.im.addResult(ctx, id, append(msgs, kept...)...)
}

// ---------- Hilfen ----------

// readUpload liest genau eine Datei „file“ aus dem Multipart-Body.
func readUpload(r *http.Request, max int64, label, what string) ([]byte, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, fail("Ungültige Anfrage – bitte %s über die Seite hochladen.", what)
	}
	var data []byte
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, tooLargeLabel(err, label)
		}
		if part.FormName() != "file" {
			continue
		}
		if data != nil {
			return nil, inputError("Bitte genau eine ZIP-Datei hochladen.")
		}
		b, err := io.ReadAll(io.LimitReader(part, max+1))
		if err != nil {
			return nil, tooLargeLabel(err, label)
		}
		if int64(len(b)) > max {
			return nil, fail("Die ZIP-Datei ist zu groß (höchstens %s).", label)
		}
		data = b
	}
	if len(data) == 0 {
		return nil, inputError("Bitte eine ZIP-Datei auswählen.")
	}
	return data, nil
}

func tooLargeLabel(err error, label string) error {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		return fail("Die ZIP-Datei ist zu groß (höchstens %s).", label)
	}
	return inputError("Die Anfrage ist unvollständig. Bitte erneut versuchen.")
}

// stepTmpl ist das Fortschritts-Fragment für htmx (kein Admin-Layout).
var stepTmpl = sync.OnceValue(func() *template.Template {
	return template.Must(template.New("step").Parse(`<div id="import-pages" class="import-progress"
{{- if and .Running (not .Error)}} hx-post="{{.Base}}/step" hx-trigger="load delay:50ms" hx-swap="outerHTML"{{end}}>
	<p><label for="import-pages-bar">Seiten</label>
	<progress id="import-pages-bar" max="{{.PagesTotal}}" value="{{.PagesDone}}">{{.PagesDone}} von {{.PagesTotal}}</progress></p>
	<p role="status" aria-live="polite">{{if .Running}}{{.PagesDone}} von {{.PagesTotal}} Seiten angelegt …{{else}}Fertig: {{.PagesDone}} von {{.PagesTotal}} Seiten bearbeitet. <a href="{{.Base}}">Ergebnis ansehen</a>{{end}}</p>
	{{with .Error}}<p class="err" role="alert">{{.}}</p>
	<button type="button" hx-post="{{$.Base}}/step" hx-target="#import-pages" hx-swap="outerHTML">Erneut versuchen</button>{{end}}
</div>`))
})
