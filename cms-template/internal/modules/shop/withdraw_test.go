package shop

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Abnahme Session 5.7: Widerrufsbutton nach § 13a FAGG (R-WID-1…7).

// withdraw schickt das Formular als Gast (eigene Cookies, ohne Login).
func (s *shopper) withdraw(f url.Values) (int, string) {
	s.e.t.Helper()
	if s.csrf() == "" {
		s.do("GET", core.PathWithdraw, nil)
	}
	if f.Get("csrf") == "" {
		f.Set("csrf", s.csrf())
	}
	w := s.do("POST", core.PathWithdraw, f)
	return w.Code, w.Body.String()
}

func withdrawForm(name, order, email string) url.Values {
	return url.Values{"name": {name}, "order": {order}, "email": {email}}
}

func TestR_WID_1_LinkInMailAndPage(t *testing.T) {
	e := newCheckoutEnv(t)
	// Pflicht-Hook im Footer prüft core (TestR_IMP_2_FooterHook): hervorgehobener
	// Link auf jeder Seite. Hier: die Seite dahinter und der Link in jeder Bestellmail.
	w := e.shopper().do("GET", core.PathWithdraw, nil)
	if b := w.Body.String(); w.Code != 200 || !strings.Contains(b, "<h1>"+core.TextWithdraw+"</h1>") || !strings.Contains(b, `class="stx-withdraw" href="`+core.PathWithdraw+`"`) {
		t.Fatalf("Widerrufsseite: %d\n%s", w.Code, b)
	}
	e.placeOrder(e.bread, "1", consentTerms)
	if !strings.Contains(e.mail.sent[0].Text, "https://huber.example"+core.PathWithdraw) {
		t.Error("Bestellmail ohne Link „Vertrag widerrufen“")
	}
	// Auch bei gesperrter Kasse (Bereitschaft rot) bleibt der Widerruf möglich.
	e.lp.published = false
	if code, _ := e.shopper().withdraw(withdrawForm("Eva Muster", "STX-1", "eva@example.at")); code != 200 {
		t.Errorf("Widerruf bei gesperrter Kasse: %d", code)
	}
}

func TestR_WID_2_NoLogin(t *testing.T) {
	e := newCheckoutEnv(t)
	num := e.placeOrder(e.bread, "1", consentTerms)
	guest := e.shopper() // neue Sitzung, kein Login, kein Warenkorb
	code, body := guest.withdraw(withdrawForm("Eva Muster", num, "kunde@example.at"))
	if code != 200 || !strings.Contains(body, "bei uns eingegangen") {
		t.Fatalf("Gast-Widerruf: %d\n%s", code, body)
	}
	if got := e.one(`SELECT o.number FROM shop_withdrawals w JOIN shop_orders o ON o.id = w.order_id`); got != num {
		t.Errorf("nicht der Bestellung zugeordnet: %q", got)
	}
}

func TestR_WID_3_OnlyRequiredFields(t *testing.T) {
	e := newCheckoutEnv(t)
	b := e.shopper().do("GET", core.PathWithdraw, nil).Body.String()
	form := b[strings.Index(b, "<form"):strings.Index(b, "</form>")]
	required := regexp.MustCompile(`name="([a-z]+)"[^>]*\brequired\b`).FindAllStringSubmatch(form, -1)
	var names []string
	for _, m := range required {
		names = append(names, m[1])
	}
	if strings.Join(names, ",") != "name,order,email" {
		t.Errorf("Pflichtfelder: %v", names)
	}
	fields := regexp.MustCompile(`<(?:input|textarea|select)[^>]*name="([a-z_]+)"`).FindAllStringSubmatch(form, -1)
	var all []string
	for _, m := range fields {
		all = append(all, m[1])
	}
	if strings.Join(all, ",") != "csrf,name,order,email,items,reason" {
		t.Errorf("Felder: %v", all)
	}
	if strings.Contains(form, `type="checkbox"`) {
		t.Error("Checkbox im Widerrufsformular")
	}
	// Fehlende Pflichtangaben: nichts gespeichert, Meldung mit aria-describedby.
	for _, tc := range []struct {
		name string
		f    url.Values
	}{
		{"ohne Name", withdrawForm("", "STX-1", "a@example.at")},
		{"ohne Bestellnummer", withdrawForm("Eva", " ", "a@example.at")},
		{"ungültige E-Mail", withdrawForm("Eva", "STX-1", "kein-at")},
	} {
		code, body := e.shopper().withdraw(tc.f)
		if code != http.StatusUnprocessableEntity || !strings.Contains(body, `role="alert" id="withdraw-error"`) || !strings.Contains(body, `aria-invalid="true"`) {
			t.Errorf("%s: %d", tc.name, code)
		}
	}
	if n := e.one(`SELECT COUNT(*) FROM shop_withdrawals`); n != "0" {
		t.Errorf("unvollständige Erklärungen gespeichert: %s", n)
	}
	// Teilwiderruf und Grund sind freiwillig und werden gespeichert.
	f := withdrawForm("Eva", "stx-1", "a@example.at")
	f.Set("items", "Brot\r\nWein")
	f.Set("reason", "zu viel bestellt")
	if code, body := e.shopper().withdraw(f); code != 200 || !strings.Contains(body, "Brot\nWein") {
		t.Fatalf("Teilwiderruf: %d\n%s", code, body)
	}
	if got := e.one(`SELECT order_ref || '|' || items_text || '|' || reason FROM shop_withdrawals`); got != "STX-1|Brot\nWein|zu viel bestellt" {
		t.Errorf("gespeichert: %q", got)
	}
}

