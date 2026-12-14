package shop

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Katalog- und Produktseiten (Session 5.3): öffentliche Routen über die
// Shop-Templates des Themes (shop/catalog.html, shop/product.html), sonst die
// Rückfall-Templates unten. Preisangaben und Pflichtangaben erzeugt dieses
// Modul; Themes geben sie über die Pflicht-Hooks stx:price und stx:product aus.

//go:embed public/*.html
var publicTmpl embed.FS

//go:embed assets/eu-label/*.svg assets/eu-label/*.jpg assets/public.css
var publicAssets embed.FS

// Öffentliche Pfade.
const (
	pathShop        = "/shop"
	pathCategory    = "/shop/kategorie/"
	pageSize        = 24
	themeCatalog    = "shop/catalog.html"
	themeProduct    = "shop/product.html"
	titleCatalog    = "Shop"
	msgNoProducts   = "Derzeit sind hier keine Produkte verfügbar."
	textGuaranteeH1 = "Gesetzliche Gewährleistung"
)

// reservedProductSlugs belegen eigene Routen unter /shop/.
var reservedProductSlugs = []string{"kategorie", "warenkorb", "kasse", "gewaehrleistung", "garantielabel", "static", "webhook", "produkt", "konto", "danke", "download"}

func reservedProductSlug(s string) bool {
	for _, r := range reservedProductSlugs {
		if s == r {
			return true
		}
	}
	return false
}

func (m *module) mountStorefront(mux *http.ServeMux) {
	mux.HandleFunc("GET /shop", m.catalogPage)
	mux.HandleFunc("GET /shop/{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, pathShop, http.StatusMovedPermanently)
	})
	mux.HandleFunc("GET /shop/kategorie/{slug}", m.catalogPage)
	mux.HandleFunc("GET /shop/gewaehrleistung", m.guaranteePage)
	mux.HandleFunc("GET /shop/garantielabel/{file}", m.labelSVG)
	mux.HandleFunc("GET /shop/static/{file...}", m.publicStatic)
	mux.HandleFunc("GET /shop/{slug}", m.productPage)
}

// ---------- Ansichten (Datenvertrag der Shop-Templates) ----------

// ProductView ist .Product bzw. ein Eintrag von .Products.
type ProductView struct {
	ID             int64
	Title, Slug    string
	URL            string // /shop/<slug>
	Summary, Brand string
	Type           string        // physical | digital | service
	Body           template.HTML // nur auf der Produktseite
	Image          *core.MediaImage
	Images         []core.MediaImage
	Variants       []VariantView
	Price          Cents  // Preis der günstigsten Variante (Cent, für {{money}})
	PriceFrom      bool   // Varianten haben unterschiedliche Preise („ab“)
	BasePrice      string // Grundpreis der günstigsten Variante, formatiert; "" = keiner
	CompareAt      Cents  // Streichpreis der günstigsten Variante; 0 = keiner
	LowestPrice30d Cents  // Referenzpreis nach § 9a PrAG; nur mit CompareAt
	Available      bool
	DeliveryDays   int
	MinAge         int

	priceHTML, productHTML, jsonLD template.HTML
}

// StxPrice liefert die Preisangabe (Hook stx:price).
func (p ProductView) StxPrice() template.HTML { return p.priceHTML }

// StxProduct liefert Hinweise und Labels (Hook stx:product).
func (p ProductView) StxProduct() template.HTML { return p.productHTML }

// VariantView ist eine Variante auf der Produktseite.
type VariantView struct {
	ID             int64
	SKU, GTIN      string
	Name           string
	Price          Cents
	CompareAt      Cents
	LowestPrice30d Cents
	BasePrice      string
	Available      bool
}

// CategoryView ist ein Eintrag von .Categories bzw. .Category.
type CategoryView struct {
	Title, Slug, URL string
	Depth            int
	Active           bool
}

// CatalogData ist .Data im Katalog (Blättern).
type CatalogData struct {
	Page, Pages int
	Prev, Next  string // "" = keine
	Total       int
}

