package shop

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Kasse, Teil 1: Eingaben prüfen und die Bestellung durchrechnen (Session 5.5).
// buildQuote liest Preise, Steuersätze, Versandarten und Zahlungsarten bei
// jedem Schritt neu – die Übersicht vor dem Button und die gespeicherte
// Bestellung entstehen aus derselben Rechnung.

// Feste Gesetzestexte (Konstanten, nicht theme- oder übersetzungsfähig).
const (
	// TextOrderButton ist die Beschriftung des Bestellbuttons (§ 8 Abs. 2 FAGG, R-BST-3).
	TextOrderButton = "zahlungspflichtig bestellen"

	textConsentTermsBefore = "Ich habe die "
	textConsentTermsLink   = "Allgemeinen Geschäftsbedingungen"
	textConsentTermsAfter  = " gelesen und akzeptiere sie."
	textDigitalStart       = "Ich stimme ausdrücklich zu, dass Sie vor Ablauf der Widerrufsfrist mit der Bereitstellung der digitalen Inhalte (Downloads) beginnen."
	textDigitalLossAck     = "Mir ist bekannt, dass ich durch diese Zustimmung mit Beginn der Bereitstellung mein Widerrufsrecht verliere."
	textServiceStart       = "Ich verlange ausdrücklich, dass Sie vor Ablauf der Widerrufsfrist mit der Dienstleistung beginnen."
	textServiceAck         = "Mir ist bekannt, dass ich bei einem Widerruf einen anteiligen Betrag für die bis dahin erbrachten Leistungen zahle und mein Widerrufsrecht erlischt, sobald die Dienstleistung vollständig erbracht ist."
	textServiceLater       = "Ohne diese beiden Erklärungen beginnen wir mit der Dienstleistung erst nach Ablauf der Widerrufsfrist."
	textAgeConfirm         = "Ich bestätige, dass ich mindestens %d Jahre alt bin."
	textNoPaymentFees      = "Für keine Zahlungsart fallen zusätzliche Gebühren an."
)

// Arten von Zustimmungen (shop_order_consents.kind).
const (
	consentTerms        = "terms"
	consentDigitalStart = "digital_start"
	consentDigitalLoss  = "digital_loss"
	consentServiceStart = "service_start"
	consentServiceAck   = "service_ack"
	consentAge          = "age"
)

// address ist eine Rechnungs- oder Lieferadresse.
type address struct {
	Name    string `json:"name"`
	Company string `json:"company,omitempty"`
	Street  string `json:"street"`
	Zip     string `json:"zip"`
	City    string `json:"city"`
	Country string `json:"country"`
}

// checkoutInput sind die Eingaben aus Schritt 1. In Schritt 2 stehen sie als
// versteckte Felder im Formular (keine Sitzung auf dem Server, CGI-tauglich).
type checkoutInput struct {
	Email       string
	Billing     address
	OwnShipping bool // abweichende Lieferadresse
	Shipping    address
	ShipMethod  int64
	Payment     string
}

func readAddress(f url.Values, prefix string) address {
	g := func(k string) string { return strings.TrimSpace(f.Get(prefix + k)) }
	return address{Name: g("name"), Company: g("company"), Street: g("street"), Zip: g("zip"), City: g("city"),
		Country: strings.ToUpper(g("country"))}
}

func parseCheckoutInput(f url.Values) checkoutInput {
	in := checkoutInput{Email: strings.TrimSpace(f.Get("email")), Billing: readAddress(f, "b_"),
		OwnShipping: f.Get("own_shipping") == "1", Shipping: readAddress(f, "s_"), Payment: f.Get("payment")}
	in.ShipMethod, _ = strconv.ParseInt(f.Get("ship_method"), 10, 64)
	return in
}

func (a address) put(f url.Values, prefix string) {
	f.Set(prefix+"name", a.Name)
	f.Set(prefix+"company", a.Company)
	f.Set(prefix+"street", a.Street)
	f.Set(prefix+"zip", a.Zip)
	f.Set(prefix+"city", a.City)
	f.Set(prefix+"country", a.Country)
}

// values liefert die Eingaben als Formularfelder (versteckte Felder in Schritt 2).
func (in checkoutInput) values() url.Values {
	f := url.Values{}
	f.Set("email", in.Email)
	in.Billing.put(f, "b_")
	if in.OwnShipping {
		f.Set("own_shipping", "1")
		in.Shipping.put(f, "s_")
	}
	if in.ShipMethod > 0 {
		f.Set("ship_method", strconv.FormatInt(in.ShipMethod, 10))
	}
	f.Set("payment", in.Payment)
	return f
}