func TestR_WID_4_ButtonText(t *testing.T) {
	if TextWithdrawConfirm != "Widerruf bestätigen" {
		t.Fatalf("Konstante geändert: %q", TextWithdrawConfirm)
	}
	e := newCheckoutEnv(t)
	b := e.shopper().do("GET", core.PathWithdraw, nil).Body.String()
	buttons := regexp.MustCompile(`<button[^>]*>([^<]*)</button>`).FindAllStringSubmatch(b[strings.Index(b, "<form"):], -1)
	if len(buttons) == 0 || buttons[0][1] != "Widerruf bestätigen" {
		t.Errorf("Button: %v", buttons)
	}
}

func TestR_WID_5_ImmediateNeutralReceipt(t *testing.T) {
	e := newCheckoutEnv(t)
	num := e.placeOrder(e.bread, "1", consentTerms)
	e.mail.sent = nil
	before := time.Now().UTC().Add(-time.Second)

	// Passende Bestellung
	code, ok := e.shopper().withdraw(withdrawForm("Eva Muster", num, "Kunde@Example.at"))
	// Nicht passende E-Mail: gleiche Antwort, keine Auskunft
	code2, other := e.shopper().withdraw(withdrawForm("Eva Muster", num, "fremd@example.at"))
	if code != 200 || code2 != 200 {
		t.Fatalf("Status %d/%d", code, code2)
	}
	date := regexp.MustCompile(`am (\d\d\.\d\d\.\d{4}) um (\d\d:\d\d:\d\d) Uhr \((MEZ|MESZ)\)`)
	if !date.MatchString(ok) || !date.MatchString(other) {
		t.Fatalf("Eingang ohne Datum und Uhrzeit:\n%s", ok)
	}
	strip := func(s string) string {
		s = date.ReplaceAllString(s, "")
		return strings.NewReplacer("Kunde@Example.at", "X", "fremd@example.at", "X").Replace(s)
	}
	if strip(ok) != strip(other) {
		t.Error("Antwort verrät, ob Bestellnummer und E-Mail zusammenpassen")
	}
	for _, want := range []string{TextWithdrawStatement, "Eva Muster", num, "gesamter Vertrag", "nicht angegeben"} {
		if !strings.Contains(ok, want) {
			t.Errorf("Seite ohne %q", want)
		}
	}
	if got := e.one(`SELECT group_concat(x) FROM (SELECT CASE WHEN order_id IS NULL THEN 'ohne' ELSE 'mit' END AS x FROM shop_withdrawals ORDER BY id)`); got != "mit,ohne" {
		t.Errorf("Zuordnung: %s", got)
	}
	at := e.one(`SELECT received_at FROM shop_withdrawals ORDER BY id LIMIT 1`)
	if ts, err := time.Parse(historyLayout, at); err != nil || ts.Before(before) || ts.After(time.Now().UTC()) {
		t.Errorf("Eingangszeit %q", at)
	}

	// Mails sofort (nach der Antwort derselben Anfrage): je Erklärung Bestätigung + Betreiber.
	var receipts, notices []core.Message
	for _, m := range e.mail.sent {
		switch m.To {
		case "office@huber.example":
			notices = append(notices, m)
		default:
			receipts = append(receipts, m)
		}
	}
	if len(receipts) != 2 || len(notices) != 2 {
		t.Fatalf("Mails: %d Bestätigungen, %d Hinweise", len(receipts), len(notices))
	}
	if receipts[0].To != "Kunde@Example.at" || receipts[1].To != "fremd@example.at" || receipts[0].Subject != mailSubjectWithdrawalReceipt {
		t.Errorf("Empfänger/Betreff: %q %q %q", receipts[0].To, receipts[1].To, receipts[0].Subject)
	}
	for _, r := range receipts {
		if !date.MatchString(r.Text) || !strings.Contains(r.Text, TextWithdrawStatement) || !strings.Contains(r.Text, "Bestellnummer: "+num) ||
			!strings.Contains(r.Text, "UID: ATU12345678") {
			t.Errorf("Bestätigung unvollständig:\n%s", r.Text)
		}
	}
	if strip(receipts[0].Text) != strip(receipts[1].Text) {
		t.Error("Bestätigungsmail verrät, ob die Bestellung passt")
	}
	if !strings.Contains(notices[0].Text, "passen zur Bestellung "+num) || !strings.Contains(notices[1].Text, "passen zu keiner Bestellung") ||
		!strings.Contains(notices[0].Text, "https://huber.example"+pathWithdrawals+"/") {
		t.Errorf("Betreiber-Hinweis:\n%s\n---\n%s", notices[0].Text, notices[1].Text)
	}
	if !strings.Contains(e.one(`SELECT group_concat(data) FROM shop_order_events WHERE kind = 'withdrawal'`), "Widerruf eingegangen (W-") {
		t.Error("kein Ereignis an der Bestellung")
	}
}

