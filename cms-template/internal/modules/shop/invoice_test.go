package shop

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// ---------- Hilfen ----------

// withAdmin hängt die Admin-Oberfläche an (Fehlerseiten und Bestelldetail rendern).
func (e *coEnv) withAdmin() *coEnv {
	e.t.Helper()
	admin, err := core.NewAdmin(nil, e.st, []core.Module{e.lp, e.m})
	if err != nil {
		e.t.Fatal(err)
	}
	e.m.d.Admin = admin
	return e
}

func (e *coEnv) adminPost(path string, f url.Values) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.adminDo("POST", path, core.RoleAdmin, strings.NewReader(f.Encode()), "application/x-www-form-urlencoded")
}

// orderWith bestellt mehrere Positionen (Vorkasse) mit optionalen Eingaben.
func (e *coEnv) orderWith(extra map[string]string, items map[int64]string, consents ...string) string {
	e.t.Helper()
	s := e.shopper()
	for v, q := range items {
		s.add(v, q)
	}
	if w := s.order(s.review(input(extra)), consents...); w.Code != http.StatusSeeOther {
		e.t.Fatalf("Bestellung: %d %s", w.Code, w.Body)
	}
	return e.one(`SELECT number FROM shop_orders ORDER BY id DESC LIMIT 1`)
}

func (e *coEnv) pay(num string) {
	e.t.Helper()
	if w := e.adminDo("POST", "/admin/shop/orders/"+num+"/paid", core.RoleAdmin, nil, ""); w.Code != http.StatusSeeOther {
		e.t.Fatalf("bezahlt: %d %s", w.Code, w.Body)
	}
}

func (e *coEnv) ship(num, tracking string) {
	e.t.Helper()
	if w := e.adminPost("/admin/shop/orders/"+num+"/shipped", url.Values{"tracking": {tracking}}); w.Code != http.StatusSeeOther {
		e.t.Fatalf("versendet: %d %s", w.Code, w.Body)
	}
}

func (e *coEnv) itemID(num, sku string) string {
	return e.one(`SELECT i.id FROM shop_order_items i JOIN shop_orders o ON o.id = i.order_id WHERE o.number = ? AND i.sku = ?`, num, sku)
}

func (e *coEnv) invoicePDF(num, kind string) pdfDoc {
	e.t.Helper()
	id := e.one(`SELECT v.id FROM shop_invoices v JOIN shop_orders o ON o.id = v.order_id WHERE o.number = ? AND v.kind = ? ORDER BY v.id DESC LIMIT 1`, num, kind)
	w := e.adminDo("GET", "/admin/shop/orders/"+num+"/beleg/"+id, core.RoleAdmin, nil, "")
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/pdf" {
		e.t.Fatalf("Beleg %s: %d", id, w.Code)
	}
	return readPDF(e.t, w.Body.Bytes())
}

func (e *coEnv) setOperator(small bool) {
	op, _ := json.Marshal(core.Operator{Name: "Huber GmbH", LegalForm: "gmbh", Street: "Hauptplatz 1", Zip: "8010", City: "Graz",
		Country: "AT", Phone: "+43 316 1234", Email: "office@huber.example", RegisterNo: "FN 1a", RegisterCourt: "LG Graz",
		VATID: "ATU12345678", Chamber: "WKO", Authority: "Magistrat Graz", Purpose: "Handel", ADR: "no", SmallBusiness: small})
	_ = e.st.Set(context.Background(), core.KeyLegalOperator, string(op))
}

var berlin = map[string]string{"b_country": "DE", "b_zip": "10115", "b_city": "Berlin"}

// ---------- R-RE-1 ----------

