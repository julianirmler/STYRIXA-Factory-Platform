package shop

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Produkt- und Kategorie-Admin (Session 5.2). Rollen: Produkte bearbeiten ab
// Redakteur; Varianten anlegen, Preise, Steuerklasse und Löschen nur Admins.

const (
	msgInternal    = "Es ist ein Fehler aufgetreten. Bitte später erneut versuchen."
	msgUnavailable = "Der Shop-Bereich ist gerade nicht verfügbar."
	pathProducts   = "/admin/shop/products"
	pathCategories = "/admin/shop/categories"
)

func (m *module) mountCatalog(mux *http.ServeMux) {
	editor := func(h http.HandlerFunc) http.Handler { return core.RequireRole(core.RoleEditor, h) }
	mux.Handle("GET /admin/shop/products", editor(m.productList))
	mux.Handle("POST /admin/shop/products", editor(m.productCreate))
	mux.Handle("GET /admin/shop/products/{id}", editor(m.productEdit))
	mux.Handle("POST /admin/shop/products/{id}", editor(m.productSave))
	mux.HandleFunc("POST /admin/shop/products/{id}/delete", m.productDelete)   // nur Admin (Standard)
	mux.HandleFunc("POST /admin/shop/products/{id}/variants", m.variantCreate) // nur Admin: Preis
	mux.Handle("POST /admin/shop/variants/{id}", editor(m.variantSave))        // Preis nur Admin (im Store)
	mux.HandleFunc("POST /admin/shop/variants/{id}/delete", m.variantDelete)   // nur Admin
	mux.Handle("POST /admin/shop/products/{id}/downloads", editor(m.uploadDownload))
	mux.Handle("GET /admin/shop/products/{id}/garantielabel.svg", editor(m.adminLabelSVG)) // Vorlage für das Browser-JPEG (5.6)
	mux.Handle("POST /admin/shop/products/{id}/garantielabel", editor(m.uploadLabelJPEG))
	mux.HandleFunc("POST /admin/shop/downloads/{id}/delete", m.downloadDelete) // nur Admin
	mux.Handle("GET /admin/shop/categories", editor(m.categoryList))
	mux.Handle("POST /admin/shop/categories", editor(m.categorySave))
	mux.Handle("POST /admin/shop/categories/{id}", editor(m.categorySave))
	mux.HandleFunc("POST /admin/shop/categories/{id}/delete", m.categoryDelete) // nur Admin
}

func (m *module) catReady(w http.ResponseWriter) bool {
	if m.cat == nil || m.d.Admin == nil {
		http.Error(w, msgUnavailable, http.StatusServiceUnavailable)
		return false
	}
	return true
}

func pathID(r *http.Request) int64 {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		return 0
	}
	return id
}

func formInt(r *http.Request, name string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(r.PostFormValue(name)))
	return n
}