// reqEnv sind die Angaben einer Anfrage, die alle Preis- und Hinweistexte brauchen.
type reqEnv struct {
	region        string
	siteURL       string
	smallBusiness bool
	shippingURL   string // Pflichtseite „Versand & Zahlung“ ("" = nicht veröffentlicht)
	withdrawalURL string // Pflichtseite „Widerrufsbelehrung“
	now           time.Time
}

func (m *module) env(ctx context.Context) (reqEnv, error) {
	e := reqEnv{region: core.Regions[0], now: time.Now().UTC()}
	if m.d.Settings != nil {
		all, err := m.d.Settings.GetAll(ctx)
		if err != nil {
			return e, err
		}
		if core.ValidRegion(all[core.KeySiteRegion]) {
			e.region = all[core.KeySiteRegion]
		}
		e.siteURL = all[core.KeySiteURL]
		op, err := core.LoadOperator(ctx, m.d.Settings)
		if err != nil {
			return e, err
		}
		e.smallBusiness = op.SmallBusiness
	}
	if lp := core.FindLegalPages(m.d.Modules); lp != nil {
		for _, k := range []struct {
			kind core.LegalKind
			dst  *string
		}{{core.LegalShipping, &e.shippingURL}, {core.LegalWithdrawal, &e.withdrawalURL}} {
			t, ok, err := lp.LegalPage(ctx, k.kind)
			if err != nil {
				return e, err
			}
			if ok && t.RevisionID != 0 {
				*k.dst = t.Path
			}
		}
	}
	return e, nil
}

func (e reqEnv) money(c Cents) string { return core.FormatMoney(e.region, int64(c)) }

// ---------- Preis-HTML ----------

var priceTmpl = sync.OnceValue(func() *template.Template {
	return template.Must(template.New("price").Parse(
		`{{define "amount"}}<span class="stx-price-line">{{if .From}}<span class="stx-price-from">ab</span> {{end}}<span class="stx-price-amount">{{.Price}}</span>` +
			`{{with .Compare}} <span class="stx-price-compare">statt <s>{{.}}</s></span>{{end}}</span>` +
			`{{with .Lowest}}<span class="stx-price-lowest">` + TextLowest30 + `: {{.}}</span>{{end}}` +
			`{{with .Base}}<span class="stx-price-base">` + TextBasePrice + `: {{.}}</span>{{end}}{{end}}` +
			`{{define "note"}}<span class="stx-price-note">{{if .Small}}` + TextSmallBusiness + `{{else}}` + TextInclVAT + `{{end}}` +
			`{{if .Shipping}}{{if .Small}} {{else}}, {{end}}{{if .ShipURL}}zzgl. <a href="{{.ShipURL}}">Versand</a>{{else}}` + TextPlusShipping + `{{end}}{{end}}</span>{{end}}` +
			`{{define "single"}}<div class="stx-price">{{template "amount" .}}{{template "note" .}}</div>{{end}}` +
			`{{define "list"}}<div class="stx-price"><ul class="stx-price-variants">{{range .Variants}}<li>` +
			`<span class="stx-price-variant">{{.Name}}</span>{{template "amount" .}}{{if not .Available}}<span class="stx-price-stock">derzeit nicht lieferbar</span>{{end}}</li>{{end}}</ul>` +
			`{{template "note" .}}</div>{{end}}`))
})

type priceData struct {
	From                   bool
	Name                   string
	Price, Compare, Lowest string
	Base                   string
	Available              bool
	Small, Shipping        bool
	ShipURL                string
	Variants               []priceData
}

func (e reqEnv) variantPrice(v VariantView) priceData {
	d := priceData{Name: v.Name, Price: e.money(v.Price), Base: v.BasePrice, Available: v.Available}
	if v.CompareAt > 0 {
		d.Compare, d.Lowest = e.money(v.CompareAt), e.money(v.LowestPrice30d)
	}
	return d
}

// priceHTML: Katalog = günstigste Variante („ab“ bei unterschiedlichen
// Preisen); Produktseite = jede Variante einzeln.
func (e reqEnv) priceHTML(p ProductView, detail bool) (template.HTML, error) {
	if len(p.Variants) == 0 {
		return "", nil
	}
	var d priceData
	name := "single"
	if detail && len(p.Variants) > 1 {
		name = "list"
		for _, v := range p.Variants {
			d.Variants = append(d.Variants, e.variantPrice(v))
		}
	} else {
		d = e.variantPrice(cheapest(p.Variants))
		d.From = p.PriceFrom
	}
	d.Small, d.Shipping, d.ShipURL = e.smallBusiness, p.Type == TypePhysical, e.shippingURL
	var b bytes.Buffer
	err := priceTmpl().ExecuteTemplate(&b, name, d)
	return template.HTML(b.String()), err
}