// TestR_RE_1_InvoiceMandatoryFields: Pflichtangaben nach § 11 UStG – AT,
// DE mit OSS und Kleinunternehmer.
func TestR_RE_1_InvoiceMandatoryFields(t *testing.T) {
	t.Run("AT", func(t *testing.T) {
		e := newCheckoutEnv(t).withAdmin()
		num := e.orderWith(nil, map[int64]string{e.wine: "2", e.bread: "1"}, consentTerms, consentAge)
		e.pay(num)
		e.ship(num, "RR123456789AT")
		year := time.Now().Year()
		number := e.one(`SELECT number FROM shop_invoices WHERE kind = 'invoice'`)
		if number != itoa64(int64(year))+"-000001" {
			t.Fatalf("Nummer %q", number)
		}
		d := e.invoicePDF(num, kindInvoice)
		// Steuertöpfe des Snapshots = Bestellung.
		var snap invoiceDoc
		_ = json.Unmarshal([]byte(e.one(`SELECT data_json FROM shop_invoices`)), &snap)
		var sum, tax Cents
		for _, x := range snap.Taxes {
			sum += x.Gross
			tax += x.Tax
		}
		total := e.one(`SELECT total_cents FROM shop_orders WHERE number = ?`, num)
		if itoa64(int64(sum)) != total || itoa64(int64(snap.Total)) != total || tax != snap.Tax || len(snap.Taxes) != 2 {
			t.Errorf("Steuertöpfe %v, Summe %d, Bestellung %s", snap.Taxes, sum, total)
		}
		for _, s := range []string{"Rechnung", "Rechnungsnummer", number, "Rechnungsdatum", "Huber GmbH", "Hauptplatz 1", "8010 Graz",
			"ATU12345678", "Anna Muster", "Gasse 2", "1010 Wien", "Produkt wein", "Art.-Nr. W1", "Lieferung am " + localDate(time.Now()),
			"Produkt brot", "Versand (Post)", "20 %", "4,9 %", // Lebensmittel-Satz der Testdaten
			"Entgelt netto", "Umsatzsteuer", "Gesamtbetrag", e.m.moneyPlain(snap.Total)} {
			if !d.has(s) {
				t.Errorf("Rechnung ohne %q", s)
			}
		}
		if d.has("Ort der Leistung") || d.has(TextSmallBusiness) {
			t.Error("AT-Rechnung mit OSS- oder Kleinunternehmer-Hinweis")
		}
		// Mail mit PDF-Anhang und Sendungsnummer.
		last := e.mail.sent[len(e.mail.sent)-1]
		if last.Subject != mailSubjectInvoice+num || len(last.Attachments) != 1 || last.Attachments[0].Name != "Rechnung-"+number+".pdf" ||
			!strings.Contains(last.Text, "RR123456789AT") || !bytes.HasPrefix(last.Attachments[0].Data, []byte("%PDF-")) {
			t.Errorf("Rechnungsmail: %q %d\n%s", last.Subject, len(last.Attachments), last.Text)
		}
		if e.one(`SELECT status FROM shop_orders WHERE number = ?`, num) != "shipped" {
			t.Error("Status nicht versendet")
		}
	})

	t.Run("DE mit OSS", func(t *testing.T) {
		e := newCheckoutEnv(t).withAdmin()
		_ = e.st.Set(context.Background(), core.KeyShopOSS, "1")
		num := e.orderWith(berlin, map[int64]string{e.bread: "2"}, consentTerms)
		e.pay(num)
		e.ship(num, "")
		d := e.invoicePDF(num, kindInvoice)
		for _, s := range []string{"7 % USt. Deutschland", "Ort der Leistung: Deutschland", textOSSNote[:40], "Berlin", "Deutschland"} {
			if !d.has(s) {
				t.Errorf("OSS-Rechnung ohne %q", s)
			}
		}
	})

	t.Run("Kleinunternehmer", func(t *testing.T) {
		e := newCheckoutEnv(t).withAdmin()
		e.setOperator(true)
		num := e.orderWith(nil, map[int64]string{e.ebook: "1"}, consentTerms, consentDigitalStart, consentDigitalLoss)
		e.pay(num)
		d := e.invoicePDF(num, kindInvoice)
		if !d.has(TextSmallBusiness) || d.has("Entgelt netto") || d.has("20 %") {
			t.Error("Kleinunternehmer-Rechnung: Hinweis fehlt oder Steuer ausgewiesen")
		}
	})
}