func formID(v string) int64 {
	id, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || id < 0 {
		return 0
	}
	return id
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// userMsg liefert die Meldung eines Eingabefehlers oder "".
func userMsg(err error) string {
	var um core.UserMessager
	if errors.As(err, &um) {
		return um.UserMessage()
	}
	return ""
}

// ---------- Produktliste ----------

type tab struct {
	Label, URL string
	Count      int
	Current    bool
}

type productListRow struct {
	productRow
	TypeLabel, StatusLabel, Price string
}

type productListView struct {
	Rows    []productListRow
	Tabs    []tab
	Status  string
	Query   string
	Total   int
	Error   string
	IsAdmin bool
	Types   []option
	Title   string // Formular „Neues Produkt“
	Type    string
}

func labelOf(opts []option, v string) string {
	for _, o := range opts {
		if o.Value == v {
			return o.Label
		}
	}
	return v
}

func (m *module) productList(w http.ResponseWriter, r *http.Request) {
	if !m.catReady(w) {
		return
	}
	m.renderProductList(w, r, http.StatusOK, productListView{Type: TypePhysical})
}

func (m *module) renderProductList(w http.ResponseWriter, r *http.Request, status int, v productListView) {
	ctx := r.Context()
	q := r.URL.Query()
	v.Status, v.Query = q.Get("status"), strings.TrimSpace(q.Get("q"))
	if v.Status != "" && v.Status != "all" && !validOption(productStatuses, v.Status) {
		v.Status = ""
	}
	if len(v.Query) > 100 {
		v.Query = v.Query[:100]
	}
	v.IsAdmin, v.Types = core.IsAdmin(ctx), productTypes
	rows, err := m.cat.listProducts(ctx, v.Status, v.Query)
	var counts map[string]int
	if err == nil {
		counts, err = m.cat.statusCounts(ctx)
	}
	if err != nil {
		slog.Error("shop: Produktliste", "err", err)
		status, v.Error = http.StatusInternalServerError, msgInternal
	}
	for _, row := range rows {
		lr := productListRow{productRow: row, TypeLabel: labelOf(productTypes, row.Type), StatusLabel: labelOf(productStatuses, row.Status)}
		if row.HasPrice {
			lr.Price = row.MinPrice.Format("EUR", "de-AT")
			if row.Variants > 1 {
				lr.Price = "ab " + lr.Price
			}
		}
		v.Rows = append(v.Rows, lr)
	}
	link := func(st string) string {
		uq := url.Values{}
		if st != "" {
			uq.Set("status", st)
		}
		if v.Query != "" {
			uq.Set("q", v.Query)
		}
		if len(uq) == 0 {
			return pathProducts
		}
		return pathProducts + "?" + uq.Encode()
	}
	v.Total = counts[StatusDraft] + counts[StatusActive] + counts[StatusArchived]
	v.Tabs = []tab{
		{"Alle", link(""), counts[StatusDraft] + counts[StatusActive], v.Status == ""},
		{"Aktiv", link(StatusActive), counts[StatusActive], v.Status == StatusActive},
		{"Entwürfe", link(StatusDraft), counts[StatusDraft], v.Status == StatusDraft},
		{"Archiviert", link(StatusArchived), counts[StatusArchived], v.Status == StatusArchived},
	}
	m.d.Admin.Render(w, r, status, core.AdminPage{Title: "Produkte", Template: "shop/products.html", Data: v})
}

func (m *module) productCreate(w http.ResponseWriter, r *http.Request) {
	if !m.catReady(w) {
		return
	}
	title, typ := r.PostFormValue("title"), r.PostFormValue("product_type")
	id, err := m.cat.createProduct(r.Context(), title, typ)
	if msg := userMsg(err); msg != "" {
		m.renderProductList(w, r, http.StatusBadRequest, productListView{Error: msg, Title: title, Type: typ})
		return
	}
	if err != nil {
		slog.Error("shop: Produkt anlegen", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, productURL(id), http.StatusSeeOther)
}

func productURL(id int64) string { return pathProducts + "/" + strconv.FormatInt(id, 10) }

// ---------- Produkt bearbeiten ----------

type categoryOption struct {
	Category
	Checked bool
}

type variantView struct {
	Variant
	PriceInput, CompareInput, PriceLabel string
	History                              []pricePointView
}

type pricePointView struct{ Price, At string }

type downloadView struct {
	download
	SizeLabel, VariantLabel string
}

type productEditView struct {
	Product      Product
	ReturnCost   string // Eingabefeld
	Variants     []variantView
	NewVariant   variantForm
	Downloads    []downloadView
	Categories   []categoryOption
	Images       []core.MediaImage
	Types        []option
	Statuses     []option
	TaxClasses   []option
	MinAges      []option
	Units        []option
	Exclusions   []exclusion
	IsAdmin      bool
	Error        string
	ErrorAt      string // „product“, „variant-<id>“, „new-variant“
	Saved        string
	Disclaimer   string
	MaxMB        int
	Picker       bool // Bildwähler der Mediathek verfügbar
	Blocks       bool // Editor.js-Feld verfügbar
	LabelMinimum int
	DeliveryMax  int
	LabelSource  string // Soll-Wert des Garantielabel-Bilds ("" = kein Label)
}

// variantForm: Eingaben einer Variante (Strings, damit Fehleingaben stehen bleiben).
type variantForm struct {
	SKU, GTIN, Name, Price, CompareAt, Stock, WeightG, ContentAmount, ContentUnit string
	TrackStock                                                                    bool
}

func (m *module) productEdit(w http.ResponseWriter, r *http.Request) {
	if !m.catReady(w) {
		return
	}
	saved := ""
	switch r.URL.Query().Get("saved") {
	case "1":
		saved = "Gespeichert."
	case "variant":
		saved = "Variante gespeichert."
	case "deleted":
		saved = "Gelöscht."
	}
	m.renderProduct(w, r, http.StatusOK, pathID(r), nil, productEditView{Saved: saved, NewVariant: variantForm{TrackStock: true}})
}

// renderProduct lädt das Produkt id; form ≠ nil ersetzt die gespeicherten
// Produktfelder durch die abgeschickten (nach einem Eingabefehler).
func (m *module) renderProduct(w http.ResponseWriter, r *http.Request, status int, id int64, form *Product, v productEditView) {
	ctx := r.Context()
	p, err := m.cat.product(ctx, id)
	if errors.Is(err, errNotFound) {
		http.NotFound(w, r)
		return
	}
	if err == nil && form != nil {
		form.ID, form.UpdatedAt = p.ID, p.UpdatedAt
		p = *form
	}
	var vs []Variant
	var ds []download
	var cats []Category
	if err == nil {
		vs, err = m.cat.variants(ctx, id)
	}
	if err == nil {
		ds, err = m.cat.downloads(ctx, id)
	}
	if err == nil {
		cats, err = m.cat.categories(ctx)
	}
	if err != nil {
		slog.Error("shop: Produkt laden", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	v.Product = p
	if p.ReturnCost != nil {
		v.ReturnCost = p.ReturnCost.Input()
	}
	names := map[int64]string{}
	for _, vr := range vs {
		vv := variantView{Variant: vr, PriceInput: vr.Price.Input(), PriceLabel: vr.Price.Format("EUR", "de-AT")}
		if vr.CompareAt != nil {
			vv.CompareInput = vr.CompareAt.Input()
		}
		hist, err := m.cat.priceHistory(ctx, vr.ID, 5)
		if err != nil {
			slog.Error("shop: Preisverlauf", "err", err)
		}
		for _, h := range hist {
			vv.History = append(vv.History, pricePointView{h.Price.Format("EUR", "de-AT"), h.At})
		}
		names[vr.ID] = vr.SKU
		if vr.Name != "" {
			names[vr.ID] += " · " + vr.Name
		}
		v.Variants = append(v.Variants, vv)
	}
	for _, d := range ds {
		dv := downloadView{download: d, SizeLabel: formatBytes(d.Size), VariantLabel: "alle Varianten"}
		if d.VariantID != 0 {
			dv.VariantLabel = names[d.VariantID]
		}
		v.Downloads = append(v.Downloads, dv)
	}
	checked := map[int64]bool{}
	for _, c := range p.Categories {
		checked[c] = true
	}
	for _, c := range cats {
		v.Categories = append(v.Categories, categoryOption{c, checked[c.ID]})
	}
	if ms := core.FindMediaSource(m.d.Modules); ms != nil && len(p.Media) > 0 {
		imgs, err := ms.MediaImages(ctx, p.Media)
		if err != nil {
			slog.Error("shop: Produktbilder", "err", err)
		}
		for _, id := range p.Media {
			if img, ok := imgs[id]; ok {
				v.Images = append(v.Images, img)
			}
		}
	}
	v.Types, v.Statuses, v.TaxClasses, v.MinAges, v.Units, v.Exclusions = productTypes, productStatuses, taxClasses, minAges, contentUnits, withdrawalExclusions
	v.IsAdmin, v.Disclaimer, v.MaxMB = core.IsAdmin(ctx), core.LegalDisclaimer, int(maxDownloadBytes>>20)
	v.Picker = core.FindMediaSource(m.d.Modules) != nil
	v.Blocks = core.FindBlockContent(m.d.Modules) != nil
	v.LabelMinimum, v.DeliveryMax = labelWarrantyMin, maxDeliveryDays
	v.LabelSource = labelSource(v.Product)
	m.d.Admin.Render(w, r, status, core.AdminPage{Title: p.Title + " · Produkte", Template: "shop/product.html", Data: v, StyleNonce: v.Blocks})
}

// productFromForm liest die Produktfelder. Fehleingaben bei Zahlen werden zu
// Werten, die validate ablehnt (z. B. Lieferzeit 0).
func productFromForm(r *http.Request) (Product, string) {
	p := Product{
		Title: r.PostFormValue("title"), Slug: strings.TrimSpace(r.PostFormValue("slug")), Summary: r.PostFormValue("summary"),
		Body: strings.TrimSpace(r.PostFormValue("body")), Brand: r.PostFormValue("brand"), Status: r.PostFormValue("status"),
		TaxClass: r.PostFormValue("tax_class"), Type: r.PostFormValue("product_type"),
		DeliveryDay: formInt(r, "delivery_days"), MinAge: formInt(r, "min_age"), Warranty: formInt(r, "warranty_months"),
		WarrantyBr: r.PostFormValue("warranty_brand"), WarrantyMod: r.PostFormValue("warranty_model"),
		Freight: r.PostFormValue("freight") == "1", Exclusion: r.PostFormValue("withdrawal_exclusion"),
		Electronic: r.PostFormValue("electronic") == "1",
	}
	if strings.TrimSpace(r.PostFormValue("warranty_months")) == "" {
		p.Warranty = 0
	}
	rc := strings.TrimSpace(r.PostFormValue("return_cost"))
	if rc != "" {
		if c, ok := ParseCents(rc); ok {
			p.ReturnCost = &c
		} else {
			return p, "Die Rücksendekosten sind kein gültiger Betrag (z. B. 49,00)."
		}
	}
	seen := map[int64]bool{}
	for _, s := range r.PostForm["category"] {
		if id := formID(s); id > 0 && !seen[id] {
			seen[id] = true
			p.Categories = append(p.Categories, id)
		}
	}
	seen = map[int64]bool{}
	for _, s := range r.PostForm["media"] {
		if id := formID(s); id > 0 && !seen[id] && len(p.Media) < 20 {
			seen[id] = true
			p.Media = append(p.Media, id)
		}
	}
	return p, ""
}

func (m *module) productSave(w http.ResponseWriter, r *http.Request) {
	if !m.catReady(w) {
		return
	}
	ctx := r.Context()
	id := pathID(r)
	p, msg := productFromForm(r)
	p.ID = id
	admin := core.IsAdmin(ctx)
	if msg == "" {
		msg = m.checkBody(ctx, p.Body, admin)
	}
	var err error
	if msg == "" {
		err = m.cat.saveProduct(ctx, p, admin)
		msg = userMsg(err)
	}
	switch {
	case errors.Is(err, errNotFound):
		http.NotFound(w, r)
	case msg != "":
		if !admin { // Steuerklasse zeigt weiter den gespeicherten Wert
			if old, err := m.cat.product(ctx, id); err == nil {
				p.TaxClass, p.Electronic = old.TaxClass, old.Electronic
			}
		}
		m.renderProduct(w, r, http.StatusBadRequest, id, &p, productEditView{Error: msg, ErrorAt: "product", NewVariant: variantForm{TrackStock: true}})
	case err != nil:
		slog.Error("shop: Produkt speichern", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
	default:
		http.Redirect(w, r, productURL(id)+"?saved=1", http.StatusSeeOther)
	}
}

// checkBody prüft den Produkttext mit den Regeln der Content-Seiten.
func (m *module) checkBody(ctx context.Context, body string, admin bool) string {
	if body == "" {
		return ""
	}
	bc := core.FindBlockContent(m.d.Modules)
	if bc == nil {
		return "Der Produkttext kann gerade nicht geprüft werden."
	}
	if err := bc.ValidateBlocks(body, admin); err != nil {
		if msg := userMsg(err); msg != "" {
			return "Produkttext: " + msg
		}
		return "Der Produkttext ist ungültig."
	}
	return ""
}

func (m *module) productDelete(w http.ResponseWriter, r *http.Request) {
	if !m.catReady(w) {
		return
	}
	id := pathID(r)
	keys, err := m.cat.deleteProduct(r.Context(), id)
	switch msg := userMsg(err); {
	case errors.Is(err, errNotFound):
		http.NotFound(w, r)
	case msg != "":
		m.renderProduct(w, r, http.StatusBadRequest, id, nil, productEditView{Error: msg, ErrorAt: "product", NewVariant: variantForm{TrackStock: true}})
	case err != nil:
		slog.Error("shop: Produkt löschen", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
	default:
		m.removeFiles(keys)
		http.Redirect(w, r, pathProducts, http.StatusSeeOther)
	}
}

// ---------- Varianten ----------

func variantFromForm(r *http.Request) (Variant, variantForm, string) {
	f := variantForm{
		SKU: r.PostFormValue("sku"), GTIN: r.PostFormValue("gtin"), Name: r.PostFormValue("name"),
		Price: strings.TrimSpace(r.PostFormValue("price")), CompareAt: strings.TrimSpace(r.PostFormValue("compare_at")),
		Stock: strings.TrimSpace(r.PostFormValue("stock")), WeightG: strings.TrimSpace(r.PostFormValue("weight_g")),
		ContentAmount: r.PostFormValue("content_amount"), ContentUnit: r.PostFormValue("content_unit"),
		TrackStock: r.PostFormValue("track_stock") == "1",
	}
	v := Variant{SKU: f.SKU, GTIN: f.GTIN, Name: f.Name, TrackStock: f.TrackStock, ContentAmount: f.ContentAmount, ContentUnit: f.ContentUnit}
	var ok bool
	if v.Price, ok = ParseCents(f.Price); !ok {
		return v, f, "Bitte einen gültigen Preis angeben (z. B. 12,90)."
	}
	if f.CompareAt != "" {
		c, ok := ParseCents(f.CompareAt)
		if !ok {
			return v, f, "Der Streichpreis ist kein gültiger Betrag."
		}
		v.CompareAt = &c
	}
	var err error
	if f.Stock != "" {
		if v.Stock, err = strconv.Atoi(f.Stock); err != nil {
			return v, f, "Der Lagerbestand muss eine ganze Zahl sein."
		}
	}
	if f.WeightG != "" {
		if v.WeightG, err = strconv.Atoi(f.WeightG); err != nil {
			return v, f, "Das Gewicht bitte in ganzen Gramm angeben."
		}
	}
	return v, f, ""
}

func (m *module) variantCreate(w http.ResponseWriter, r *http.Request) {
	if !m.catReady(w) {
		return
	}
	productID := pathID(r)
	v, f, msg := variantFromForm(r)
	v.ProductID = productID
	var err error
	if msg == "" {
		_, err = m.cat.addVariant(r.Context(), v)
		msg = userMsg(err)
	}
	switch {
	case errors.Is(err, errNotFound):
		http.NotFound(w, r)
	case msg != "":
		m.renderProduct(w, r, http.StatusBadRequest, productID, nil, productEditView{Error: msg, ErrorAt: "new-variant", NewVariant: f})
	case err != nil:
		slog.Error("shop: Variante anlegen", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
	default:
		http.Redirect(w, r, productURL(productID)+"?saved=variant#varianten", http.StatusSeeOther)
	}
}

func (m *module) variantSave(w http.ResponseWriter, r *http.Request) {
	if !m.catReady(w) {
		return
	}
	ctx := r.Context()
	old, err := m.cat.variant(ctx, pathID(r))
	if errors.Is(err, errNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		slog.Error("shop: Variante", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Ungültige Anfrage.", http.StatusBadRequest)
		return
	}
	admin := core.IsAdmin(ctx)
	if !admin { // Preisfelder sind für Redakteure gesperrt und fehlen im Formular
		r.PostForm.Set("price", old.Price.Input())
		if old.CompareAt != nil {
			r.PostForm.Set("compare_at", old.CompareAt.Input())
		} else {
			r.PostForm.Del("compare_at")
		}
	}
	v, _, msg := variantFromForm(r)
	v.ID = old.ID
	if msg == "" {
		err = m.cat.saveVariant(ctx, v, admin)
		msg = userMsg(err)
	}
	switch {
	case errors.Is(err, errNotFound):
		http.NotFound(w, r)
	case msg != "":
		m.renderProduct(w, r, http.StatusBadRequest, old.ProductID, nil,
			productEditView{Error: msg, ErrorAt: "variant-" + strconv.FormatInt(old.ID, 10), NewVariant: variantForm{TrackStock: true}})
	case err != nil:
		slog.Error("shop: Variante speichern", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
	default:
		http.Redirect(w, r, productURL(old.ProductID)+"?saved=variant#varianten", http.StatusSeeOther)
	}
}

func (m *module) variantDelete(w http.ResponseWriter, r *http.Request) {
	if !m.catReady(w) {
		return
	}
	ctx := r.Context()
	id := pathID(r)
	productID, keys, err := m.cat.deleteVariant(ctx, id)
	switch msg := userMsg(err); {
	case errors.Is(err, errNotFound):
		http.NotFound(w, r)
	case msg != "":
		old, verr := m.cat.variant(ctx, id)
		if verr != nil {
			http.Error(w, msg, http.StatusBadRequest)
			return
		}
		m.renderProduct(w, r, http.StatusBadRequest, old.ProductID, nil,
			productEditView{Error: msg, ErrorAt: "variant-" + strconv.FormatInt(id, 10), NewVariant: variantForm{TrackStock: true}})
	case err != nil:
		slog.Error("shop: Variante löschen", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
	default:
		m.removeFiles(keys)
		http.Redirect(w, r, productURL(productID)+"?saved=deleted#varianten", http.StatusSeeOther)
	}
}

// ---------- Download-Dateien ----------

func (m *module) downloadDelete(w http.ResponseWriter, r *http.Request) {
	if !m.catReady(w) {
		return
	}
	d, err := m.cat.deleteDownload(r.Context(), pathID(r))
	switch msg := userMsg(err); {
	case errors.Is(err, errNotFound):
		http.NotFound(w, r)
	case msg != "":
		m.renderProduct(w, r, http.StatusBadRequest, d.ProductID, nil, productEditView{Error: msg, ErrorAt: "downloads", NewVariant: variantForm{TrackStock: true}})
	case err != nil:
		slog.Error("shop: Download löschen", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
	default:
		m.removeFiles([]string{d.Key})
		http.Redirect(w, r, productURL(d.ProductID)+"?saved=deleted#dateien", http.StatusSeeOther)
	}
}

// ---------- Kategorien ----------

type categoryRow struct {
	Category
	Parents []categoryOption // mögliche Elternkategorien (ohne sich selbst und Unterkategorien)
}

type categoryListView struct {
	Rows    []categoryRow
	All     []Category
	IsAdmin bool
	Error   string
	ErrorAt string
	Saved   bool
	New     Category
}

func (m *module) categoryList(w http.ResponseWriter, r *http.Request) {
	if !m.catReady(w) {
		return
	}
	m.renderCategories(w, r, http.StatusOK, categoryListView{Saved: r.URL.Query().Get("saved") == "1"})
}

func (m *module) renderCategories(w http.ResponseWriter, r *http.Request, status int, v categoryListView) {
	cats, err := m.cat.categories(r.Context())
	if err != nil {
		slog.Error("shop: Kategorien", "err", err)
		status, v.Error = http.StatusInternalServerError, msgInternal
	}
	v.All, v.IsAdmin = cats, core.IsAdmin(r.Context())
	for i, c := range cats {
		row := categoryRow{Category: c}
		// Unterkategorien folgen direkt mit größerer Tiefe – die fallen weg.
		skip := map[int64]bool{c.ID: true}
		for _, d := range cats[i+1:] {
			if d.Depth <= c.Depth {
				break
			}
			skip[d.ID] = true
		}
		for _, o := range cats {
			if !skip[o.ID] {
				row.Parents = append(row.Parents, categoryOption{o, o.ID == c.ParentID})
			}
		}
		v.Rows = append(v.Rows, row)
	}
	m.d.Admin.Render(w, r, status, core.AdminPage{Title: "Kategorien", Template: "shop/categories.html", Data: v})
}

func (m *module) categorySave(w http.ResponseWriter, r *http.Request) {
	if !m.catReady(w) {
		return
	}
	c := Category{ID: pathID(r), ParentID: formID(r.PostFormValue("parent_id")), Title: r.PostFormValue("title"),
		Slug: strings.TrimSpace(r.PostFormValue("slug")), Position: formInt(r, "position")}
	if r.PathValue("id") != "" && c.ID == 0 {
		http.NotFound(w, r)
		return
	}
	_, err := m.cat.saveCategory(r.Context(), c)
	switch msg := userMsg(err); {
	case errors.Is(err, errNotFound):
		http.NotFound(w, r)
	case msg != "":
		at := "new"
		v := categoryListView{Error: msg}
		if c.ID != 0 {
			at = "cat-" + strconv.FormatInt(c.ID, 10)
		} else {
			v.New = c
		}
		v.ErrorAt = at
		m.renderCategories(w, r, http.StatusBadRequest, v)
	case err != nil:
		slog.Error("shop: Kategorie speichern", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
	default:
		http.Redirect(w, r, pathCategories+"?saved=1", http.StatusSeeOther)
	}
}

func (m *module) categoryDelete(w http.ResponseWriter, r *http.Request) {
	if !m.catReady(w) {
		return
	}
	err := m.cat.deleteCategory(r.Context(), pathID(r))
	switch {
	case errors.Is(err, errNotFound):
		http.NotFound(w, r)
	case err != nil:
		slog.Error("shop: Kategorie löschen", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
	default:
		http.Redirect(w, r, pathCategories+"?saved=1", http.StatusSeeOther)
	}
}