func cheapest(vs []VariantView) VariantView {
	best := vs[0]
	for _, v := range vs[1:] {
		if v.Price < best.Price {
			best = v
		}
	}
	return best
}

// ---------- Hinweise und Labels (stx:product) ----------

// exclusionTexts: Hinweise für Kunden zu den Ausschlussgründen (R-INF-6).
// Ob ein Grund zutrifft, entscheidet der Betreiber (Betreiberpflicht).
var exclusionTexts = map[string]string{
	"financial":     "Kein Widerrufsrecht: Der Preis hängt von Schwankungen auf dem Finanzmarkt ab (§ 18 Abs. 1 Z 2 FAGG).",
	"custom":        "Kein Widerrufsrecht: Die Ware wird nach Ihren Vorgaben angefertigt oder auf Ihre persönlichen Bedürfnisse zugeschnitten (§ 18 Abs. 1 Z 3 FAGG).",
	"perishable":    "Kein Widerrufsrecht: Die Ware kann schnell verderben oder ihr Verfallsdatum würde schnell überschritten (§ 18 Abs. 1 Z 4 FAGG).",
	"hygiene":       "Das Widerrufsrecht erlischt, wenn Sie die Versiegelung nach der Lieferung entfernen – die Ware ist aus Gründen des Gesundheitsschutzes oder der Hygiene dann nicht zur Rückgabe geeignet (§ 18 Abs. 1 Z 5 FAGG).",
	"mixed":         "Das Widerrufsrecht erlischt, wenn die Ware nach der Lieferung untrennbar mit anderen Gütern vermischt wurde (§ 18 Abs. 1 Z 6 FAGG).",
	"alcohol":       "Kein Widerrufsrecht: alkoholisches Getränk mit marktabhängigem Preis, Lieferung frühestens 30 Tage nach Vertragsabschluss (§ 18 Abs. 1 Z 7 FAGG).",
	"sealed_media":  "Das Widerrufsrecht erlischt, wenn Sie die Versiegelung der Ton- oder Videoaufnahme oder Software nach der Lieferung entfernen (§ 18 Abs. 1 Z 8 FAGG).",
	"press":         "Kein Widerrufsrecht für Zeitungen, Zeitschriften und Illustrierte (§ 18 Abs. 1 Z 9 FAGG).",
	"leisure_date":  "Kein Widerrufsrecht: Die Leistung wird zu einem festen Termin oder in einem festen Zeitraum erbracht (§ 18 Abs. 1 Z 10 FAGG).",
	"urgent_repair": "Kein Widerrufsrecht für dringende Reparatur- oder Instandhaltungsarbeiten, die Sie ausdrücklich angefordert haben (§ 18 Abs. 2 FAGG).",
}

// Feste Hinweise je Produkttyp.
const (
	textDigitalLoss = "Ihr Widerrufsrecht erlischt, wenn Sie ausdrücklich zustimmen, dass wir vor Ablauf der Widerrufsfrist mit der Bereitstellung beginnen, und bestätigen, dass Sie dadurch Ihr Widerrufsrecht verlieren (§ 18 Abs. 1 Z 11 FAGG)."
	textServiceLoss = "Verlangen Sie, dass wir vor Ablauf der Widerrufsfrist mit der Dienstleistung beginnen, zahlen Sie bei einem Widerruf einen anteiligen Betrag; ist die Dienstleistung vollständig erbracht, erlischt das Widerrufsrecht (§ 16 und § 18 Abs. 1 Z 1 FAGG)."
	textDigitalWarr = "Für digitale Inhalte gilt die gesetzliche Gewährleistung nach dem Verbrauchergewährleistungsgesetz (VGG)."
	textServiceWarr = "Für Dienstleistungen gilt die gesetzliche Gewährleistung."
	textLabelInfo   = "Informationen zur Haltbarkeitsgarantie der EU"
)