// TestR_RE_1_NumbersGapless: fortlaufend je Jahr und Reihe, ein Rollback
// verbraucht keine Nummer.
func TestR_RE_1_NumbersGapless(t *testing.T) {
	e := newCheckoutEnv(t).withAdmin()
	ctx := context.Background()
	next := func(kind string, at time.Time, commit bool) string {
		tx, err := e.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		n, err := nextNumber(ctx, tx, kind, at)
		if err != nil {
			t.Fatal(err)
		}
		if commit {
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
		}
		return n
	}
	d := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		kind   string
		at     time.Time
		commit bool
		want   string
	}{
		{kindInvoice, d, true, "2026-000001"},
		{kindInvoice, d, false, "2026-000002"}, // zurückgenommen
		{kindInvoice, d, true, "2026-000002"},
		{kindCreditNote, d, true, "RK-2026-000001"},
		{kindInvoice, time.Date(2026, 12, 31, 22, 59, 0, 0, time.UTC), true, "2026-000003"}, // 23:59 in Wien
		{kindInvoice, time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC), true, "2027-000001"},  // 0:00 in Wien
		{kindCreditNote, time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC), true, "RK-2027-000001"},
	} {
		if got := next(c.kind, c.at, c.commit); got != c.want {
			t.Errorf("%s %v: %s, want %s", c.kind, c.at, got, c.want)
		}
	}
}

// TestR_RE_1_InvoiceAtShippingAndPayment: Ware bei Versand, Download bei Zahlung.
func TestR_RE_1_InvoiceAtShippingAndPayment(t *testing.T) {
	e := newCheckoutEnv(t).withAdmin()
	dl := e.placeOrder(e.ebook, "1", consentTerms, consentDigitalStart, consentDigitalLoss)
	ware := e.placeOrder(e.wine, "1", consentTerms, consentAge)
	if e.one(`SELECT COUNT(*) FROM shop_invoices`) != "0" {
		t.Fatal("Rechnung vor Zahlung")
	}
	e.pay(dl)
	e.pay(ware)
	if e.one(`SELECT COUNT(*) FROM shop_invoices`) != "1" || e.one(`SELECT o.number FROM shop_invoices v JOIN shop_orders o ON o.id = v.order_id`) != dl {
		t.Fatal("Download: Rechnung bei Zahlung erwartet, Ware noch ohne")
	}
	if !e.invoicePDF(dl, kindInvoice).has("Bereitstellung am " + localDate(time.Now())) {
		t.Error("Leistungsdatum Download")
	}
	// Der Job holt keine Ware-Rechnung vor dem Versand nach.
	if n, err := e.m.issueDue(context.Background(), time.Now()); err != nil || n != 0 {
		t.Fatalf("issueDue: %d %v", n, err)
	}
	// Ohne Zahlung kein Versand.
	open := e.placeOrder(e.wine, "1", consentTerms, consentAge)
	if w := e.adminPost("/admin/shop/orders/"+open+"/shipped", nil); w.Code != http.StatusConflict {
		t.Errorf("Versand unbezahlt: %d", w.Code)
	}
	e.ship(ware, "")
	if e.one(`SELECT COUNT(*) FROM shop_invoices WHERE kind = 'invoice'`) != "2" {
		t.Fatal("keine Rechnung beim Versand")
	}
	// Einmalig: erneutes Ausstellen ist kein zweiter Beleg.
	if _, err := e.m.issueInvoice(context.Background(), e.orderID(ware), time.Now()); err != errNoInvoice {
		t.Errorf("zweite Rechnung: %v", err)
	}
	// Bestelldetail zeigt Belege.
	b := e.adminDo("GET", "/admin/shop/orders/"+ware, core.RoleAdmin, nil, "").Body.String()
	if !strings.Contains(b, "/beleg/") || !strings.Contains(b, "Versendet am") {
		t.Error("Bestelldetail ohne Beleg")
	}
}

