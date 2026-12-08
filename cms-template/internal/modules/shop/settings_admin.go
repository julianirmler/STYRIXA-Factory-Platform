package shop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Shop · Einstellungen (Session 5.5): Versandarten (Liefergebiete), Stripe und
// Vorkasse. Nur Admins (Standard der Admin-Routen). Ohne Versandart und
// Zahlungsart bleibt die Kasse gesperrt (R-SYS-1).

func (m *module) mountSettings(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/shop/settings", m.settingsPage)
	mux.HandleFunc("POST /admin/shop/settings/shipping", m.shippingSave)
	mux.HandleFunc("POST /admin/shop/settings/shipping/{id}", m.shippingSave)
	mux.HandleFunc("POST /admin/shop/settings/shipping/{id}/delete", m.shippingDelete)
	mux.HandleFunc("POST /admin/shop/settings/stripe", m.stripeSave)
	mux.HandleFunc("POST /admin/shop/settings/prepayment", m.prepaymentSave)
}

// ---------- Versandarten ----------

// ShippingMethod ist eine Versandart mit Liefergebiet (shop_shipping_methods).
type ShippingMethod struct {
	ID        int64
	Name      string
	Carrier   string
	Countries []string // ISO-Codes, nur EU (v1)
	Price     Cents
	FreeFrom  *Cents // versandkostenfrei ab diesem Warenwert (brutto); nil = nie
	AdultOnly bool   // Hinweis „Zustellung nur an Erwachsene“
	Active    bool
}

// Ships meldet, ob die Versandart in country liefert.
func (s ShippingMethod) Ships(country string) bool {
	for _, c := range s.Countries {
		if c == country {
			return true
		}
	}
	return false
}

// Cost liefert die Versandkosten bei einem Warenwert goods (brutto).
func (s ShippingMethod) Cost(goods Cents) Cents {
	if s.FreeFrom != nil && goods >= *s.FreeFrom {
		return 0
	}
	return s.Price
}

const textAdultOnly = "Zustellung nur an Erwachsene"

func splitCountries(csv string) []string {
	var out []string
	for _, c := range strings.Split(csv, ",") {
		if c = strings.ToUpper(strings.TrimSpace(c)); c != "" {
			out = append(out, c)
		}
	}
	return out
}