var productTmpl = sync.OnceValue(func() *template.Template {
	return template.Must(template.New("product").Parse(
		`<div class="stx-product-info"><ul class="stx-product-notes">` +
			`{{if .Physical}}<li class="stx-note-delivery">{{if .Available}}Lieferzeit: {{.Delivery}}{{else}}Derzeit nicht lieferbar.{{end}}</li>{{end}}` +
			`{{with .MinAge}}<li class="stx-note-age">Abgabe nur an Personen ab {{.}} Jahren.</li>{{end}}` +
			`{{with .ReturnCost}}<li class="stx-note-freight">Speditionsware: Die Ware kann nicht normal mit der Post zurückgesendet werden. Die Kosten der Rücksendung betragen höchstens {{.}}{{if $.WithdrawalURL}} – wer sie trägt, steht in der <a href="{{$.WithdrawalURL}}">Widerrufsbelehrung</a>{{end}}.</li>{{end}}` +
			`{{with .Withdrawal}}<li class="stx-note-withdrawal">{{.}}</li>{{end}}` +
			`{{if .Physical}}<li class="stx-note-warranty">Es gilt die gesetzliche Gewährleistung: <a href="` + core.PathGuarantee + `">` + core.TextGuarantee + `</a></li>` +
			`{{else}}<li class="stx-note-warranty">{{.Warranty}}</li>{{end}}` +
			`</ul>{{with .Label}}<div class="stx-garan"><details><summary><img src="{{.Nested}}" width="368" height="57" alt="{{.Alt}}" style="width:min(100%,16rem);height:auto"></summary>` +
			`<img src="{{.Full}}" width="269" height="283" alt="" style="display:block;width:min(100%,360px);height:auto"></details>` +
			`<a href="` + urlCommercialGuara + `" rel="noopener">` + textLabelInfo + `</a></div>{{end}}` +
			`{{with .Buy}}<form class="stx-buy" method="post" action="` + pathCart + `">` +
			`{{if gt (len .) 1}}<label for="stx-variant">Variante</label><select id="stx-variant" name="variant">{{range .}}<option value="{{.ID}}"{{if not .Available}} disabled{{end}}>{{.Name}} – {{.Price}}{{if not .Available}} (derzeit nicht lieferbar){{end}}</option>{{end}}</select>` +
			`{{else}}{{range .}}<input type="hidden" name="variant" value="{{.ID}}">{{end}}{{end}}` +
			`<label for="stx-qty">Menge</label><input id="stx-qty" name="qty" type="number" min="1" max="99" value="1" inputmode="numeric" class="stx-qty">` +
			`<button type="submit" class="stx-button">In den Warenkorb</button></form>{{end}}</div>`))
})

type buyOption struct {
	ID        int64
	Name      string
	Price     string
	Available bool
}

type labelData struct{ Nested, Full, Alt string }

// InfoURL/InfoText: Pflicht-Link neben dem Garantielabel (Kasse, 5.6).
func (labelData) InfoURL() string  { return urlCommercialGuara }
func (labelData) InfoText() string { return textLabelInfo }

type productData struct {
	Physical, Available bool
	Delivery            string
	MinAge              int
	ReturnCost          string
	WithdrawalURL       string
	Withdrawal          string
	Warranty            string
	Label               *labelData
	Buy                 []buyOption // Formular „In den Warenkorb“; leer = nicht lieferbar
}