func TestR_WID_6_DeadlinePrerequisites(t *testing.T) {
	// Fehlt die Widerrufsbelehrung, verlängert sich die Frist um 12 Monate –
	// deshalb sperrt die Bereitschaftsprüfung die Kasse (R-SYS-1).
	e := newCheckoutEnv(t)
	e.lp.published = false
	issues, err := core.LegalGaps(context.Background(), e.lp, true)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, i := range issues {
		texts = append(texts, i.Text)
	}
	if all := strings.Join(texts, "|"); !strings.Contains(all, "Widerrufsbelehrung") || !strings.Contains(all, "Muster-Widerrufsformular") {
		t.Errorf("Bereitschaft ohne Widerrufsbelehrung/Formular: %v", texts)
	}
	s := e.shopper()
	s.add(e.bread, "1")
	if w := s.do("POST", pathCheckout, input(nil)); w.Code != http.StatusServiceUnavailable {
		t.Errorf("Kasse ohne veröffentlichte Belehrung: %d", w.Code)
	}
}

func TestR_WID_7_AdminInbox(t *testing.T) {
	e := newCheckoutEnv(t)
	ctx := context.Background()
	num := e.placeOrder(e.bread, "1", consentTerms)
	if code, _ := e.shopper().withdraw(withdrawForm("Eva Muster", num, "kunde@example.at")); code != 200 {
		t.Fatal(code)
	}
	if code, _ := e.shopper().withdraw(withdrawForm("Max Fremd", "STX-9", "max@example.at")); code != 200 {
		t.Fatal(code)
	}
	e.mail.sent = nil
	admin := newTaxEnv(t, e.db)

	// Liste mit Badge, Aufgabe und Reitern
	w := admin.do("GET", pathWithdrawals, nil)
	if b := w.Body.String(); w.Code != 200 || !strings.Contains(b, "W-1") || !strings.Contains(b, "W-2") || !strings.Contains(b, "nicht zugeordnet") {
		t.Fatalf("Liste: %d\n%s", w.Code, b)
	}
	badges, _ := e.m.NavBadges(core.WithUser(ctx, 1, core.RoleAdmin))
	if badges[pathWithdrawals] != "2 neu" {
		t.Errorf("Badge: %v", badges)
	}
	tasks, _ := e.m.Tasks(ctx, core.RoleAdmin)
	if !hasTask(tasks, "Neuer Widerruf") {
		t.Errorf("Aufgaben: %v", tasks)
	}
	// Detail: Erklärung, Bestellung, Frist; Bestellung zeigt den Widerruf.
	b := admin.do("GET", pathWithdrawals+"/1", nil).Body.String()
	for _, want := range []string{"Eva Muster", num, "Rückzahlung spätestens bis", "gesamter Vertrag"} {
		if !strings.Contains(b, want) {
			t.Errorf("Detail ohne %q", want)
		}
	}
	if b := admin.do("GET", pathOrders+"/"+num, nil).Body.String(); !strings.Contains(b, `href="/admin/shop/widerrufe/1"`) {
		t.Error("Bestellung ohne Hinweis auf den Widerruf")
	}

	// Ablehnen nur mit Begründung
	if w := admin.do("POST", pathWithdrawals+"/2/status", url.Values{"status": {"rejected"}}); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("Ablehnung ohne Begründung: %d", w.Code)
	}
	if w := admin.do("POST", pathWithdrawals+"/2/status", url.Values{"status": {"rejected"}, "note": {"Frist abgelaufen"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("Ablehnen: %d %s", w.Code, w.Body)
	}
	if w := admin.do("POST", pathWithdrawals+"/1/status", url.Values{"status": {"bogus"}}); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("unbekannter Status: %d", w.Code)
	}
	for _, st := range []string{"checked", "goods_received", "refunded"} {
		if w := admin.do("POST", pathWithdrawals+"/1/status", url.Values{"status": {st}}); w.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d", st, w.Code)
		}
	}
	if got := e.one(`SELECT group_concat(status) FROM (SELECT status FROM shop_withdrawals ORDER BY id)`); got != "refunded,rejected" {
		t.Errorf("Status: %s", got)
	}
	if ev := e.one(`SELECT group_concat(data, '|') FROM shop_withdrawal_events WHERE withdrawal_id = 2`); !strings.Contains(ev, "abgelehnt – unwirksam – Frist abgelaufen") {
		t.Errorf("Verlauf: %s", ev)
	}

	// Mitteilung an den Kunden
	if w := admin.do("POST", pathWithdrawals+"/2/nachricht", url.Values{"body": {" "}}); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("leere Mitteilung: %d", w.Code)
	}
	if w := admin.do("POST", pathWithdrawals+"/2/nachricht", url.Values{"body": {"Die Widerrufsfrist war bereits abgelaufen."}}); w.Code != http.StatusSeeOther {
		t.Fatalf("Mitteilung: %d", w.Code)
	}
	if n, err := e.m.flushOutbox(ctx, 10, time.Now()); err != nil || n != 1 {
		t.Fatalf("Mitteilung gesendet: %d %v", n, err)
	}
	if m := e.mail.sent[0]; m.To != "max@example.at" || !strings.Contains(m.Text, "Die Widerrufsfrist war bereits abgelaufen.") || !strings.Contains(m.Subject, "STX-9") {
		t.Errorf("Mitteilung: %+v", m)
	}

	// Zuordnung: unbekannte Nummer, dann passende, dann lösen.
	if w := admin.do("POST", pathWithdrawals+"/2/bestellung", url.Values{"number": {"STX-0"}}); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("unbekannte Bestellung: %d", w.Code)
	}
	if w := admin.do("POST", pathWithdrawals+"/2/bestellung", url.Values{"number": {strings.ToLower(num)}}); w.Code != http.StatusSeeOther {
		t.Fatalf("zuordnen: %d", w.Code)
	}
	if got := e.one(`SELECT COUNT(*) FROM shop_withdrawals WHERE order_id IS NOT NULL`); got != "2" {
		t.Errorf("zugeordnet: %s", got)
	}
	if w := admin.do("POST", pathWithdrawals+"/2/bestellung", url.Values{"number": {""}}); w.Code != http.StatusSeeOther {
		t.Fatalf("lösen: %d", w.Code)
	}
	if w := admin.do("GET", pathWithdrawals+"/99", nil); w.Code != http.StatusNotFound {
		t.Errorf("unbekannter Widerruf: %d", w.Code)
	}
	if w := admin.do("POST", pathWithdrawals+"/99/status", url.Values{"status": {"checked"}}); w.Code != http.StatusNotFound {
		t.Errorf("unbekannter Widerruf ändern: %d", w.Code)
	}
}