func shippingMethods(ctx context.Context, db *sql.DB, activeOnly bool) ([]ShippingMethod, error) {
	q := `SELECT id, name, carrier, countries, price_cents, free_from_cents, adult_only, active FROM shop_shipping_methods`
	if activeOnly {
		q += ` WHERE active = 1`
	}
	rows, err := db.QueryContext(ctx, q+` ORDER BY price_cents, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ShippingMethod
	for rows.Next() {
		var s ShippingMethod
		var countries string
		var free sql.NullInt64
		if err := rows.Scan(&s.ID, &s.Name, &s.Carrier, &countries, &s.Price, &free, &s.AdultOnly, &s.Active); err != nil {
			return nil, err
		}
		s.Countries = splitCountries(countries)
		if free.Valid {
			f := Cents(free.Int64)
			s.FreeFrom = &f
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// shipForm sind die Eingaben einer Versandart (bleiben bei Fehlern erhalten).
type shipForm struct {
	ID                int64
	Name, Carrier     string
	Countries         map[string]bool
	Price, FreeFrom   string
	AdultOnly, Active bool
}

func formFromMethod(s ShippingMethod) shipForm {
	f := shipForm{ID: s.ID, Name: s.Name, Carrier: s.Carrier, Countries: map[string]bool{},
		Price: s.Price.Input(), AdultOnly: s.AdultOnly, Active: s.Active}
	for _, c := range s.Countries {
		f.Countries[c] = true
	}
	if s.FreeFrom != nil {
		f.FreeFrom = s.FreeFrom.Input()
	}
	return f
}

// parse prüft die Eingaben.
func (f shipForm) parse() (ShippingMethod, error) {
	s := ShippingMethod{ID: f.ID, Name: cleanLine(f.Name), Carrier: cleanLine(f.Carrier), AdultOnly: f.AdultOnly, Active: f.Active}
	if s.Name == "" || utf8.RuneCountInString(s.Name) > 100 {
		return s, badf("Bitte einen Namen für die Versandart angeben (höchstens 100 Zeichen).")
	}
	if utf8.RuneCountInString(s.Carrier) > 100 {
		return s, badf("Der Versanddienstleister hat höchstens 100 Zeichen.")
	}
	for _, c := range euCountries {
		if f.Countries[c] {
			s.Countries = append(s.Countries, c)
		}
	}
	if len(s.Countries) == 0 {
		return s, badf("Bitte mindestens ein Lieferland wählen.")
	}
	p, ok := ParseCents(f.Price)
	if !ok {
		return s, badf("Bitte die Versandkosten als Betrag angeben, z. B. 5,90 (0 für kostenlos).")
	}
	s.Price = p
	if strings.TrimSpace(f.FreeFrom) != "" {
		ff, ok := ParseCents(f.FreeFrom)
		if !ok {
			return s, badf("„Versandkostenfrei ab“ ist ein Betrag, z. B. 50 – oder leer lassen.")
		}
		s.FreeFrom = &ff
	}
	return s, nil
}

func saveShipping(ctx context.Context, db *sql.DB, s ShippingMethod) (int64, error) {
	var free any
	if s.FreeFrom != nil {
		free = int64(*s.FreeFrom)
	}
	args := []any{s.Name, s.Carrier, strings.Join(s.Countries, ","), int64(s.Price), free, s.AdultOnly, s.Active}
	if s.ID == 0 {
		res, err := db.ExecContext(ctx, `INSERT INTO shop_shipping_methods
			(name, carrier, countries, price_cents, free_from_cents, adult_only, active) VALUES (?, ?, ?, ?, ?, ?, ?)`, args...)
		if err != nil {
			return 0, err
		}
		return res.LastInsertId()
	}
	res, err := db.ExecContext(ctx, `UPDATE shop_shipping_methods SET name = ?, carrier = ?, countries = ?,
		price_cents = ?, free_from_cents = ?, adult_only = ?, active = ? WHERE id = ?`, append(args, s.ID)...)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, errNotFound
	}
	return s.ID, nil
}

// ---------- Vorkasse ----------

// Prepayment sind die Bankdaten für Vorkasse (Setting shop.prepayment).
type Prepayment struct {
	Active bool   `json:"active"`
	Holder string `json:"holder"`
	IBAN   string `json:"iban"` // normalisiert, ohne Leerzeichen
	BIC    string `json:"bic,omitempty"`
	Bank   string `json:"bank,omitempty"`
}

// Ready: Vorkasse ist eine nutzbare Zahlungsart.
func (p Prepayment) Ready() bool { return p.Active && p.Holder != "" && validIBAN(p.IBAN) }

// IBANText gruppiert die IBAN in Vierergruppen (Anzeige).
func (p Prepayment) IBANText() string {
	var b strings.Builder
	for i, r := range p.IBAN {
		if i > 0 && i%4 == 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func normIBAN(s string) string {
	return strings.ToUpper(strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == ' ' {
			return -1
		}
		return r
	}, strings.TrimSpace(s)))
}

// validIBAN prüft Aufbau und Prüfziffer (ISO 13616, Modulo 97).
func validIBAN(s string) bool {
	if len(s) < 15 || len(s) > 34 {
		return false
	}
	for i, r := range s {
		switch {
		case i < 2 && (r < 'A' || r > 'Z'):
			return false
		case i >= 2 && i < 4 && (r < '0' || r > '9'):
			return false
		case (r < '0' || r > '9') && (r < 'A' || r > 'Z'):
			return false
		}
	}
	var digits strings.Builder
	for _, r := range s[4:] + s[:4] {
		if r >= 'A' && r <= 'Z' {
			digits.WriteString(strconv.Itoa(int(r-'A') + 10))
		} else {
			digits.WriteRune(r)
		}
	}
	n, ok := new(big.Int).SetString(digits.String(), 10)
	return ok && new(big.Int).Mod(n, big.NewInt(97)).Int64() == 1
}

// validBIC: 8 oder 11 Zeichen (Bank 4 Buchstaben, Land 2 Buchstaben, Ort, Filiale).
func validBIC(s string) bool {
	if len(s) != 8 && len(s) != 11 {
		return false
	}
	for i, r := range s {
		letter := r >= 'A' && r <= 'Z'
		if i < 6 && !letter || !letter && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

func checkPrepayment(in Prepayment) (Prepayment, error) {
	p := Prepayment{Active: in.Active, Holder: cleanLine(in.Holder), IBAN: normIBAN(in.IBAN),
		BIC: normIBAN(in.BIC), Bank: cleanLine(in.Bank)}
	if !p.Active && p.Holder == "" && p.IBAN == "" {
		return p, nil
	}
	switch {
	case p.Holder == "" || utf8.RuneCountInString(p.Holder) > 140:
		return p, badf("Bitte den Kontoinhaber angeben (höchstens 140 Zeichen).")
	case !validIBAN(p.IBAN):
		return p, badf("Die IBAN ist ungültig – bitte Länderkennung, Prüfziffer und Länge kontrollieren.")
	case p.BIC != "" && !validBIC(p.BIC):
		return p, badf("Der BIC hat 8 oder 11 Zeichen, z. B. BKAUATWW – oder leer lassen.")
	case utf8.RuneCountInString(p.Bank) > 100:
		return p, badf("Der Name der Bank hat höchstens 100 Zeichen.")
	}
	return p, nil
}

func loadPrepayment(ctx context.Context, s core.Settings) (Prepayment, error) {
	var p Prepayment
	if s == nil {
		return p, nil
	}
	raw, err := s.Get(ctx, core.KeyShopPrepayment)
	if err != nil || raw == "" {
		return p, err
	}
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return Prepayment{}, fmt.Errorf("shop.prepayment: %w", err)
	}
	return p, nil
}

// ---------- Zahlungsarten ----------

// PaymentOption ist eine Zahlungsart, die der Kunde an der Kasse wählen kann.
type PaymentOption struct {
	ID    string // stripe | prepayment
	Label string
}

const (
	labelStripe     = "Online bezahlen (Karte, EPS und weitere über Stripe)"
	labelPrepayment = "Vorkasse (Überweisung)"
)

// paymentOptions liefert die eingerichteten Zahlungsarten (Stripe zuerst).
// Es gibt keine Zahlungsgebühren (R-PRE-5).
func (m *module) paymentOptions(ctx context.Context) ([]PaymentOption, error) {
	var out []PaymentOption
	if m.d.Settings == nil {
		return out, nil
	}
	if st, err := stripeFromSettings(ctx, m.d.Settings); err == nil && st != nil {
		out = append(out, PaymentOption{ID: "stripe", Label: labelStripe})
	} else if err != nil && !isStripeConfigErr(err) {
		return nil, err
	}
	pp, err := loadPrepayment(ctx, m.d.Settings)
	if err != nil {
		return nil, err
	}
	if pp.Ready() {
		out = append(out, PaymentOption{ID: "prepayment", Label: labelPrepayment})
	}
	return out, nil
}

// isStripeConfigErr: gespeicherte Schlüssel sind unvollständig (kein DB-Fehler).
func isStripeConfigErr(err error) bool {
	return err != nil && strings.HasPrefix(err.Error(), "stripe: ")
}

// ---------- Seite ----------

type stripeState struct {
	HasKey, HasWebhook bool
	Valid, TestMode    bool
	WebhookURL         string
}

type shipRow struct {
	ShippingMethod
	CountryText, PriceText, FreeText string
}

type settingsView struct {
	Disclaimer string
	Ready      *readyState
	Error      string
	ErrorFor   string // shipping | stripe | prepayment
	Saved      string
	Methods    []shipRow
	Ship       shipForm
	EU         []core.Country
	Stripe     stripeState
	Prepay     Prepayment
}

func (m *module) settingsPage(w http.ResponseWriter, r *http.Request) {
	v := settingsView{Saved: r.URL.Query().Get("gespeichert"), Ship: shipForm{Active: true, Countries: map[string]bool{}}}
	if id, err := strconv.ParseInt(r.URL.Query().Get("versand"), 10, 64); err == nil && id > 0 && m.d.DB != nil {
		ms, err := shippingMethods(r.Context(), m.d.DB, false)
		if err != nil {
			slog.Error("shop: Einstellungen", "err", err)
			http.Error(w, msgInternal, http.StatusInternalServerError)
			return
		}
		for _, s := range ms {
			if s.ID == id {
				v.Ship = formFromMethod(s)
			}
		}
	}
	m.renderSettings(w, r, http.StatusOK, v)
}

func (m *module) renderSettings(w http.ResponseWriter, r *http.Request, status int, v settingsView) {
	if m.d.DB == nil || m.d.Admin == nil || m.d.Settings == nil {
		http.Error(w, msgUnavailable, http.StatusServiceUnavailable)
		return
	}
	ctx := r.Context()
	fail := func(err error) {
		slog.Error("shop: Einstellungen", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
	}
	e, err := m.env(ctx)
	if err != nil {
		fail(err)
		return
	}
	ms, err := shippingMethods(ctx, m.d.DB, false)
	if err != nil {
		fail(err)
		return
	}
	for _, s := range ms {
		row := shipRow{ShippingMethod: s, PriceText: e.money(s.Price)}
		if s.Price == 0 {
			row.PriceText = "kostenlos"
		}
		if s.FreeFrom != nil {
			row.FreeText = e.money(*s.FreeFrom)
		}
		names := make([]string, len(s.Countries))
		for i, c := range s.Countries {
			names[i] = core.CountryName(c)
		}
		row.CountryText = strings.Join(names, ", ")
		v.Methods = append(v.Methods, row)
	}
	for _, c := range core.Countries {
		if isEU(c.Code) {
			v.EU = append(v.EU, c)
		}
	}
	all, err := m.d.Settings.GetAll(ctx)
	if err != nil {
		fail(err)
		return
	}
	v.Stripe.HasKey, v.Stripe.HasWebhook = all[core.KeyStripeSecretKey] != "", all[core.KeyStripeWebhookSecret] != ""
	if st, err := stripeFromSettings(ctx, m.d.Settings); err == nil && st != nil {
		v.Stripe.Valid, v.Stripe.TestMode = true, st.TestMode()
	}
	v.Stripe.WebhookURL = strings.TrimRight(all[core.KeySiteURL], "/") + "/shop/webhook/stripe"
	if v.ErrorFor != "prepayment" {
		if v.Prepay, err = loadPrepayment(ctx, m.d.Settings); err != nil {
			fail(err)
			return
		}
	}
	v.Disclaimer, v.Ready = core.LegalDisclaimer, m.readyState(ctx)
	m.d.Admin.Render(w, r, status, core.AdminPage{Title: "Shop · Einstellungen", Template: "shop/settings.html", Data: v})
}

func (m *module) shippingSave(w http.ResponseWriter, r *http.Request) {
	if m.d.DB == nil {
		http.Error(w, msgUnavailable, http.StatusServiceUnavailable)
		return
	}
	f := shipForm{Name: r.PostFormValue("name"), Carrier: r.PostFormValue("carrier"), Price: r.PostFormValue("price"),
		FreeFrom: r.PostFormValue("free_from"), AdultOnly: r.PostFormValue("adult_only") == "1",
		Active: r.PostFormValue("active") == "1", Countries: map[string]bool{}}
	if r.PathValue("id") != "" {
		if f.ID = pathID(r); f.ID == 0 {
			http.NotFound(w, r)
			return
		}
	}
	for _, c := range r.PostForm["countries"] {
		if isEU(c) {
			f.Countries[c] = true
		}
	}
	s, err := f.parse()
	if err == nil {
		_, err = saveShipping(r.Context(), m.d.DB, s)
	}
	switch msg := userMsg(err); {
	case errors.Is(err, errNotFound):
		http.NotFound(w, r)
	case msg != "":
		m.renderSettings(w, r, http.StatusBadRequest, settingsView{Error: msg, ErrorFor: "shipping", Ship: f})
	case err != nil:
		slog.Error("shop: Versandart speichern", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
	default:
		http.Redirect(w, r, pathShopSettings+"?gespeichert=versand#versand", http.StatusSeeOther)
	}
}

func (m *module) shippingDelete(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	if m.d.DB == nil || id == 0 {
		http.NotFound(w, r)
		return
	}
	// Bestellungen speichern den Namen der Versandart als Text – Löschen ändert sie nicht.
	res, err := m.d.DB.ExecContext(r.Context(), `DELETE FROM shop_shipping_methods WHERE id = ?`, id)
	if err != nil {
		slog.Error("shop: Versandart löschen", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, pathShopSettings+"?gespeichert=versand-geloescht#versand", http.StatusSeeOther)
}

// stripeSave speichert die Schlüssel. Leere Felder lassen den gespeicherten
// Wert unverändert; „entfernen“ löscht beide. Schlüssel werden nie geloggt
// und nie zurück ins Formular geschrieben.
func (m *module) stripeSave(w http.ResponseWriter, r *http.Request) {
	if m.d.Settings == nil {
		http.Error(w, msgUnavailable, http.StatusServiceUnavailable)
		return
	}
	ctx := r.Context()
	fail := func(err error) {
		slog.Error("shop: Stripe speichern", "err", err) // err enthält nie einen Schlüssel
		http.Error(w, msgInternal, http.StatusInternalServerError)
	}
	if r.PostFormValue("remove") == "1" {
		for _, k := range []string{core.KeyStripeSecretKey, core.KeyStripeWebhookSecret} {
			if err := m.d.Settings.Set(ctx, k, ""); err != nil {
				fail(err)
				return
			}
		}
		http.Redirect(w, r, pathShopSettings+"?gespeichert=stripe-entfernt#stripe", http.StatusSeeOther)
		return
	}
	sk, wh := strings.TrimSpace(r.PostFormValue("secret_key")), strings.TrimSpace(r.PostFormValue("webhook_secret"))
	oldSK, err := m.d.Settings.Get(ctx, core.KeyStripeSecretKey)
	if err != nil {
		fail(err)
		return
	}
	oldWH, err := m.d.Settings.Get(ctx, core.KeyStripeWebhookSecret)
	if err != nil {
		fail(err)
		return
	}
	if sk == "" {
		sk = oldSK
	}
	if wh == "" {
		wh = oldWH
	}
	msg := ""
	switch {
	case !strings.HasPrefix(sk, "sk_") && !strings.HasPrefix(sk, "rk_") || len(sk) > 255 || strings.ContainsAny(sk, " \t\r\n"):
		msg = "Der Secret Key beginnt mit sk_ (oder rk_ für eingeschränkte Schlüssel). Er steht im Stripe-Dashboard unter „Entwickler · API-Schlüssel“."
	case !strings.HasPrefix(wh, "whsec_") || len(wh) > 255 || strings.ContainsAny(wh, " \t\r\n"):
		msg = "Das Webhook-Secret beginnt mit whsec_. Es steht im Stripe-Dashboard beim Webhook-Endpunkt."
	}
	if msg != "" {
		m.renderSettings(w, r, http.StatusBadRequest, settingsView{Error: msg, ErrorFor: "stripe", Ship: shipForm{Active: true, Countries: map[string]bool{}}})
		return
	}
	if err := m.d.Settings.Set(ctx, core.KeyStripeSecretKey, sk); err != nil {
		fail(err)
		return
	}
	if err := m.d.Settings.Set(ctx, core.KeyStripeWebhookSecret, wh); err != nil {
		fail(err)
		return
	}
	http.Redirect(w, r, pathShopSettings+"?gespeichert=stripe#stripe", http.StatusSeeOther)
}

func (m *module) prepaymentSave(w http.ResponseWriter, r *http.Request) {
	if m.d.Settings == nil {
		http.Error(w, msgUnavailable, http.StatusServiceUnavailable)
		return
	}
	in := Prepayment{Active: r.PostFormValue("active") == "1", Holder: r.PostFormValue("holder"),
		IBAN: r.PostFormValue("iban"), BIC: r.PostFormValue("bic"), Bank: r.PostFormValue("bank")}
	p, err := checkPrepayment(in)
	if msg := userMsg(err); msg != "" {
		in.IBAN, in.BIC = normIBAN(in.IBAN), normIBAN(in.BIC)
		m.renderSettings(w, r, http.StatusBadRequest, settingsView{Error: msg, ErrorFor: "prepayment", Prepay: in,
			Ship: shipForm{Active: true, Countries: map[string]bool{}}})
		return
	}
	b, err := json.Marshal(p)
	if err == nil {
		err = m.d.Settings.Set(r.Context(), core.KeyShopPrepayment, string(b))
	}
	if err != nil {
		slog.Error("shop: Vorkasse speichern", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, pathShopSettings+"?gespeichert=vorkasse#vorkasse", http.StatusSeeOther)
}