func (e reqEnv) productHTML(p Product, available bool, variants []VariantView) (template.HTML, error) {
	d := productData{Physical: p.Type == TypePhysical, Available: available, MinAge: p.MinAge, WithdrawalURL: e.withdrawalURL}
	if available {
		for _, v := range variants {
			d.Buy = append(d.Buy, buyOption{ID: v.ID, Name: v.Name, Price: e.money(v.Price), Available: v.Available})
		}
	}
	if d.Physical {
		d.Delivery = strconv.Itoa(p.DeliveryDay) + " Tage"
		if p.DeliveryDay == 1 {
			d.Delivery = "1 Tag"
		}
		if p.Freight && p.ReturnCost != nil {
			d.ReturnCost = e.money(*p.ReturnCost)
		}
	}
	switch {
	case p.Exclusion != "":
		d.Withdrawal = exclusionTexts[p.Exclusion]
	case p.Type == TypeDigital:
		d.Withdrawal = textDigitalLoss
	case p.Type == TypeService:
		d.Withdrawal = textServiceLoss
	}
	switch p.Type {
	case TypeDigital:
		d.Warranty = textDigitalWarr
	case TypeService:
		d.Warranty = textServiceWarr
	}
	if years, ok := labelYears(p.Warranty); ok && d.Physical && p.WarrantyBr != "" && p.WarrantyMod != "" {
		id := strconv.FormatInt(p.ID, 10)
		d.Label = &labelData{Nested: pathLabelPrefix + id + "-kurz.svg", Full: pathLabelPrefix + id + ".svg",
			Alt: labelAlt(years, p.WarrantyBr, p.WarrantyMod)}
	}
	var b bytes.Buffer
	err := productTmpl().Execute(&b, d)
	return template.HTML(b.String()), err
}

// ---------- Aufbau der Ansichten ----------

// view baut die Ansicht eines aktiven Produkts. detail: Produktseite (Text,
// alle Bilder, Preise je Variante, JSON-LD).
func (m *module) view(ctx context.Context, e reqEnv, p Product, detail bool) (ProductView, error) {
	pv := ProductView{ID: p.ID, Title: p.Title, Slug: p.Slug, URL: pathShop + "/" + p.Slug, Summary: p.Summary,
		Brand: p.Brand, Type: p.Type, DeliveryDays: p.DeliveryDay, MinAge: p.MinAge}
	vs, err := m.cat.variants(ctx, p.ID)
	if err != nil {
		return pv, err
	}
	for i, v := range vs {
		vv := VariantView{ID: v.ID, SKU: v.SKU, GTIN: v.GTIN, Name: v.Name, Price: v.Price,
			Available: p.Type != TypePhysical || !v.TrackStock || v.Stock > 0}
		if vv.Name == "" {
			vv.Name = p.Title
		}
		if bp, unit, ok := basePrice(v.Price, v.ContentAmount, v.ContentUnit); ok {
			vv.BasePrice = e.money(bp) + " / " + unit
		}
		if v.CompareAt != nil {
			vv.CompareAt = *v.CompareAt
			hist, err := m.cat.priceWindow(ctx, v.ID, e.now.Add(-2*lowestWindow))
			if err != nil {
				return pv, err
			}
			vv.LowestPrice30d = lowest30(hist, v.Price, e.now)
		}
		pv.Available = pv.Available || vv.Available
		if i > 0 && v.Price != vs[0].Price {
			pv.PriceFrom = true
		}
		pv.Variants = append(pv.Variants, vv)
	}
	if len(pv.Variants) > 0 {
		c := cheapest(pv.Variants)
		pv.Price, pv.BasePrice, pv.CompareAt, pv.LowestPrice30d = c.Price, c.BasePrice, c.CompareAt, c.LowestPrice30d
	}
	if ms := core.FindMediaSource(m.d.Modules); ms != nil && len(p.Media) > 0 {
		ids := p.Media
		if !detail {
			ids = ids[:1]
		}
		imgs, err := ms.MediaImages(ctx, ids)
		if err != nil {
			return pv, err
		}
		for _, id := range ids {
			if img, ok := imgs[id]; ok {
				pv.Images = append(pv.Images, img)
			}
		}
		if len(pv.Images) > 0 {
			pv.Image = &pv.Images[0]
		}
	}
	if detail && p.Body != "" {
		if bc := core.FindBlockContent(m.d.Modules); bc != nil {
			if pv.Body, err = bc.RenderBlocks(p.Body); err != nil {
				return pv, err
			}
		}
	}
	if pv.priceHTML, err = e.priceHTML(pv, detail); err != nil {
		return pv, err
	}
	if detail {
		if pv.productHTML, err = e.productHTML(p, pv.Available, pv.Variants); err != nil {
			return pv, err
		}
		pv.jsonLD, err = e.productJSONLD(pv)
	}
	return pv, err
}

// ---------- Handler ----------