func TestWithdrawRateLimit(t *testing.T) {
	e := newCheckoutEnv(t)
	// Je E-Mail-Adresse höchstens 3 Bestätigungen pro Tag – danach gespeichert, ohne Mail.
	for i := 0; i < withdrawMailPerEmail+1; i++ {
		code, body := e.shopper().withdraw(withdrawForm("Eva", "STX-1", "opfer@example.at"))
		if code != 200 {
			t.Fatalf("%d: %d", i, code)
		}
		if skipped := strings.Contains(body, "keine weitere Bestätigungsmail"); skipped != (i == withdrawMailPerEmail) {
			t.Errorf("%d: Hinweis ohne Mail = %v", i, skipped)
		}
	}
	if got := e.one(`SELECT COUNT(*) || '/' || SUM(mail_skipped) FROM shop_withdrawals`); got != "4/1" {
		t.Errorf("gespeichert/ohne Mail: %s", got)
	}
	if got := e.one(`SELECT COUNT(*) FROM shop_mail_outbox WHERE kind = ?`, mailWithdrawalReceipt); got != "3" {
		t.Errorf("Bestätigungen: %s", got)
	}
	if strings.Contains(e.one(`SELECT group_concat(ip_hash) FROM shop_withdrawals`), "192.0.2") {
		t.Error("IP im Klartext gespeichert")
	}
	// Nachträglich aus dem Admin senden
	admin := newTaxEnv(t, e.db)
	id := e.one(`SELECT id FROM shop_withdrawals WHERE mail_skipped = 1`)
	if w := admin.do("POST", pathWithdrawals+"/"+id+"/bestaetigung", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("Bestätigung nachsenden: %d", w.Code)
	}
	if w := admin.do("POST", pathWithdrawals+"/"+id+"/bestaetigung", url.Values{}); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("doppelt nachsenden: %d", w.Code)
	}

	// Je IP höchstens 10 Mails pro Stunde; über 100 Erklärungen pro Stunde abgewiesen.
	ip := e.one(`SELECT ip_hash FROM shop_withdrawals LIMIT 1`)
	now := time.Now().UTC().Format(historyLayout)
	for i := 0; i < withdrawHardPerIP; i++ {
		e.exec(`INSERT INTO shop_withdrawals (received_at, name, order_ref, email, ip_hash) VALUES (?, 'x', 'x', ?, ?)`,
			now, "a"+itoa64(int64(i))+"@example.at", ip)
	}
	code, body := e.shopper().withdraw(withdrawForm("Eva", "STX-1", "neu@example.at"))
	if code != http.StatusTooManyRequests || !strings.Contains(body, "Impressum") {
		t.Errorf("Flut: %d", code)
	}
}

