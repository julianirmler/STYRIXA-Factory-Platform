package shop

import (
	"bytes"
	"context"
	"database/sql"
	"embed"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Warenkorb und Kasse (Session 5.5, FAGG § 8): R-BST-1…9, R-INF-8.
//
//	GET  /shop/warenkorb          Warenkorb (Theme shop/cart.html, Pflicht-Hook stx:cart)
//	POST /shop/warenkorb          Artikel hinzufügen (Produktseite)
//	POST /shop/warenkorb/aendern  Menge ändern, entfernen
//	GET  /shop/kasse              Schritt 1: Adressen, Versand, Zahlung
//	POST /shop/kasse              Schritt 2: Übersicht, Zustimmungen, Button
//	POST /shop/kasse/aendern      zurück zu Schritt 1 mit den Eingaben
//	POST /shop/kasse/bestellen    Bestellung anlegen, Zahlung starten
//	GET  /shop/danke/{token}      Danke-Seite („Zahlung wird geprüft“ bzw. Bankdaten)
//
// Kasse und Übersicht sind bewusst nicht theme-überschreibbar: Gesetzestexte,
// Checkboxen und Button gibt nur das Modul aus; das Theme liefert das Layout.

const (
	pathCart       = "/shop/warenkorb"
	pathCartUpdate = "/shop/warenkorb/aendern"
	pathCheckout   = "/shop/kasse"
	pathThanks     = "/shop/danke/"
	themeCart      = "shop/cart.html"
	titleCart      = "Warenkorb"
	titleCheckout  = "Kasse"
)

//go:embed public/checkout.html
var checkoutFS embed.FS

var checkoutTmpl = sync.OnceValue(func() *template.Template {
	return template.Must(template.New("checkout").Funcs(template.FuncMap{
		"countryName": core.CountryName,
		"addr": func(prefix, section string, a address, countries []core.Country, required bool, bad string) addrForm {
			return addrForm{Prefix: prefix, Section: section, A: a, Countries: countries, Required: required, Bad: bad}
		},
		// invalid: Attribute für ein Feld mit Fehler (R-BAR-1).
		"invalid": func(bad, field string) template.HTMLAttr {
			if bad != "" && bad == field {
				return ` aria-invalid="true" aria-describedby="checkout-error"`
			}
			return ""
		},
	}).ParseFS(checkoutFS, "public/checkout.html"))
})

var fallbackCart = mustRead("public/cart.html")

// addrForm sind die Daten des Adressblocks in Schritt 1.
type addrForm struct {
	Prefix, Section string
	A               address
	Countries       []core.Country
	Required        bool
	Bad             string // Feld mit Fehler (mit Präfix)
}

func (m *module) mountCheckout(mux *http.ServeMux) {
	mux.HandleFunc("GET /shop/warenkorb", m.cartPage)
	mux.Handle("POST /shop/warenkorb", core.PublicPOST(m.cartAdd))
	mux.Handle("POST /shop/warenkorb/aendern", core.PublicPOST(m.cartUpdate))
	mux.HandleFunc("GET /shop/kasse", m.checkoutStart)
	mux.Handle("POST /shop/kasse", core.PublicPOST(m.checkoutReview))
	mux.Handle("POST /shop/kasse/aendern", core.PublicPOST(m.checkoutEdit))
	mux.Handle("POST /shop/kasse/bestellen", core.PublicPOST(m.checkoutOrder))
	mux.HandleFunc("GET /shop/danke/{token}", m.thanksPage)
}

// PublicCSP implementiert core.PublicCSP: Nach „zahlungspflichtig bestellen“
// leitet der Shop zu Stripe Checkout weiter – Browser prüfen form-action auch
// für Weiterleitungen.
func (m *module) PublicCSP(ctx context.Context) (core.CSPSources, error) {
	if m.d.Settings == nil {
		return core.CSPSources{}, nil
	}
	st, err := stripeFromSettings(ctx, m.d.Settings)
	if err != nil && !isStripeConfigErr(err) {
		return core.CSPSources{}, err
	}
	if st == nil {
		return core.CSPSources{}, nil
	}
	return core.CSPSources{Form: []string{"https://checkout.stripe.com"}}, nil
}

// ---------- Warenkorb ----------

// CartView ist .Cart in shop/cart.html.
type CartView struct {
	Items       []CartItemView
	Subtotal    Cents  // Summe der Artikel (brutto, inkl. USt.)
	Count       int64  // Anzahl Artikel
	Notice      string // z. B. „Ein Artikel ist nicht mehr erhältlich …“
	UpdateURL   string // Formularziel für Mengen (Felder qty_<VariantID>, remove = VariantID, csrf)
	CheckoutURL string

	stx template.HTML
}

// StxCart liefert Liefergebiete, Zahlungsarten und den Weg zur Kasse (Hook stx:cart, R-BST-1).
func (c CartView) StxCart() template.HTML { return c.stx }

// Empty meldet einen leeren Warenkorb.
func (c CartView) Empty() bool { return len(c.Items) == 0 }

// CartItemView ist eine Position im Warenkorb.
type CartItemView struct {
	VariantID   int64
	Title       string // Produktname
	VariantName string // "" = keine eigene Variante
	URL         string // Produktseite
	Qty         int64
	MaxQty      int64
	Price       Cents // Einzelpreis brutto
	LineTotal   Cents
	Type        string // physical | digital | service
}

// infoData sind die Angaben „zu Beginn des Bestellvorgangs“ (R-BST-1).
type infoData struct {
	Methods     []methodInfo
	Countries   string
	Payments    []PaymentOption
	ShipURL     string
	CheckoutURL string // "" = kein Button
	NoFees      string
}

type methodInfo struct{ Name, Price, Free, Countries string }

func (m *module) info(ctx context.Context, e reqEnv, opts checkoutOptions) infoData {
	d := infoData{Payments: opts.Payments, ShipURL: e.shippingURL, NoFees: textNoPaymentFees, Countries: countryList(opts.ShipTo)}
	for _, s := range opts.Methods {
		mi := methodInfo{Name: s.Name, Price: e.money(s.Price), Countries: countryList(s.Countries)}
		if s.Price == 0 {
			mi.Price = "kostenlos"
		}
		if s.FreeFrom != nil && s.Price > 0 {
			mi.Free = e.money(*s.FreeFrom)
		}
		d.Methods = append(d.Methods, mi)
	}
	return d
}

func execHTML(name string, data any) (template.HTML, error) {
	var b bytes.Buffer
	err := checkoutTmpl().ExecuteTemplate(&b, name, data)
	return template.HTML(b.String()), err
}

func (m *module) cartView(ctx context.Context, e reqEnv, items []cartItem) (CartView, []cartItem, error) {
	v := CartView{UpdateURL: pathCartUpdate, CheckoutURL: pathCheckout}
	lines, dropped, err := m.cartLines(ctx, items)
	if err != nil {
		return v, nil, err
	}
	var kept []cartItem
	for _, l := range lines {
		it := CartItemView{VariantID: l.Variant.ID, Title: l.Product.Title, URL: pathShop + "/" + l.Product.Slug,
			Qty: l.Qty, MaxQty: cartMaxQty, Price: l.Variant.Price, LineTotal: l.LineTotal, Type: l.Product.Type}
		if l.Variant.Name != l.Product.Title {
			it.VariantName = l.Variant.Name
		}
		v.Items = append(v.Items, it)
		v.Subtotal += l.LineTotal
		v.Count += l.Qty
		kept = append(kept, cartItem{VariantID: l.Variant.ID, Qty: l.Qty})
	}
	if dropped {
		v.Notice = "Ein Artikel ist nicht mehr erhältlich und wurde aus dem Warenkorb entfernt."
	}
	opts, err := m.checkoutOptions(ctx)
	if err != nil {
		return v, nil, err
	}
	d := m.info(ctx, e, opts)
	if !v.Empty() {
		d.CheckoutURL = pathCheckout
	}
	v.stx, err = execHTML("info", d)
	return v, kept, err
}

func (m *module) cartPage(w http.ResponseWriter, r *http.Request) {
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
	items := readCart(r)
	cv, kept, err := m.cartView(ctx, e, items)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	if len(kept) != len(items) {
		writeCart(w, r, kept)
	}
	v := core.PublicView{Title: titleCart, Path: pathCart, NoIndex: true, NoStore: true, Cart: cv}
	if !cv.Empty() {
		v.CSRF = core.PublicCSRF(w, r) // Cookie erst, wenn ein Formular es braucht
	}
	m.d.Site.Template(w, r, http.StatusOK, themeCart, fallbackCart, v)
}

// cartAdd legt eine Variante in den Warenkorb (Formular der Produktseite).
func (m *module) cartAdd(w http.ResponseWriter, r *http.Request) {
	if m.cat == nil {
		http.NotFound(w, r)
		return
	}
	id, err := strconv.ParseInt(r.PostFormValue("variant"), 10, 64)
	qty, err2 := strconv.ParseInt(r.PostFormValue("qty"), 10, 64)
	if r.PostFormValue("qty") == "" {
		qty, err2 = 1, nil
	}
	if err != nil || err2 != nil || id < 1 || qty < 1 || qty > cartMaxQty {
		http.Error(w, "Ungültige Angabe.", http.StatusBadRequest)
		return
	}
	lines, _, err := m.cartLines(r.Context(), []cartItem{{VariantID: id, Qty: 1}})
	if err != nil {
		m.fail(w, r, err)
		return
	}
	if len(lines) == 0 {
		http.Error(w, "Dieser Artikel ist nicht erhältlich.", http.StatusNotFound)
		return
	}
	writeCart(w, r, addToCart(readCart(r), id, qty))
	http.Redirect(w, r, pathCart, http.StatusSeeOther)
}

// cartUpdate ändert Mengen (qty_<id>) oder entfernt eine Position (remove).
func (m *module) cartUpdate(w http.ResponseWriter, r *http.Request) {
	if !core.CheckPublicCSRF(r) {
		http.Error(w, "Sicherheitsprüfung fehlgeschlagen. Bitte die Seite neu laden.", http.StatusForbidden)
		return
	}
	remove, _ := strconv.ParseInt(r.PostFormValue("remove"), 10, 64)
	var out []cartItem
	for _, it := range readCart(r) {
		if it.VariantID == remove {
			continue
		}
		if s := r.PostFormValue("qty_" + strconv.FormatInt(it.VariantID, 10)); s != "" {
			q, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
			if err != nil || q < 0 {
				continue
			}
			if q == 0 {
				continue
			}
			it.Qty = min(q, cartMaxQty)
		}
		out = append(out, it)
	}
	writeCart(w, r, out)
	http.Redirect(w, r, pathCart, http.StatusSeeOther)
}

// ---------- Kasse ----------

// step1Data ist Schritt 1 (Adressen, Versand, Zahlung).
type step1Data struct {
	CSRF        string
	Error       string
	Bad         string // Feld mit Fehler (aria-invalid, Fokus)
	Info        template.HTML
	In          checkoutInput
	EU          []core.Country
	DeliverTo   []core.Country
	Methods     []methodInfoSel
	Payments    []PaymentOption
	HasPhysical bool
}

type methodInfoSel struct {
	ID       int64
	Label    string
	Selected bool
}

// reviewData ist Schritt 2 (Übersicht vor dem Button).
type reviewData struct {
	CSRF          string
	Error         string
	Hidden        []hiddenField
	Total         string // Gesamtbetrag in Cent (Abgleich beim Bestellen)
	Consents      []consentView
	ServiceLater  string
	Q             quote
	Rows          []summaryRow
	Subtotal      string
	Shipping      string
	ShipName      string
	TotalText     string
	Taxes         []string // „20 % USt.: € 5,31“
	SmallBusiness string   // Kleinunternehmer-Hinweis statt USt.
	Payment       string
	Delivery      address
	Billing       address
	Email         string
	WithdrawalURL string
	FormURL       string
	PrivacyURL    string
	GuaranteeURL  string
	Button        string
}

type hiddenField struct{ Name, Value string }

type consentView struct {
	consent
	Checked bool // nur, was der Kunde selbst angekreuzt hatte (nach einer Fehlermeldung)
}

type summaryRow struct {
	Name, Kind, Delivery string
	Qty                  int64
	Price, Total         string
	Label                *labelData
}

func (m *module) checkoutStart(w http.ResponseWriter, r *http.Request) {
	if m.checkoutLocked(w, r) {
		return
	}
	m.renderStep1(w, r, http.StatusOK, checkoutInput{}, "", "")
}

// checkoutEdit: „Ändern“ in der Übersicht – Schritt 1 mit den Eingaben.
func (m *module) checkoutEdit(w http.ResponseWriter, r *http.Request) {
	if m.checkoutLocked(w, r) {
		return
	}
	if !core.CheckPublicCSRF(r) {
		http.Error(w, "Sicherheitsprüfung fehlgeschlagen. Bitte die Seite neu laden.", http.StatusForbidden)
		return
	}
	m.renderStep1(w, r, http.StatusOK, parseCheckoutInput(r.PostForm), "", "")
}

func (m *module) renderStep1(w http.ResponseWriter, r *http.Request, status int, in checkoutInput, msg, bad string) {
	ctx := r.Context()
	if m.cat == nil || m.d.Site == nil {
		http.NotFound(w, r)
		return
	}
	items := readCart(r)
	lines, _, err := m.cartLines(ctx, items)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	if len(lines) == 0 {
		http.Redirect(w, r, pathCart, http.StatusSeeOther)
		return
	}
	e, err := m.env(ctx)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	opts, err := m.checkoutOptions(ctx)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	d := step1Data{CSRF: core.PublicCSRF(w, r), Error: msg, Bad: bad, In: in, EU: opts.EU, DeliverTo: opts.DeliverTo, Payments: opts.Payments}
	for _, l := range lines {
		d.HasPhysical = d.HasPhysical || l.Product.Type == TypePhysical
	}
	for _, s := range opts.Methods {
		label := s.Name + " – " + e.money(s.Price)
		if s.Price == 0 {
			label = s.Name + " – kostenlos"
		} else if s.FreeFrom != nil {
			label += " (versandkostenfrei ab " + e.money(*s.FreeFrom) + ")"
		}
		label += " – nach " + countryList(s.Countries)
		if s.AdultOnly {
			label += " – " + textAdultOnly
		}
		d.Methods = append(d.Methods, methodInfoSel{ID: s.ID, Label: label, Selected: s.ID == in.ShipMethod})
	}
	if d.Info, err = execHTML("info", m.info(ctx, e, opts)); err != nil {
		m.fail(w, r, err)
		return
	}
	m.page(w, r, status, "step1", d)
}

func (m *module) page(w http.ResponseWriter, r *http.Request, status int, name string, data any) {
	body, err := execHTML(name, data)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	m.d.Site.Page(w, r, status, core.PublicView{Title: titleCheckout, Path: pathCheckout, NoIndex: true, NoStore: true, Body: body})
}

// quoteFromRequest prüft Bereitschaft und Sicherheit und rechnet die Bestellung.
// ok = false: Antwort ist geschrieben.
func (m *module) quoteFromRequest(w http.ResponseWriter, r *http.Request) (quote, bool) {
	if m.checkoutLocked(w, r) {
		return quote{}, false
	}
	if !core.CheckPublicCSRF(r) {
		http.Error(w, "Sicherheitsprüfung fehlgeschlagen. Bitte die Seite neu laden.", http.StatusForbidden)
		return quote{}, false
	}
	if m.cat == nil || m.d.Site == nil {
		http.NotFound(w, r)
		return quote{}, false
	}
	in := parseCheckoutInput(r.PostForm)
	q, err := m.buildQuote(r.Context(), readCart(r), in, time.Now())
	switch msg := userMsg(err); {
	case errors.Is(err, errCartEmpty):
		http.Redirect(w, r, pathCart, http.StatusSeeOther)
		return q, false
	case msg != "":
		m.renderStep1(w, r, http.StatusBadRequest, in, msg, errField(err))
		return q, false
	case err != nil:
		m.fail(w, r, err)
		return q, false
	}
	return q, true
}

func (m *module) checkoutReview(w http.ResponseWriter, r *http.Request) {
	q, ok := m.quoteFromRequest(w, r)
	if !ok {
		return
	}
	m.renderReview(w, r, http.StatusOK, q, "", nil)
}

func (m *module) renderReview(w http.ResponseWriter, r *http.Request, status int, q quote, msg string, ticked url.Values) {
	ctx := r.Context()
	e, err := m.env(ctx)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	links := map[core.LegalKind]string{}
	if lp := core.FindLegalPages(m.d.Modules); lp != nil {
		for _, k := range []core.LegalKind{core.LegalTerms, core.LegalWithdrawal, core.LegalWithdrawalForm, core.LegalPrivacy} {
			t, ok, err := lp.LegalPage(ctx, k)
			if err != nil {
				m.fail(w, r, err)
				return
			}
			if ok && t.RevisionID != 0 {
				links[k] = t.Path
			}
		}
	}
	d := reviewData{CSRF: core.PublicCSRF(w, r), Error: msg, Q: q, Total: strconv.FormatInt(int64(q.Totals.Total), 10),
		Subtotal: e.money(q.Totals.Subtotal), TotalText: e.money(q.Totals.Total), Payment: q.Payment.Label,
		Billing: q.Input.Billing, Email: q.Input.Email, WithdrawalURL: links[core.LegalWithdrawal],
		FormURL: links[core.LegalWithdrawalForm], PrivacyURL: links[core.LegalPrivacy], Button: TextOrderButton}
	for k, vs := range q.Input.values() {
		d.Hidden = append(d.Hidden, hiddenField{k, vs[0]})
	}
	sortHidden(d.Hidden)
	for _, c := range q.consents(links[core.LegalTerms]) {
		d.Consents = append(d.Consents, consentView{consent: c, Checked: ticked.Get("consent_"+c.Kind) == "1"})
	}
	if q.HasService {
		d.ServiceLater = textServiceLater
	}
	if q.HasPhysical {
		d.Delivery = q.Input.DeliveryAddress()
		d.ShipName = q.Ship.Name
		d.Shipping = e.money(q.Totals.Shipping)
		if q.Totals.Shipping == 0 {
			d.Shipping = "kostenlos"
		}
		d.GuaranteeURL = core.PathGuarantee
	}
	for _, l := range q.Lines {
		row := summaryRow{Name: l.Name(), Qty: l.Qty, Price: e.money(l.Variant.Price), Total: e.money(l.LineTotal)}
		switch l.Product.Type {
		case TypePhysical:
			row.Kind = "Ware"
			row.Delivery = "Lieferzeit: " + strconv.Itoa(l.Product.DeliveryDay) + " Tage"
			if l.Product.DeliveryDay == 1 {
				row.Delivery = "Lieferzeit: 1 Tag"
			}
			if years, ok := labelYears(l.Product.Warranty); ok && l.Product.WarrantyBr != "" && l.Product.WarrantyMod != "" {
				id := strconv.FormatInt(l.Product.ID, 10)
				row.Label = &labelData{Nested: pathLabelPrefix + id + "-kurz.svg", Full: pathLabelPrefix + id + ".svg",
					Alt: labelAlt(years, l.Product.WarrantyBr, l.Product.WarrantyMod)}
			}
		case TypeDigital:
			row.Kind, row.Delivery = "Download", "Bereitstellung nach Zahlungseingang"
		case TypeService:
			row.Kind = "Dienstleistung"
		}
		if l.Product.Exclusion != "" {
			row.Delivery = strings.TrimSpace(row.Delivery + " " + exclusionTexts[l.Product.Exclusion])
		}
		d.Rows = append(d.Rows, row)
	}
	if q.Rule.SmallBusiness {
		d.SmallBusiness = TextSmallBusiness
	} else {
		for _, t := range q.Totals.Rates {
			if t.Tax == 0 && t.RateBP == 0 {
				continue
			}
			label := rateText(t.RateBP) + " % USt."
			if t.Country != q.Rule.ShopCountry {
				label += " (" + core.CountryName(t.Country) + ")"
			}
			d.Taxes = append(d.Taxes, label+": "+e.money(t.Tax))
		}
	}
	m.page(w, r, status, "review", d)
}

func sortHidden(h []hiddenField) {
	for i := 1; i < len(h); i++ {
		for j := i; j > 0 && h[j].Name < h[j-1].Name; j-- {
			h[j], h[j-1] = h[j-1], h[j]
		}
	}
}

// checkoutOrder legt nach „zahlungspflichtig bestellen“ die Bestellung an.
func (m *module) checkoutOrder(w http.ResponseWriter, r *http.Request) {
	q, ok := m.quoteFromRequest(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	// Der Kunde bestellt genau zu dem Preis, den er gesehen hat.
	if r.PostFormValue("total") != strconv.FormatInt(int64(q.Totals.Total), 10) {
		m.renderReview(w, r, http.StatusConflict, q, "Preise oder Versandkosten haben sich geändert. Bitte die Bestellung noch einmal prüfen.", r.PostForm)
		return
	}
	given, early, err := checkConsents(q.consents(""), r.PostForm)
	if msg := userMsg(err); msg != "" {
		m.renderReview(w, r, http.StatusBadRequest, q, msg, r.PostForm)
		return
	}
	now := time.Now()
	o, err := m.createOrder(ctx, q, given, early, now)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	thanks := pathThanks + o.Token
	if q.Payment.ID == "stripe" {
		p, ok := m.provider(ctx, "stripe")
		e, err := m.env(ctx)
		if !ok || err != nil {
			m.cancelOrder(ctx, o.ID, "Zahlung konnte nicht gestartet werden")
			m.fail(w, r, errors.Join(errors.New("shop: Stripe nicht verfügbar"), err))
			return
		}
		base := requestBase(e.siteURL, r)
		redirect, ref, err := p.Start(ctx, OrderRef{Number: o.Number, Total: q.Totals.Total, Currency: "EUR", Email: q.Input.Email,
			Locale: "de", SuccessURL: base + thanks, CancelURL: base + pathCart})
		if err != nil {
			slog.Error("shop: Zahlung starten", "order", o.Number, "err", err)
			m.cancelOrder(ctx, o.ID, "Zahlung konnte nicht gestartet werden")
			m.renderReview(w, r, http.StatusBadGateway, q, "Die Online-Zahlung ist gerade nicht erreichbar. Ihre Bestellung wurde nicht ausgeführt – bitte später erneut versuchen oder eine andere Zahlungsart wählen.", r.PostForm)
			return
		}
		if _, err := m.d.DB.ExecContext(ctx, `UPDATE shop_orders SET payment_ref = ? WHERE id = ?`, ref, o.ID); err != nil {
			m.fail(w, r, err)
			return
		}
		writeCart(w, r, nil)
		http.Redirect(w, r, redirect, http.StatusSeeOther)
		return
	}
	writeCart(w, r, nil)
	m.kickMail(r) // Vorkasse: Bestätigung sofort, gesendet nach der Antwort
	http.Redirect(w, r, thanks, http.StatusSeeOther)
}

// cancelOrder storniert eine eben angelegte Bestellung, deren Zahlung nicht
// starten konnte.
func (m *module) cancelOrder(ctx context.Context, id int64, note string) {
	if _, err := m.d.DB.ExecContext(ctx, `UPDATE shop_orders SET status = 'cancelled', updated_at = datetime('now') WHERE id = ? AND status = 'pending'`, id); err != nil {
		slog.Error("shop: Bestellung stornieren", "err", err)
		return
	}
	_, _ = m.d.DB.ExecContext(ctx, `INSERT INTO shop_order_events (order_id, kind, data) VALUES (?, 'status_change', ?)`, id, "storniert: "+note)
}

// ---------- Danke-Seite ----------

type thanksData struct {
	Number    string
	Total     string
	Provider  string
	Paid      bool
	Cancelled bool
	Bank      *Prepayment
}

func (m *module) thanksPage(w http.ResponseWriter, r *http.Request) {
	tok := r.PathValue("token")
	if m.d.DB == nil || m.d.Site == nil || !validHexToken(tok) {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	var d thanksData
	var total int64
	var status, payStatus string
	err := m.d.DB.QueryRowContext(ctx, `SELECT number, total_cents, payment_provider, status, payment_status FROM shop_orders WHERE public_token = ?`, tok).
		Scan(&d.Number, &total, &d.Provider, &status, &payStatus)
	if errors.Is(err, sql.ErrNoRows) {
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
	d.Total, d.Paid, d.Cancelled = e.money(Cents(total)), payStatus == PayPaid, status == "cancelled"
	if d.Provider == "prepayment" && !d.Paid {
		pp, err := loadPrepayment(ctx, m.d.Settings)
		if err != nil {
			m.fail(w, r, err)
			return
		}
		d.Bank = &pp
	}
	body, err := execHTML("thanks", d)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	m.d.Site.Page(w, r, http.StatusOK, core.PublicView{Title: "Vielen Dank für Ihre Bestellung", Path: pathThanks + tok,
		NoIndex: true, NoStore: true, Body: body})
}

func validHexToken(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