func (m *module) catalogPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if m.cat == nil || m.d.Site == nil {
		http.NotFound(w, r)
		return
	}
	e, err := m.env(ctx)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	cats, err := m.cat.categories(ctx)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	v := core.PublicView{Title: titleCatalog, Path: pathShop}
	var filter []int64
	slug := r.PathValue("slug")
	views := make([]CategoryView, 0, len(cats))
	for _, c := range cats {
		cv := CategoryView{Title: c.Title, Slug: c.Slug, URL: pathCategory + c.Slug, Depth: c.Depth, Active: slug != "" && c.Slug == slug}
		if cv.Active {
			cur := cv
			v.Category, v.Title, v.Path = &cur, c.Title, cv.URL
			filter = subtree(cats, c.ID)
		}
		views = append(views, cv)
	}
	if slug != "" && v.Category == nil {
		m.d.Site.Error(w, r, http.StatusNotFound)
		return
	}
	v.Categories = views
	page := 1
	if s := r.URL.Query().Get("seite"); s != "" {
		if page, err = strconv.Atoi(s); err != nil || page < 1 {
			m.d.Site.Error(w, r, http.StatusNotFound)
			return
		}
	}
	list, total, err := m.cat.activeProducts(ctx, filter, pageSize, (page-1)*pageSize)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	pages := max(1, (total+pageSize-1)/pageSize)
	if page > pages {
		m.d.Site.Error(w, r, http.StatusNotFound)
		return
	}
	products := make([]ProductView, 0, len(list))
	for _, p := range list {
		pv, err := m.view(ctx, e, p, false)
		if err != nil {
			m.fail(w, r, err)
			return
		}
		products = append(products, pv)
	}
	v.Products = products
	data := CatalogData{Page: page, Pages: pages, Total: total}
	if page > 1 {
		data.Prev = v.Path
		if page > 2 {
			data.Prev += "?seite=" + strconv.Itoa(page-1)
		}
	}
	if page < pages {
		data.Next = v.Path + "?seite=" + strconv.Itoa(page+1)
	}
	v.Data = data
	m.d.Site.Template(w, r, http.StatusOK, themeCatalog, fallbackCatalog, v)
}

// subtree liefert id und alle Unterkategorien.
func subtree(cats []Category, id int64) []int64 {
	out := []int64{id}
	for changed := true; changed; {
		changed = false
		for _, c := range cats {
			if containsID(out, c.ParentID) && !containsID(out, c.ID) {
				out, changed = append(out, c.ID), true
			}
		}
	}
	return out
}

func containsID(ids []int64, id int64) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

func (m *module) productPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	slug := r.PathValue("slug")
	if m.cat == nil || m.d.Site == nil {
		http.NotFound(w, r)
		return
	}
	p, err := m.cat.activeProduct(ctx, slug)
	if errors.Is(err, errNotFound) {
		m.d.Site.Error(w, r, http.StatusNotFound)
		return
	}
	if err != nil {
		m.fail(w, r, err)
		return
	}
	e, err := m.env(ctx)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	pv, err := m.view(ctx, e, p, true)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	m.d.Site.Template(w, r, http.StatusOK, themeProduct, fallbackProduct, core.PublicView{
		Title: p.Title, Description: p.Summary, Path: pv.URL, Product: pv})
}

// guaranteePage zeigt den Gewährleistungshinweis der EU unverändert (R-LBL-1).
func (m *module) guaranteePage(w http.ResponseWriter, r *http.Request) {
	if m.d.Site == nil {
		http.NotFound(w, r)
		return
	}
	m.d.Site.Page(w, r, http.StatusOK, core.PublicView{Title: textGuaranteeH1, Path: core.PathGuarantee,
		Description: "Harmonisierter Hinweis der EU zur gesetzlichen Gewährleistung für Waren.", Body: guaranteeBody})
}