func TestWithdrawCSRF(t *testing.T) {
	e := newCheckoutEnv(t)
	s := e.shopper()
	s.do("GET", core.PathWithdraw, nil)
	f := withdrawForm("Eva", "STX-1", "a@example.at")
	f.Set("csrf", strings.Repeat("0", 32))
	if code, _ := s.withdraw(f); code != http.StatusForbidden {
		t.Errorf("falsches Token: %d", code)
	}
	if n := e.one(`SELECT COUNT(*) FROM shop_withdrawals`); n != "0" {
		t.Error("ohne gültiges Token gespeichert")
	}
}

func TestWithdrawMailRetry(t *testing.T) {
	e := newCheckoutEnv(t)
	e.mail.fail = 100
	if code, _ := e.shopper().withdraw(withdrawForm("Eva", "STX-1", "a@example.at")); code != 200 {
		t.Fatal(code)
	}
	if st := e.one(`SELECT group_concat(s) FROM (SELECT status || attempts AS s FROM shop_mail_outbox ORDER BY id)`); st != "pending1,pending1" {
		t.Errorf("nach Fehlschlag: %s", st)
	}
	e.exec(`UPDATE shop_mail_outbox SET attempts = ?, next_at = '2000-01-01 00:00:00'`, outboxMaxAttempts-1)
	if _, err := e.m.flushOutbox(context.Background(), 10, time.Now()); err != nil {
		t.Fatal(err)
	}
	tasks, _ := e.m.Tasks(context.Background(), core.RoleAdmin)
	if !hasTask(tasks, "Widerrufsmail nicht gesendet") || hasTask(tasks, "Bestellmail nicht gesendet") {
		t.Errorf("Aufgaben: %v", tasks)
	}
	if strings.Contains(e.one(`SELECT group_concat(last_error) FROM shop_mail_outbox`), "@") {
		t.Error("Adresse im Fehler")
	}
}

func TestViennaTime(t *testing.T) {
	for _, tc := range []struct {
		utc  time.Time
		want string
	}{
		{time.Date(2026, 12, 9, 13, 32, 5, 0, time.UTC), "09.12.2026 14:32:05 MEZ"},
		{time.Date(2026, 3, 29, 0, 59, 59, 0, time.UTC), "29.03.2026 01:59:59 MEZ"},
		{time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC), "29.03.2026 03:00:00 MESZ"},
		{time.Date(2026, 10, 25, 0, 59, 59, 0, time.UTC), "25.10.2026 02:59:59 MESZ"},
		{time.Date(2026, 10, 25, 1, 0, 0, 0, time.UTC), "25.10.2026 02:00:00 MEZ"},
		{time.Date(2027, 3, 28, 1, 0, 0, 0, time.UTC), "28.03.2027 03:00:00 MESZ"},
	} {
		if got := adminLocal(tc.utc); got != tc.want {
			t.Errorf("%v: %s, erwartet %s", tc.utc, got, tc.want)
		}
	}
}
