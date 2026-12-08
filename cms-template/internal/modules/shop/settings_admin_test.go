package shop

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Session 5.5: Shop-Einstellungen (Versandarten, Stripe, Vorkasse).

func TestValidIBAN(t *testing.T) {
	for in, want := range map[string]bool{
		"AT61 1904 3002 3457 3201":    true,
		"DE89 3704 0044 0532 0130 00": true,
		"at611904300234573201":        true,
		"AT61 1904 3002 3457 3202":    false, // Prüfziffer
		"AT6119043002":                false, // zu kurz
		"1T61 1904 3002 3457 3201":    false,
		"AT61 1904 3002 3457 320!":    false,
		"GB82 WEST 1234 5698 7654 32": true,
	} {
		if got := validIBAN(normIBAN(in)); got != want {
			t.Errorf("validIBAN(%q) = %v", in, got)
		}
	}
	for in, want := range map[string]bool{"BKAUATWW": true, "BKAUATWWXXX": true, "BKAU1TWW": false, "BKAUAT": false} {
		if got := validBIC(in); got != want {
			t.Errorf("validBIC(%q) = %v", in, got)
		}
	}
}

func TestShippingMethodCost(t *testing.T) {
	free := Cents(5000)
	s := ShippingMethod{Price: 590, FreeFrom: &free, Countries: []string{"AT", "DE"}}
	if s.Cost(4999) != 590 || s.Cost(5000) != 0 || !s.Ships("DE") || s.Ships("IT") {
		t.Error("Versandkosten oder Liefergebiet falsch")
	}
}

func TestShopSettingsAdmin(t *testing.T) {
	db := newShopDB(t)
	e := newTaxEnv(t, db)
	ctx := context.Background()
	e.operator(false)

	b := e.do("GET", pathShopSettings, nil).Body.String()
	for _, want := range []string{core.LegalDisclaimer, "Noch keine Versandart", "keine Zahlungsart eingerichtet", "/shop/webhook/stripe"} {
		if !strings.Contains(b, want) {
			t.Errorf("Seite ohne %q", want)
		}
	}

	// Versandart: Validierung, nur EU-Länder.
	form := url.Values{"name": {"Post"}, "price": {"5,90"}, "free_from": {"50"}, "countries": {"AT", "DE", "CH"}, "active": {"1"}}
	if w := e.do("POST", "/admin/shop/settings/shipping", url.Values{"name": {"Post"}, "price": {"5,90"}}); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "mindestens ein Lieferland") {
		t.Errorf("ohne Land: %d", w.Code)
	}
	if w := e.do("POST", "/admin/shop/settings/shipping", form); w.Code != http.StatusSeeOther {
		t.Fatalf("anlegen: %d %s", w.Code, w.Body)
	}
	ms, err := shippingMethods(ctx, db, true)
	if err != nil || len(ms) != 1 || strings.Join(ms[0].Countries, ",") != "AT,DE" || ms[0].Price != 590 || *ms[0].FreeFrom != 5000 {
		t.Fatalf("Versandart: %+v %v", ms, err)
	}
	form.Set("name", "Post Plus")
	form.Set("adult_only", "1")
	if w := e.do("POST", "/admin/shop/settings/shipping/"+strconv.FormatInt(ms[0].ID, 10), form); w.Code != http.StatusSeeOther {
		t.Fatalf("speichern: %d", w.Code)
	}
	if ms, _ = shippingMethods(ctx, db, true); ms[0].Name != "Post Plus" || !ms[0].AdultOnly {
		t.Errorf("nicht gespeichert: %+v", ms[0])
	}
	if w := e.do("POST", "/admin/shop/settings/shipping/999", form); w.Code != http.StatusNotFound {
		t.Errorf("unbekannte Versandart: %d", w.Code)
	}

	// Stripe: Präfixe, Schlüssel erscheinen nie im HTML.
	if w := e.do("POST", "/admin/shop/settings/stripe", url.Values{"secret_key": {"pk_live_abc"}, "webhook_secret": {"whsec_1"}}); w.Code != http.StatusBadRequest {
		t.Errorf("öffentlicher Schlüssel angenommen: %d", w.Code)
	}
	if w := e.do("POST", "/admin/shop/settings/stripe", url.Values{"secret_key": {"sk_test_geheim123"}, "webhook_secret": {"whsec_geheim456"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("Stripe: %d %s", w.Code, w.Body)
	}
	// leer lassen = behalten
	if w := e.do("POST", "/admin/shop/settings/stripe", url.Values{"secret_key": {""}, "webhook_secret": {""}}); w.Code != http.StatusSeeOther {
		t.Fatalf("Stripe leer: %d", w.Code)
	}
	b = e.do("GET", pathShopSettings, nil).Body.String()
	if strings.Contains(b, "geheim") || !strings.Contains(b, "Testmodus") {
		t.Error("Schlüssel im HTML oder Testmodus fehlt")
	}
	if sk, _ := e.st.Get(ctx, core.KeyStripeSecretKey); sk != "sk_test_geheim123" {
		t.Error("Schlüssel nicht behalten")
	}
	if strings.Contains(e.issues(), "Zahlungsart") {
		t.Error("Stripe zählt nicht als Zahlungsart")
	}
	m := &module{d: core.Deps{DB: db, Settings: e.st}}
	opts, err := m.paymentOptions(ctx)
	if err != nil || len(opts) != 1 || opts[0].ID != "stripe" {
		t.Errorf("Zahlungsarten: %+v %v", opts, err)
	}
	e.do("POST", "/admin/shop/settings/stripe", url.Values{"remove": {"1"}})
	if opts, _ = m.paymentOptions(ctx); len(opts) != 0 {
		t.Errorf("Stripe nicht entfernt: %+v", opts)
	}

	// Vorkasse: IBAN-Prüfung, dann Zahlungsart.
	if w := e.do("POST", "/admin/shop/settings/prepayment", url.Values{"active": {"1"}, "holder": {"Huber GmbH"}, "iban": {"AT61 1904 3002 3457 3202"}}); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "IBAN ist ungültig") {
		t.Errorf("falsche IBAN: %d", w.Code)
	}
	if w := e.do("POST", "/admin/shop/settings/prepayment", url.Values{"active": {"1"}, "holder": {"Huber GmbH"}, "iban": {"at61 1904 3002 3457 3201"}, "bic": {"bkauatww"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("Vorkasse: %d %s", w.Code, w.Body)
	}
	pp, _ := loadPrepayment(ctx, e.st)
	if pp.IBAN != "AT611904300234573201" || pp.BIC != "BKAUATWW" || pp.IBANText() != "AT61 1904 3002 3457 3201" {
		t.Errorf("Vorkasse: %+v", pp)
	}
	if opts, _ = m.paymentOptions(ctx); len(opts) != 1 || opts[0].ID != "prepayment" {
		t.Errorf("Vorkasse nicht als Zahlungsart: %+v", opts)
	}
}