// DeliveryAddress ist die Adresse, an die geliefert wird.
func (in checkoutInput) DeliveryAddress() address {
	if in.OwnShipping {
		return in.Shipping
	}
	return in.Billing
}

var zipRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 -]{1,9}$`)

func (a address) check(what, prefix string) error {
	field := func(v, name, label string, max int, required bool) error {
		if required && v == "" {
			return fieldErrf(prefix+name, "Bitte %s der %s angeben.", label, what)
		}
		if utf8.RuneCountInString(v) > max || strings.ContainsAny(v, "\r\n\t<>") {
			return fieldErrf(prefix+name, "%s der %s ist zu lang oder enthält ungültige Zeichen.", label, what)
		}
		return nil
	}
	if err := field(a.Name, "name", "den Namen", 100, true); err != nil {
		return err
	}
	if err := field(a.Company, "company", "die Firma", 100, false); err != nil {
		return err
	}
	if err := field(a.Street, "street", "Straße und Hausnummer", 100, true); err != nil {
		return err
	}
	if !zipRE.MatchString(a.Zip) {
		return fieldErrf(prefix+"zip", "Bitte eine gültige Postleitzahl der %s angeben.", what)
	}
	return field(a.City, "city", "den Ort", 60, true)
}

// fieldError ist ein Eingabefehler, der zu einem Formularfeld gehört: Das Feld
// bekommt aria-invalid und verweist per aria-describedby auf die Meldung (R-BAR-1).
type fieldError struct{ field, msg string }

func (e fieldError) Error() string       { return e.msg }
func (e fieldError) UserMessage() string { return e.msg }

func fieldErrf(field, format string, a ...any) error {
	return fieldError{field: field, msg: fmt.Sprintf(format, a...)}
}

// errField liefert das Feld eines Eingabefehlers ("" = keines).
func errField(err error) string {
	var fe fieldError
	if errors.As(err, &fe) {
		return fe.field
	}
	return ""
}

// quoteLine ist eine durchgerechnete Position.
type quoteLine struct {
	Product   Product
	Variant   Variant
	Qty       int64
	Key       TaxKey
	LineTotal Cents
}

// Name: Produktname mit Variante.
func (l quoteLine) Name() string {
	if l.Variant.Name != "" && l.Variant.Name != l.Product.Title {
		return l.Product.Title + " – " + l.Variant.Name
	}
	return l.Product.Title
}

// withdrawable: Position, für die eine Zustimmung nach § 18 Abs. 1 Z 1/11 FAGG
// nötig ist (kein Ausschlussgrund nach § 18 hinterlegt).
func (l quoteLine) withdrawable() bool { return l.Product.Exclusion == "" }

// quote ist eine durchgerechnete Bestellung.
type quote struct {
	Input       checkoutInput
	Lines       []quoteLine
	Totals      Totals
	Ship        *ShippingMethod
	Payment     PaymentOption
	Rule        TaxRule
	HasPhysical bool
	HasDigital  bool // Download ohne Ausschlussgrund → R-BST-6
	HasService  bool // Dienstleistung mit Widerrufsrecht → R-BST-7
	MinAge      int
}

// checkoutOptions sind die Wahlmöglichkeiten der Kasse (R-BST-1).
type checkoutOptions struct {
	Methods   []ShippingMethod // aktive Versandarten
	Payments  []PaymentOption
	ShipTo    []string // Lieferländer (Vereinigung aller aktiven Versandarten)
	EU        []core.Country
	DeliverTo []core.Country // ShipTo als Länder mit Namen
}

func (m *module) checkoutOptions(ctx context.Context) (checkoutOptions, error) {
	var o checkoutOptions
	var err error
	if o.Methods, err = shippingMethods(ctx, m.d.DB, true); err != nil {
		return o, err
	}
	if o.Payments, err = m.paymentOptions(ctx); err != nil {
		return o, err
	}
	seen := map[string]bool{}
	for _, s := range o.Methods {
		for _, c := range s.Countries {
			if isEU(c) {
				seen[c] = true
			}
		}
	}
	for _, c := range core.Countries {
		if isEU(c.Code) {
			o.EU = append(o.EU, c)
			if seen[c.Code] {
				o.ShipTo = append(o.ShipTo, c.Code)
				o.DeliverTo = append(o.DeliverTo, c)
			}
		}
	}
	return o, nil
}

// errCartEmpty: kein bestellbarer Artikel im Warenkorb.
var errCartEmpty = errors.New("shop: Warenkorb leer")

// cartLines liest die Positionen des Warenkorbs aus dem Katalog. Inaktive oder
// gelöschte Artikel fallen heraus (dropped = true).
func (m *module) cartLines(ctx context.Context, items []cartItem) (lines []quoteLine, dropped bool, err error) {
	for _, it := range items {
		v, err := m.cat.variant(ctx, it.VariantID)
		if errors.Is(err, errNotFound) {
			dropped = true
			continue
		}
		if err != nil {
			return nil, false, err
		}
		p, err := m.cat.product(ctx, v.ProductID)
		if errors.Is(err, errNotFound) || err == nil && p.Status != StatusActive {
			dropped = true
			continue
		}
		if err != nil {
			return nil, false, err
		}
		lines = append(lines, quoteLine{Product: p, Variant: v, Qty: it.Qty, LineTotal: v.Price * Cents(it.Qty)})
	}
	return lines, dropped, nil
}

// buildQuote prüft die Eingaben und rechnet die Bestellung durch. Fehler für
// den Kunden sind inputError (userMsg).
func (m *module) buildQuote(ctx context.Context, items []cartItem, in checkoutInput, now time.Time) (quote, error) {
	q := quote{Input: in}
	lines, _, err := m.cartLines(ctx, items)
	if err != nil {
		return q, err
	}
	if len(lines) == 0 {
		return q, errCartEmpty
	}
	opts, err := m.checkoutOptions(ctx)
	if err != nil {
		return q, err
	}
	if q.Rule, err = m.taxRule(ctx); err != nil {
		return q, err
	}

	// Eingaben
	if !core.CheckEmail(in.Email) || len(in.Email) > 254 {
		return q, fieldErrf("email", "Bitte eine gültige E-Mail-Adresse angeben.")
	}
	if !isEU(in.Billing.Country) {
		return q, fieldErrf("b_country", "Bitte das Land der Rechnungsadresse wählen.")
	}
	if err := in.Billing.check("Rechnungsadresse", "b_"); err != nil {
		return q, err
	}
	for _, l := range lines {
		switch l.Product.Type {
		case TypePhysical:
			q.HasPhysical = true
		case TypeDigital:
			q.HasDigital = q.HasDigital || l.withdrawable()
		case TypeService:
			q.HasService = q.HasService || l.withdrawable()
		}
		q.MinAge = max(q.MinAge, l.Product.MinAge)
	}
	shipTo := in.Billing.Country
	if q.HasPhysical {
		if in.OwnShipping {
			if err := in.Shipping.check("Lieferadresse", "s_"); err != nil {
				return q, err
			}
		}
		shipTo = in.DeliveryAddress().Country
		for _, s := range opts.Methods {
			if s.ID == in.ShipMethod {
				s := s
				q.Ship = &s
			}
		}
		switch {
		case !containsStr(opts.ShipTo, shipTo):
			f := "b_country"
			if in.OwnShipping {
				f = "s_country"
			}
			return q, fieldErrf(f, "Wir liefern leider nicht nach %s. Lieferländer: %s.", core.CountryName(shipTo), countryList(opts.ShipTo))
		case q.Ship == nil:
			return q, fieldErrf("ship_method", "Bitte eine Versandart wählen.")
		case !q.Ship.Ships(shipTo):
			return q, fieldErrf("ship_method", "Die Versandart „%s“ liefert nicht nach %s – bitte eine andere wählen.", q.Ship.Name, core.CountryName(shipTo))
		}
	}
	for _, p := range opts.Payments {
		if p.ID == in.Payment {
			q.Payment = p
		}
	}
	if q.Payment.ID == "" {
		return q, fieldErrf("payment", "Bitte eine Zahlungsart wählen.")
	}

	// Bestand (keine Reservierung: Lager sinkt erst mit der Zahlung)
	for _, l := range lines {
		if l.Product.Type == TypePhysical && l.Variant.TrackStock && int64(l.Variant.Stock) < l.Qty {
			if l.Variant.Stock <= 0 {
				return q, badf("„%s“ ist derzeit nicht lieferbar – bitte aus dem Warenkorb entfernen.", l.Name())
			}
			return q, badf("Von „%s“ sind derzeit nur %d Stück lieferbar – bitte die Menge anpassen.", l.Name(), l.Variant.Stock)
		}
	}

	// Steuern je Position
	calc := make([]Line, 0, len(lines))
	var goods Cents
	for i := range lines {
		l := &lines[i]
		supply := SupplyCountry(q.Rule.ShopCountry, l.Product.Type, l.Product.Electronic, shipTo, in.Billing.Country)
		if l.Key, err = q.Rule.Key(ctx, m.d.DB, supply, l.Product.TaxClass, now); err != nil {
			return q, err // fehlende Sätze sperrt die Bereitschaftsprüfung vorher
		}
		calc = append(calc, Line{SKU: l.Variant.SKU, Title: l.Name(), Qty: l.Qty, UnitGross: l.Variant.Price,
			Tax: l.Key, Physical: l.Product.Type == TypePhysical})
		if l.Product.Type == TypePhysical {
			goods += l.LineTotal
		}
	}
	var shipping Cents
	if q.Ship != nil {
		shipping = q.Ship.Cost(goods)
	}
	q.Lines, q.Totals = lines, Calculate(calc, shipping, nil)
	if q.Totals.Total <= 0 {
		return q, badf("Bestellungen ohne Betrag sind nicht möglich.")
	}
	return q, nil
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func countryList(codes []string) string {
	names := make([]string, len(codes))
	for i, c := range codes {
		names[i] = core.CountryName(c)
	}
	return strings.Join(names, ", ")
}

// consent ist eine Checkbox der Kasse. Sie ist nie vorausgewählt (R-BST-4).
type consent struct {
	Kind     string
	Before   string // Text vor dem Link
	Link     string // Linktext ("" = kein Link)
	URL      string
	After    string
	Required bool
}

// Text ist der gespeicherte Wortlaut.
func (c consent) Text() string { return c.Before + c.Link + c.After }

// consents liefert die nötigen Checkboxen: AGB immer (R-INF-8), Downloads
// (R-BST-6, Pflicht), Dienstleistungen (R-BST-7, freiwillig, nur gemeinsam),
// Alter (R-BST-8, Pflicht).
func (q quote) consents(termsURL string) []consent {
	out := []consent{{Kind: consentTerms, Before: textConsentTermsBefore, Link: textConsentTermsLink, URL: termsURL,
		After: textConsentTermsAfter, Required: true}}
	if q.HasDigital {
		out = append(out, consent{Kind: consentDigitalStart, Before: textDigitalStart, Required: true},
			consent{Kind: consentDigitalLoss, Before: textDigitalLossAck, Required: true})
	}
	if q.HasService {
		out = append(out, consent{Kind: consentServiceStart, Before: textServiceStart},
			consent{Kind: consentServiceAck, Before: textServiceAck})
	}
	if q.MinAge > 0 {
		out = append(out, consent{Kind: consentAge, Before: fmt.Sprintf(textAgeConfirm, q.MinAge), Required: true})
	}
	return out
}

// checkConsents prüft die angekreuzten Felder (consent_<kind> = "1").
// serviceEarly: beide Dienstleistungs-Erklärungen abgegeben.
func checkConsents(cs []consent, f url.Values) (given []consent, serviceEarly bool, err error) {
	has := func(k string) bool { return f.Get("consent_"+k) == "1" }
	for _, c := range cs {
		if c.Required && !has(c.Kind) {
			switch c.Kind {
			case consentTerms:
				return nil, false, badf("Bitte die Allgemeinen Geschäftsbedingungen akzeptieren.")
			case consentAge:
				return nil, false, badf("Bitte Ihr Alter bestätigen – diese Waren dürfen wir nur an Erwachsene abgeben.")
			default:
				return nil, false, badf("Für Downloads brauchen wir Ihre Zustimmung zur sofortigen Bereitstellung und die Bestätigung, dass Ihr Widerrufsrecht damit erlischt.")
			}
		}
	}
	start, ack := has(consentServiceStart), has(consentServiceAck)
	if start != ack {
		return nil, false, badf("Für einen Beginn der Dienstleistung vor Ablauf der Widerrufsfrist bitte beide Erklärungen ankreuzen – oder keine.")
	}
	for _, c := range cs {
		if has(c.Kind) {
			given = append(given, c)
		}
	}
	return given, start && ack, nil
}

// requestBase ist die absolute Basis-URL für Rücksprünge (Stripe): site.url,
// sonst aus der Anfrage.
func requestBase(siteURL string, r *http.Request) string {
	if siteURL != "" {
		return strings.TrimRight(siteURL, "/")
	}
	scheme := "https"
	if !core.CookieSecure(r) {
		scheme = "http"
	}
	return scheme + "://" + r.Host
}