const guaranteeBody template.HTML = `<p>Für Waren, die in der Europäischen Union verkauft werden, gilt mindestens zwei Jahre gesetzliche Gewährleistung. Der verbindliche Hinweis der EU:</p>
<p><img src="` + pathGuaranteeSVG + `" width="595" height="842" style="display:block;width:100%;max-width:595px;height:auto" alt="Harmonisierter Hinweis der EU „Gesetzliche Gewährleistung“: Für Waren, die in der EU verkauft werden, gilt mindestens zwei Jahre gesetzliche Gewährleistung; in einigen Ländern länger, für gebrauchte Waren kann ein kürzerer Zeitraum von mindestens einem Jahr gelten. Verkäufer haften für Vertragswidrigkeiten, die bei der Lieferung bestanden und innerhalb dieses Zeitraums erkennbar werden, und müssen kostenlose Nachbesserung oder Ersatzlieferung, in bestimmten Fällen Preisminderung oder Erstattung anbieten. Weitere Informationen: europa.eu/youreurope/garantien."></p>
<p>Weitere Informationen zu Ihren Rechten: <a href="` + urlGuaranteeInfo + `" rel="noopener">europa.eu/youreurope/garantien</a></p>`

// labelSVG liefert das ausgefüllte Garantielabel eines aktiven Produkts:
// /shop/garantielabel/<id>.svg (voll) bzw. <id>-kurz.svg (verschachtelt).
func (m *module) labelSVG(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	name, ok := strings.CutSuffix(file, ".svg")
	nested := false
	if n, cut := strings.CutSuffix(name, "-kurz"); cut {
		name, nested = n, true
	}
	id, err := strconv.ParseInt(name, 10, 64)
	if !ok || err != nil || id <= 0 || m.cat == nil {
		http.NotFound(w, r)
		return
	}
	p, err := m.cat.product(r.Context(), id)
	years, hasLabel := labelYears(p.Warranty)
	if errors.Is(err, errNotFound) || err == nil && (p.Status != StatusActive || p.Type != TypePhysical || !hasLabel) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		slog.Error("shop: Garantielabel", "err", err)
		http.Error(w, "Interner Fehler", http.StatusInternalServerError)
		return
	}
	out, err := labelBytes(p, years, nested)
	if err != nil {
		slog.Error("shop: Garantielabel", "err", err)
		http.Error(w, "Interner Fehler", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Security-Policy", svgCSP)
	core.ServeGenerated(w, r, "image/svg+xml", out)
}

// labelBytes füllt die Vorlage (voll oder verschachtelt) für p aus.
func labelBytes(p Product, years string, nested bool) ([]byte, error) {
	if nested {
		tpl, _ := publicAssets.ReadFile("assets/eu-label/garantielabel-kurz.svg")
		return fillNested(tpl, years, interFont())
	}
	tpl, _ := publicAssets.ReadFile("assets/eu-label/garantielabel.svg")
	return fillLabel(tpl, years, p.WarrantyBr, p.WarrantyMod, interFont())
}

// svgCSP: SVG-Dateien direkt aufgerufen – keine Skripte, nur eigene Styles und
// eingebettete Schrift.
const svgCSP = "default-src 'none'; style-src 'unsafe-inline'; font-src data:; sandbox"

// publicStatic liefert die öffentlichen Dateien des Shops (Stylesheet der
// Rückfall-Templates, EU-Gewährleistungshinweis).
func (m *module) publicStatic(w http.ResponseWriter, r *http.Request) {
	types := map[string]string{"public.css": "text/css; charset=utf-8", "eu-label/gewaehrleistung-de.svg": "image/svg+xml"}
	file := r.PathValue("file")
	ct, ok := types[file]
	if !ok {
		http.NotFound(w, r)
		return
	}
	b, err := fs.ReadFile(publicAssets, path.Join("assets", file))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if strings.HasSuffix(file, ".svg") {
		w.Header().Set("Content-Security-Policy", svgCSP)
	}
	core.ServeGenerated(w, r, ct, b)
}

func (m *module) fail(w http.ResponseWriter, r *http.Request, err error) {
	slog.Error("shop: öffentliche Seite", "path", r.URL.Path, "err", err)
	if m.d.Site != nil {
		m.d.Site.Error(w, r, http.StatusInternalServerError)
		return
	}
	http.Error(w, "Interner Fehler", http.StatusInternalServerError)
}

// Rückfall-Templates (wenn das aktive Theme keine Shop-Templates liefert).
var fallbackCatalog, fallbackProduct = mustRead("public/catalog.html"), mustRead("public/product.html")

func mustRead(name string) string {
	b, err := publicTmpl.ReadFile(name)
	if err != nil {
		panic(err)
	}
	return string(b)
}
