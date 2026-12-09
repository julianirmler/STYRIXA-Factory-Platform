package shop

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Abnahme Session 5.10: Testbestellungen je Produkttyp über die echte Kasse,
// jeweils mit Bestätigung, Rechnung, Widerruf, Erstattung und Gutschrift.
// Stripe läuft gegen einen Test-Server (Checkout + Refunds-API); die
// Testbestellungen im echten Stripe-Testmodus (EPS, PayPal) sind eine
// manuelle Abnahme des Betreibers (docs/kunden/SHOP-CHECKLISTE.md).

func TestAcceptanceScenarios(t *testing.T) {
	cases := []struct {
		name     string
		oss      bool
		billing  map[string]string
		stripe   bool
		variant  func(e *coEnv) (int64, string) // Variante, SKU
		consents []string
		physical bool
		taxText  string // Steuerzeile auf der Rechnung
	}{
		{"Ware AT", false, nil, false, func(e *coEnv) (int64, string) { return e.bread, "B1" },
			[]string{consentTerms}, true, "4,9 %"},
		{"Ware DE mit OSS", true, berlin, false, func(e *coEnv) (int64, string) { return e.bread, "B1" },
			[]string{consentTerms}, true, "7 % USt. Deutschland"},
		{"Download", false, nil, true, func(e *coEnv) (int64, string) { return e.ebook, "E1" },
			[]string{consentTerms, consentDigitalStart, consentDigitalLoss}, false, "20 %"},
		{"Dienstleistung", false, nil, true, func(e *coEnv) (int64, string) { return e.course, "K1" },
			[]string{consentTerms, consentServiceStart, consentServiceAck}, false, "20 %"},
		{"Wein 18+", false, nil, false, func(e *coEnv) (int64, string) { return e.wine, "W1" },
			[]string{consentTerms, consentAge}, true, "20 %"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newCheckoutEnv(t).withAdmin()
			ctx := context.Background()
			if c.oss {
				_ = e.st.Set(ctx, core.KeyShopOSS, "1")
			}
			variant, sku := c.variant(e)

			// Bestellung, Zahlung, Bestätigung
			var num string
			if c.stripe {
				fs := &fakeStripeRefunds{}
				srv := fs.server(t)
				defer srv.Close()
				num = e.stripeOrder(t, srv, variant, "1", c.consents...)
			} else {
				num = e.orderWith(c.billing, map[int64]string{variant: "1"}, c.consents...)
				e.pay(num)
			}
			if _, err := e.m.flushOutbox(ctx, 50, time.Now()); err != nil {
				t.Fatal(err)
			}
			if !e.mailed(mailSubjectConfirmation + num) {
				t.Error("keine Bestellbestätigung")
			}
			// Zustimmungen mit Zeitstempel in der Bestellung (R-BST-6…8, R-SYS-2)
			if n := e.one(`SELECT COUNT(*) FROM shop_order_consents c JOIN shop_orders o ON o.id = c.order_id WHERE o.number = ? AND c.given_at <> ''`, num); n != itoa64(int64(len(c.consents))) {
				t.Errorf("Zustimmungen: %s, erwartet %d", n, len(c.consents))
			}

			// Rechnung: Waren beim Versand, Downloads/Dienstleistungen bei Zahlung (5.8)
			if c.physical {
				if e.one(`SELECT COUNT(*) FROM shop_invoices`) != "0" {
					t.Error("Rechnung vor dem Versand")
				}
				e.ship(num, "")
			}
			if inv := e.invoicePDF(num, kindInvoice); !inv.has(c.taxText) {
				t.Errorf("Rechnung ohne %q", c.taxText)
			}
			if !e.mailed(mailSubjectInvoice + num) {
				t.Error("keine Rechnungsmail")
			}
			if c.oss {
				y, q := quarterNow()
				rep, err := ossRows(ctx, e.db, "AT", y, q)
				if err != nil {
					t.Fatal(err)
				}
				if csv := ossCSV(rep); !strings.Contains(csv, "DE;7,00;") {
					t.Errorf("OSS-Export ohne DE-Zeile:\n%s", csv)
				}
			}

			// Widerruf über den Button, ohne Login (R-WID-1…5)
			before := len(e.mail.sent)
			if code, _ := e.shopper().withdraw(withdrawForm("Anna Muster", num, "kunde@example.at")); code != 200 {
				t.Fatalf("Widerruf: %d", code)
			}
			if e.one(`SELECT COUNT(*) FROM shop_withdrawals w JOIN shop_orders o ON o.id = w.order_id WHERE o.number = ?`, num) != "1" {
				t.Error("Widerruf nicht der Bestellung zugeordnet")
			}
			if !mailedSince(e.mail.sent[before:], mailSubjectWithdrawalReceipt) {
				t.Error("keine Eingangsbestätigung")
			}

			// Vollerstattung (Stripe per Klick bzw. Vorkasse erfasst) → Gutschrift
			f := url.Values{"qty-" + e.itemID(num, sku): {"1"}, "reason": {"Widerruf"}}
			if c.physical {
				f.Set("shipping", "1")
			}
			if c.stripe {
				f.Set("mode", refundStripe)
			}
			if w := e.adminPost("/admin/shop/orders/"+num+"/refund", f); w.Code != 303 {
				t.Fatalf("Erstattung: %d %s", w.Code, w.Body)
			}
			if got := e.one(`SELECT status || '/' || payment_status FROM shop_orders WHERE number = ?`, num); got != "refunded/refunded" {
				t.Errorf("Bestellung nach Erstattung: %s", got)
			}
			if e.one(`SELECT SUM(amount_cents) FROM shop_refunds`) != e.one(`SELECT total_cents FROM shop_orders WHERE number = ?`, num) {
				t.Error("Erstattung ≠ Gesamtbetrag")
			}
			if cn := e.invoicePDF(num, kindCreditNote); !cn.has("Rechnungskorrektur") || !cn.has(c.taxText) {
				t.Error("Gutschrift fehlt oder ohne Steuerzeile")
			}
			if e.one(`SELECT status FROM shop_withdrawals`) != "refunded" {
				t.Error("Widerruf nicht „erstattet“")
			}
			if e.one(`SELECT (SELECT SUM(tax_cents) FROM shop_order_taxes) - (SELECT SUM(tax_cents) FROM shop_refund_taxes)`) != "0" {
				t.Error("USt-Rest nach Vollerstattung")
			}
		})
	}
}

func (e *coEnv) mailed(subject string) bool { return mailedSince(e.mail.sent, subject) }

func mailedSince(msgs []core.Message, subject string) bool {
	for _, m := range msgs {
		if m.Subject == subject {
			return true
		}
	}
	return false
}

func quarterNow() (int, int) {
	v, _ := viennaTime(time.Now())
	return v.Year(), int(v.Month()-1)/3 + 1
}