// TestR_RE_1_CreditNotePartial: Teil-Erstattung je Position und Versand nach
// der Rechnung → Rechnungskorrektur mit Verweis; vor der Rechnung erstattete
// Positionen fehlen auf der Rechnung.
func TestR_RE_1_CreditNotePartial(t *testing.T) {
	e := newCheckoutEnv(t).withAdmin()
	num := e.orderWith(nil, map[int64]string{e.wine: "2", e.bread: "1"}, consentTerms, consentAge)
	e.pay(num)
	total := e.one(`SELECT total_cents FROM shop_orders WHERE number = ?`, num)

	// Vor dem Versand: 1 Brot erstattet (Vorkasse → nur erfassen).
	w := e.adminPost("/admin/shop/orders/"+num+"/refund", url.Values{"qty-" + e.itemID(num, "B1"): {"1"}, "reason": {"Widerruf"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("Erstattung: %d %s", w.Code, w.Body)
	}
	if e.one(`SELECT COUNT(*) FROM shop_invoices`) != "0" || e.one(`SELECT payment_status FROM shop_orders WHERE number = ?`, num) != PayPartiallyRefunded {
		t.Fatal("vor der Rechnung: keine Korrektur, Teilerstattung")
	}
	if last := e.mail.sent[len(e.mail.sent)-1]; last.Subject != mailSubjectCredit+num || len(last.Attachments) != 0 || !strings.Contains(last.Text, "1 × Produkt brot") {
		t.Errorf("Erstattungsmail ohne Rechnung: %q\n%s", last.Subject, last.Text)
	}
	e.ship(num, "")
	inv := e.invoicePDF(num, kindInvoice)
	if inv.has("Produkt brot") || !inv.has("Produkt wein") {
		t.Error("Rechnung enthält vorher erstattetes Brot")
	}

	// Nach der Rechnung: 1 Wein + Versand.
	w = e.adminPost("/admin/shop/orders/"+num+"/refund", url.Values{"qty-" + e.itemID(num, "W1"): {"1"}, "shipping": {"1"}, "reason": {"Bruch"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("Erstattung 2: %d %s", w.Code, w.Body)
	}
	invNo := e.one(`SELECT number FROM shop_invoices WHERE kind = 'invoice'`)
	cn := e.invoicePDF(num, kindCreditNote)
	year := itoa64(int64(time.Now().Year()))
	for _, s := range []string{"Rechnungskorrektur", "RK-" + year + "-000001", "Zu Rechnung", invNo, "Produkt wein", "Versand", "Erstattungsbetrag", "Grund: Bruch", "-"} {
		if !cn.has(s) {
			t.Errorf("Korrektur ohne %q", s)
		}
	}
	if cn.has("Produkt brot") {
		t.Error("Korrektur enthält Brot")
	}
	last := e.mail.sent[len(e.mail.sent)-1]
	if last.Subject != mailSubjectCredit+num || len(last.Attachments) != 1 || !strings.HasPrefix(last.Attachments[0].Name, "Rechnungskorrektur-RK-") {
		t.Errorf("Korrekturmail: %q %d", last.Subject, len(last.Attachments))
	}
	// Steuertöpfe der Korrektur = Erstattungsbetrag; Versand anteilig.
	if e.one(`SELECT SUM(gross_cents) FROM shop_refund_taxes t JOIN shop_refunds r ON r.id = t.refund_id WHERE r.id = 2`) !=
		e.one(`SELECT amount_cents FROM shop_refunds WHERE id = 2`) {
		t.Error("Steuertöpfe ≠ Betrag")
	}
	// Mehr als vorhanden: abgelehnt.
	w = e.adminPost("/admin/shop/orders/"+num+"/refund", url.Values{"qty-" + e.itemID(num, "W1"): {"2"}})
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "höchstens 1 Stück") {
		t.Errorf("Übererstattung: %d", w.Code)
	}
	// Rest → vollständig erstattet, Summe = Bestellung, Rest-USt exakt null.
	w = e.adminPost("/admin/shop/orders/"+num+"/refund", url.Values{"qty-" + e.itemID(num, "W1"): {"1"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("Rest: %d %s", w.Code, w.Body)
	}
	if e.one(`SELECT SUM(amount_cents) FROM shop_refunds`) != total || e.one(`SELECT status || '/' || payment_status FROM shop_orders WHERE number = ?`, num) != "refunded/refunded" {
		t.Error("Vollerstattung")
	}
	if e.one(`SELECT (SELECT SUM(tax_cents) FROM shop_order_taxes) - (SELECT SUM(tax_cents) FROM shop_refund_taxes)`) != "0" {
		t.Error("Rundungsrest in der USt nach Vollerstattung")
	}
	if e.one(`SELECT group_concat(number, ',') FROM (SELECT number FROM shop_invoices ORDER BY id)`) != year+"-000001,RK-"+year+"-000001,RK-"+year+"-000002" {
		t.Errorf("Belege: %s", e.one(`SELECT group_concat(number, ',') FROM shop_invoices`))
	}
}

// ---------- R-RE-2 ----------

// TestR_RE_2_InvoiceStoredAndRestorable: PDF nicht öffentlich im Datenordner
// (0600), wird bei Verlust identisch aus dem Snapshot erzeugt; kein Lösch-Pfad.
func TestR_RE_2_InvoiceStoredAndRestorable(t *testing.T) {
	e := newCheckoutEnv(t).withAdmin()
	num := e.placeOrder(e.ebook, "1", consentTerms, consentDigitalStart, consentDigitalLoss)
	e.pay(num)
	number := e.one(`SELECT number FROM shop_invoices`)
	path := filepath.Join(e.m.d.DataDir, invoiceDir, number+".pdf")
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("Ablage: %v %v", st, err)
	}
	orig, _ := os.ReadFile(path)
	sum := e.one(`SELECT pdf_sha256 FROM shop_invoices`)
	if len(sum) != 64 {
		t.Fatal("Prüfsumme fehlt")
	}
	// Spätere Änderung der Betreiberangaben ändert den Beleg nicht.
	e.setOperator(true)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	b, _, err := e.m.invoicePDFBytes(context.Background(), 1)
	if err != nil || !bytes.Equal(b, orig) {
		t.Fatalf("nicht identisch wiederhergestellt: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Error("nicht erneut abgelegt")
	}
	// Keine öffentliche Route, kein Lösch-Pfad, fremde Bestellnummer → 404.
	for _, p := range []string{"/shop-invoices/" + number + ".pdf", "/" + invoiceDir + "/" + number + ".pdf"} {
		if w := e.shopper().do("GET", p, nil); w.Code == 200 {
			t.Errorf("öffentlich: %s", p)
		}
	}
	if w := e.adminDo("GET", "/admin/shop/orders/STX-0/beleg/1", core.RoleAdmin, nil, ""); w.Code != 404 {
		t.Errorf("fremde Bestellung: %d", w.Code)
	}
	if _, err := e.db.Exec(`DELETE FROM shop_orders WHERE number = ?`, num); err == nil {
		t.Error("Bestellung mit Rechnung löschbar")
	}
}

// ---------- R-WID-7: Erstattung per Klick ----------

type fakeStripeRefunds struct {
	keys  []string
	fail  bool
	calls int
}

func (f *fakeStripeRefunds) server(t *testing.T) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/refunds" {
			_, _ = w.Write([]byte(`{"id":"cs_test_1","url":"https://checkout.stripe.com/c/pay/cs_test_1"}`))
			return
		}
		f.calls++
		f.keys = append(f.keys, r.Header.Get("Idempotency-Key"))
		_, _ = io.Copy(io.Discard, r.Body)
		if f.fail {
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error","message":"Guthaben zu gering"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"re_1","status":"succeeded"}`))
	}))
}

func (e *coEnv) stripeOrder(t *testing.T, srv *httptest.Server, variant int64, qty string, consents ...string) string {
	t.Helper()
	ctx := context.Background()
	_ = e.st.Set(ctx, core.KeyStripeSecretKey, "sk_test_x")
	_ = e.st.Set(ctx, core.KeyStripeWebhookSecret, "whsec_x")
	e.m.stripeBase = srv.URL
	s := e.shopper()
	s.add(variant, qty)
	if w := s.order(s.review(input(map[string]string{"payment": "stripe"})), consents...); w.Code != http.StatusSeeOther {
		t.Fatalf("Stripe-Bestellung: %d", w.Code)
	}
	num := e.one(`SELECT number FROM shop_orders ORDER BY id DESC LIMIT 1`)
	total := e.one(`SELECT total_cents FROM shop_orders WHERE number = ?`, num)
	var amount int64
	_ = json.Unmarshal([]byte(total), &amount)
	if _, err := e.m.store.ApplyPayment(ctx, PaymentUpdate{Provider: "stripe", EventID: "evt_" + num, OrderNumber: num, PaymentRef: "cs_test_1",
		PaymentIntent: "pi_" + num, Status: PayPaid, Amount: Cents(amount), Currency: "EUR"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.issueDue(ctx, time.Now()); err != nil { // wie kickMail nach dem Webhook
		t.Fatal(err)
	}
	return num
}

func TestR_WID_7_RefundByClick(t *testing.T) {
	e := newCheckoutEnv(t).withAdmin()
	fs := &fakeStripeRefunds{}
	srv := fs.server(t)
	defer srv.Close()
	num := e.stripeOrder(t, srv, e.wine, "1", consentTerms, consentAge)
	// Widerruf zugeordnet (5.7).
	if code, _ := e.shopper().withdraw(withdrawForm("Anna Muster", num, "kunde@example.at")); code != 200 {
		t.Fatal("Widerruf")
	}
	e.ship(num, "")

	// Stripe lehnt ab → fehlgeschlagen, Meldung, Aufgabe.
	fs.fail = true
	f := url.Values{"qty-" + e.itemID(num, "W1"): {"1"}, "shipping": {"1"}, "mode": {refundStripe}, "reason": {"Widerruf"}}
	w := e.adminPost("/admin/shop/orders/"+num+"/refund", f)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Guthaben zu gering") {
		t.Fatalf("Fehler: %d", w.Code)
	}
	if e.one(`SELECT status FROM shop_refunds`) != "failed" || e.one(`SELECT COUNT(*) FROM shop_invoices WHERE kind = 'credit_note'`) != "0" {
		t.Fatal("Fehlschlag falsch verbucht")
	}
	tasks, _ := e.m.orderTasks(context.Background(), time.Now())
	if !hasTask(tasks, "Erstattung fehlgeschlagen") {
		t.Error("Aufgabe fehlt")
	}
	// Neue Erstattung gesperrt, solange eine offen ist.
	if w := e.adminPost("/admin/shop/orders/"+num+"/refund", f); w.Code != http.StatusConflict {
		t.Errorf("zweite Erstattung: %d", w.Code)
	}
	// Erneut versuchen: derselbe Idempotenzschlüssel → nie doppelt.
	fs.fail = false
	if w := e.adminPost("/admin/shop/orders/"+num+"/refund/1/retry", nil); w.Code != http.StatusSeeOther {
		t.Fatalf("retry: %d %s", w.Code, w.Body)
	}
	if fs.calls != 2 || fs.keys[0] != fs.keys[1] || fs.keys[0] != "refund-"+num+"-1" {
		t.Errorf("Idempotenz: %v", fs.keys)
	}
	if e.one(`SELECT status || '/' || provider_ref FROM shop_refunds`) != "done/re_1" ||
		e.one(`SELECT status FROM shop_orders WHERE number = ?`, num) != "refunded" {
		t.Error("nicht abgeschlossen")
	}
	// Vollständig erstattet → Widerruf „erstattet“, Korrektur ausgestellt.
	if e.one(`SELECT status FROM shop_withdrawals`) != "refunded" || e.one(`SELECT COUNT(*) FROM shop_invoices WHERE kind = 'credit_note'`) != "1" {
		t.Error("Widerruf/Korrektur")
	}
	// Webhook charge.refunded danach: keine Aufgabe „Erstattung erfassen“.
	total := e.one(`SELECT total_cents FROM shop_orders WHERE number = ?`, num)
	var amount int64
	_ = json.Unmarshal([]byte(total), &amount)
	_, _ = e.m.store.ApplyPayment(context.Background(), PaymentUpdate{Provider: "stripe", EventID: "evt_r", PaymentIntent: "pi_" + num,
		Status: PayRefunded, Amount: Cents(amount), Currency: "EUR"})
	tasks, _ = e.m.orderTasks(context.Background(), time.Now())
	if hasTask(tasks, "Erstattung erfassen") || hasTask(tasks, "Erstattung fehlgeschlagen") {
		t.Errorf("Aufgaben nach Erstattung: %v", tasks)
	}
	// Erneut versuchen auf erledigte Erstattung: kein weiterer Aufruf.
	if w := e.adminPost("/admin/shop/orders/"+num+"/refund/1/retry", nil); w.Code != http.StatusConflict || fs.calls != 2 {
		t.Errorf("retry erledigt: %d, Aufrufe %d", w.Code, fs.calls)
	}
}

// TestRefundCancelledAndExternal: Zahlung auf stornierte Bestellung → Aufgabe
// und Vollerstattung per Klick ohne Rechnung; außerhalb erstattet → Aufgabe
// „Erstattung erfassen“, nach dem Erfassen weg.
func TestRefundCancelledAndExternal(t *testing.T) {
	e := newCheckoutEnv(t).withAdmin()
	fs := &fakeStripeRefunds{}
	srv := fs.server(t)
	defer srv.Close()
	ctx := context.Background()

	_ = e.st.Set(ctx, core.KeyStripeSecretKey, "sk_test_x")
	_ = e.st.Set(ctx, core.KeyStripeWebhookSecret, "whsec_x")
	e.m.stripeBase = srv.URL
	s := e.shopper()
	s.add(e.ebook, "1")
	if w := s.order(s.review(input(map[string]string{"payment": "stripe"})), consentTerms, consentDigitalStart, consentDigitalLoss); w.Code != http.StatusSeeOther {
		t.Fatal(w.Code)
	}
	num := e.one(`SELECT number FROM shop_orders`)
	if w := e.adminPost("/admin/shop/orders/"+num+"/cancel", nil); w.Code != http.StatusSeeOther {
		t.Fatal("storno")
	}
	out, err := e.m.store.ApplyPayment(ctx, PaymentUpdate{Provider: "stripe", EventID: "evt_1", OrderNumber: num, PaymentIntent: "pi_c",
		Status: PayPaid, Amount: 990, Currency: "EUR"})
	if err != nil || out != OutcomeFlagged {
		t.Fatalf("%v %v", out, err)
	}
	tasks, _ := e.m.orderTasks(ctx, time.Now())
	if !hasTask(tasks, "Zahlung auf stornierte Bestellung") || e.one(`SELECT COUNT(*) FROM shop_download_grants`) != "0" {
		t.Fatal("Aufgabe fehlt oder Download freigegeben")
	}
	if b := e.adminDo("GET", "/admin/shop/orders/"+num, core.RoleAdmin, nil, "").Body.String(); !strings.Contains(b, "Zahlung erstatten") {
		t.Fatal("Button fehlt")
	}
	if w := e.adminPost("/admin/shop/orders/"+num+"/refund", url.Values{"all": {"1"}, "mode": {refundStripe}}); w.Code != http.StatusSeeOther {
		t.Fatalf("Zahlung erstatten: %d %s", w.Code, w.Body)
	}
	if fs.calls != 1 || e.one(`SELECT amount_cents FROM shop_refunds`) != "990" || e.one(`SELECT COUNT(*) FROM shop_invoices`) != "0" {
		t.Error("Vollerstattung ohne Rechnung erwartet")
	}
	if tasks, _ = e.m.orderTasks(ctx, time.Now()); hasTask(tasks, "Zahlung auf stornierte Bestellung") {
		t.Error("Aufgabe bleibt")
	}

	// Außerhalb erstattet (Stripe-Dashboard): 5,00 € von einer neuen Bestellung.
	num2 := e.stripeOrder(t, srv, e.ebook, "2", consentTerms, consentDigitalStart, consentDigitalLoss)
	_, _ = e.m.store.ApplyPayment(ctx, PaymentUpdate{Provider: "stripe", EventID: "evt_ext", PaymentIntent: "pi_" + num2,
		Status: PayPartiallyRefunded, Amount: 990, Currency: "EUR"})
	if tasks, _ = e.m.orderTasks(ctx, time.Now()); !hasTask(tasks, "Erstattung erfassen") {
		t.Fatal("Aufgabe „Erstattung erfassen“ fehlt")
	}
	calls := fs.calls
	if w := e.adminPost("/admin/shop/orders/"+num2+"/refund", url.Values{"qty-" + e.itemID(num2, "E1"): {"1"}, "mode": {refundRecord}}); w.Code != http.StatusSeeOther {
		t.Fatalf("erfassen: %d %s", w.Code, w.Body)
	}
	if fs.calls != calls {
		t.Error("„Nur erfassen“ hat Stripe aufgerufen")
	}
	if tasks, _ = e.m.orderTasks(ctx, time.Now()); hasTask(tasks, "Erstattung erfassen") {
		t.Error("Aufgabe bleibt nach dem Erfassen")
	}
	if e.one(`SELECT COUNT(*) FROM shop_invoices WHERE kind = 'credit_note'`) != "1" {
		t.Error("Korrektur zur Download-Rechnung fehlt")
	}
	// Rest ebenfalls außerhalb erstattet → Status „erstattet“, Erfassen bleibt möglich.
	_, _ = e.m.store.ApplyPayment(ctx, PaymentUpdate{Provider: "stripe", EventID: "evt_ext2", PaymentIntent: "pi_" + num2,
		Status: PayRefunded, Amount: 1980, Currency: "EUR"})
	if w := e.adminPost("/admin/shop/orders/"+num2+"/refund", url.Values{"qty-" + e.itemID(num2, "E1"): {"1"}, "mode": {refundRecord}}); w.Code != http.StatusSeeOther {
		t.Fatalf("Rest erfassen: %d %s", w.Code, w.Body)
	}
	if tasks, _ = e.m.orderTasks(ctx, time.Now()); hasTask(tasks, "Erstattung erfassen") || fs.calls != calls {
		t.Error("nach vollständigem Erfassen")
	}
}

// ---------- R-STE-2: OSS mindert um Erstattungen ----------

func TestR_STE_2_OSSRefunds(t *testing.T) {
	db := newShopDB(t)
	ctx := context.Background()
	de19 := TaxKey{"DE", "DE", 1900}
	paidOrder(t, db, "A", "2026-10-02 08:00:00", TaxLine{de19, 11900, 1900}) // Q4
	paidOrder(t, db, "B", "2026-08-10 08:00:00", TaxLine{de19, 5950, 950})   // Q3
	refund := func(number, doneAt string, gross, tax int64) {
		t.Helper()
		res, err := db.Exec(`INSERT INTO shop_refunds (order_id, status, mode, amount_cents, done_at)
			SELECT id, 'done', 'record', ?, ? FROM shop_orders WHERE number = ?`, gross, doneAt, number)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		if _, err := db.Exec(`INSERT INTO shop_refund_taxes VALUES (?, 'DE', 'DE', 1900, ?, ?)`, id, gross, tax); err != nil {
			t.Fatal(err)
		}
	}
	refund("A", "2026-11-01 08:00:00", 5950, 950) // gleiches Quartal → Zeile netto
	refund("B", "2026-10-20 08:00:00", 1190, 190) // Q3-Zahlung → Berichtigung
	refund("B", "2027-01-05 08:00:00", 1190, 190) // nächstes Jahr – nicht in Q4

	rep, err := ossRows(ctx, db, "AT", 2026, 4)
	if err != nil {
		t.Fatal(err)
	}
	want := "Mitgliedstaat;Steuersatz;Netto;USt\r\n" +
		"DE;19,00;50,00;9,50\r\n" +
		"\r\nBerichtigungen früherer Zeiträume\r\n" +
		"Mitgliedstaat;Zeitraum;Steuersatz;Netto;USt\r\n" +
		"DE;2026-Q3;19,00;-10,00;-1,90\r\n"
	if got := ossCSV(rep); got != want {
		t.Errorf("CSV:\n%q\nwant\n%q", got, want)
	}
	// Schwelle 2026: 100 + 50 − 50 − 10 = 90 netto.
	if net, err := crossBorderNet(ctx, db, "AT", 2026); err != nil || net != 9000 {
		t.Errorf("Schwelle: %d %v", net, err)
	}
}
