package shop

import (
	"bytes"
	"compress/zlib"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
	"github.com/julianirmler/styrixa-cms/internal/pdf"
)

// Abnahme Session 5.6: Bestellbestätigung auf dauerhaftem Datenträger
// (R-BEST-1…3, R-LBL-3, R-IMP-3), Mail-Warteschlange, Download-Links.

// pdfDoc entpackt die Inhalts-Streams eines PDFs: Text (WinAnsi-Bytes der
// Tj-Operatoren, mit Leerzeichen verbunden) und Anzahl der Bilder.
type pdfDoc struct {
	text   []byte
	images int
	links  []string
}

var (
	reStream = regexp.MustCompile(`(?s)/Filter /FlateDecode[^>]*>>\nstream\n(.*?)\nendstream`)
	reTj     = regexp.MustCompile(`(?s)\(((?:\\.|[^\\)])*)\) Tj`)
	reURI    = regexp.MustCompile(`/URI \(([^)]*)\)`)
)

func readPDF(t *testing.T, b []byte) pdfDoc {
	t.Helper()
	if !bytes.HasPrefix(b, []byte("%PDF-")) || !bytes.Contains(b, []byte("%%EOF")) {
		t.Fatal("kein PDF")
	}
	var d pdfDoc
	for _, m := range reStream.FindAllSubmatch(b, -1) {
		zr, err := zlib.NewReader(bytes.NewReader(m[1]))
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(zr)
		if err != nil {
			t.Fatal(err)
		}
		for _, tj := range reTj.FindAllSubmatch(raw, -1) {
			s := tj[1]
			s = bytes.ReplaceAll(s, []byte(`\(`), []byte("("))
			s = bytes.ReplaceAll(s, []byte(`\)`), []byte(")"))
			s = bytes.ReplaceAll(s, []byte(`\\`), []byte(`\`))
			d.text = append(append(d.text, s...), ' ')
		}
	}
	d.images = bytes.Count(b, []byte("/Subtype /Image"))
	for _, m := range reURI.FindAllSubmatch(b, -1) {
		d.links = append(d.links, string(m[1]))
	}
	return d
}

// has prüft, ob s (als WinAnsi kodiert) im Text vorkommt.
func (d pdfDoc) has(s string) bool { return bytes.Contains(d.text, pdf.Encode(s)) }

func (d pdfDoc) link(u string) bool {
	for _, l := range d.links {
		if l == u {
			return true
		}
	}
	return false
}

func (e *coEnv) orderID(number string) int64 {
	id, _ := strconv.ParseInt(e.one(`SELECT id FROM shop_orders WHERE number = ?`, number), 10, 64)
	return id
}

// labelJPEGBytes erzeugt ein JPEG im Seitenverhältnis des Garantielabels.
func labelJPEGBytes(t *testing.T, w int) []byte {
	t.Helper()
	h := int(float64(w)*labelAspect + 0.5)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y += 7 {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{0, 51, 153, 255})
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// adminDo schickt eine Admin-Anfrage mit Rolle direkt an den Shop-Mux.
func (e *coEnv) adminDo(method, path, role string, body io.Reader, ctype string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, body)
	if ctype != "" {
		r.Header.Set("Content-Type", ctype)
	}
	r = r.WithContext(core.WithUser(r.Context(), 1, role))
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, r)
	return w
}

// watch legt ein Produkt mit Herstellergarantie 3 Jahre an (Garantielabel).
func (e *coEnv) watch() (productID, variantID int64) {
	productID = e.prod("uhr", TypePhysical, map[string]any{"warranty_months": 36, "warranty_brand": "Zeitwerk", "warranty_model": "ZW-3"})
	return productID, e.variant(productID, "U1", 19900, map[string]any{"track_stock": 0})
}

func TestR_BEST_1_ConfirmationDocuments(t *testing.T) {
	e := newCheckoutEnv(t)
	ctx := context.Background()
	num := e.placeOrder(e.wine, "1", consentTerms, consentAge)

	// Vorkasse: Bestätigung sofort (nach der Antwort), mit PDF-Anhang.
	if len(e.mail.sent) != 1 {
		t.Fatalf("Mails: %d", len(e.mail.sent))
	}
	msg := e.mail.sent[0]
	if msg.To != "kunde@example.at" || msg.Subject != mailSubjectConfirmation+num || len(msg.Attachments) != 1 ||
		msg.Attachments[0].Name != "Vertragsunterlagen-"+num+".pdf" || msg.Attachments[0].ContentType != "application/pdf" {
		t.Fatalf("Mail: %q %q %+v", msg.To, msg.Subject, len(msg.Attachments))
	}
	if e.one(`SELECT status FROM shop_mail_outbox`) != "sent" || !strings.Contains(e.one(`SELECT group_concat(data) FROM shop_order_events WHERE kind = 'mail'`), "Bestellbestätigung gesendet") {
		t.Error("Warteschlange/Verlauf nicht aktualisiert")
	}
	for _, want := range []string{num, "Vorkasse", "AT61 1904 3002 3457 3201", "Verwendungszweck: " + num, core.TextWithdraw,
		"https://huber.example" + core.PathWithdraw, TextInclVAT, "Lieferzeit: 3 Werktage"} {
		if !strings.Contains(msg.Text, want) {
			t.Errorf("Mailtext ohne %q", want)
		}
	}
	doc := readPDF(t, msg.Attachments[0].Data)
	for _, want := range []string{textContractTitle, num, "Produkt wein", "0,75 l", "Verkäufer", "Huber GmbH", "Kunde",
		"Fassung 1", "Text der Fassung 1 & Gültigkeit", textLegalVersion, "Gesamtbetrag", "Lieferzeit: 3 Werktage"} {
		if !doc.has(want) {
			t.Errorf("PDF ohne %q", want)
		}
	}
	if !doc.link("https://huber.example" + core.PathWithdraw) {
		t.Error("PDF ohne Link „Vertrag widerrufen“")
	}

	// Rechtstexte in der Fassung der Bestellung – auch nach späterer Änderung.
	e.lp.rev = 2
	again, _, err := e.m.orderMail(ctx, e.orderID(num), mailConfirmation)
	if err != nil {
		t.Fatal(err)
	}
	doc = readPDF(t, again.Attachments[0].Data)
	if !doc.has("Fassung 1") || doc.has("Fassung 2") {
		t.Error("PDF enthält nicht die Fassung zum Bestellzeitpunkt")
	}
	// Drei Rechtstexte (AGB, Widerrufsbelehrung, Muster-Formular).
	if n := bytes.Count(doc.text, pdf.Encode(textLegalVersion)); n != len(contractLegal) {
		t.Errorf("Rechtstexte im PDF: %d", n)
	}
}

func TestR_BEST_2_ConsentsInConfirmation(t *testing.T) {
	e := newCheckoutEnv(t)
	num := e.placeOrder(e.wine, "1", consentTerms, consentAge)
	doc := readPDF(t, e.mail.sent[0].Attachments[0].Data)
	if !doc.has("Ihre Erklärungen bei der Bestellung") {
		t.Fatal("Abschnitt Erklärungen fehlt")
	}
	rows, err := e.db.Query(`SELECT text, given_at FROM shop_order_consents WHERE order_id = ?`, e.orderID(num))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var text, at string
		_ = rows.Scan(&text, &at)
		n++
		// Wortlaut kann umbrochen sein – Anfang und Zeitstempel prüfen.
		if words := strings.Fields(text); !doc.has(strings.Join(words[:min(4, len(words))], " ")) {
			t.Errorf("Zustimmung fehlt: %q", text)
		}
		if !doc.has("abgegeben am " + consentTime(at)) {
			t.Errorf("Zeitstempel fehlt: %s", at)
		}
	}
	if n != 2 {
		t.Errorf("Zustimmungen: %d", n)
	}
}

func TestR_BEST_3_LabelsInConfirmation(t *testing.T) {
	e := newCheckoutEnv(t)
	pid, uhr := e.watch()
	// Browser lädt das Label-JPEG hoch (Admin, Rolle Editor).
	src := url.QueryEscape("3|Zeitwerk|ZW-3")
	if w := e.adminDo("POST", "/admin/shop/products/"+itoa64(pid)+"/garantielabel?src="+src, core.RoleEditor,
		bytes.NewReader(labelJPEGBytes(t, 1400)), "image/jpeg"); w.Code != http.StatusOK {
		t.Fatalf("Label-Upload: %d %s", w.Code, w.Body)
	}
	sum := e.one(`SELECT label_jpeg FROM shop_products WHERE id = ?`, pid)
	if fi, err := os.Stat(filepath.Join(e.m.d.DataDir, labelDir, sum+".jpg")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("Label-Datei: %v", err)
	}
	num := e.placeOrder(uhr, "1", consentTerms)
	if e.one(`SELECT label_jpeg FROM shop_order_items WHERE order_id = ?`, e.orderID(num)) != sum {
		t.Error("Label nicht im Positions-Snapshot")
	}
	doc := readPDF(t, e.mail.sent[0].Attachments[0].Data)
	// Gewährleistungshinweis (JPG der Kommission) + Garantielabel = 2 Bilder
	if doc.images != 2 || !doc.link(urlGuaranteeInfo) || !doc.link(urlCommercialGuara) || !doc.has("EU-Garantielabel: Produkt uhr") {
		t.Errorf("Labels im PDF: %d Bilder, Links %v", doc.images, doc.links)
	}
	// Nur Ware ohne Garantie > 2 Jahre: nur der Hinweis, kein Garantielabel.
	e.mail.sent = nil
	e.placeOrder(e.bread, "1", consentTerms)
	doc = readPDF(t, e.mail.sent[0].Attachments[0].Data)
	if doc.images != 1 || !doc.link(urlGuaranteeInfo) || doc.link(urlCommercialGuara) {
		t.Errorf("ohne Garantie: %d Bilder, Links %v", doc.images, doc.links)
	}
	// Nur Download: weder Hinweis noch Label.
	e.mail.sent = nil
	e.placeOrder(e.ebook, "1", consentTerms, consentDigitalStart, consentDigitalLoss)
	doc = readPDF(t, e.mail.sent[0].Attachments[0].Data)
	if doc.images != 0 || doc.link(urlGuaranteeInfo) {
		t.Errorf("Download: %d Bilder", doc.images)
	}
	// Fehlt das Bild (z. B. Garantie geändert), steht ein Text-Ersatz mit Link im PDF.
	e.exec(`UPDATE shop_products SET warranty_months = 48 WHERE id = ?`, pid)
	e.mail.sent = nil
	e.placeOrder(uhr, "1", consentTerms)
	doc = readPDF(t, e.mail.sent[0].Attachments[0].Data)
	if doc.images != 1 || !doc.has(textLabelMissing) || !doc.has("Herstellergarantie 4 Jahre") || !doc.link(urlCommercialGuara) {
		t.Errorf("Text-Ersatz: %d Bilder", doc.images)
	}
}

func TestR_LBL_3_LabelsInMail(t *testing.T) {
	e := newCheckoutEnv(t)
	_, uhr := e.watch()
	e.placeOrder(uhr, "1", consentTerms)
	text := e.mail.sent[0].Text
	for _, want := range []string{textGuaranteeLink, urlGuaranteeInfo, textCommercialLink, urlCommercialGuara, "EU-Garantielabel"} {
		if !strings.Contains(text, want) {
			t.Errorf("Mail ohne %q", want)
		}
	}
}

func TestR_IMP_3_OperatorFooterInMail(t *testing.T) {
	e := newCheckoutEnv(t)
	e.placeOrder(e.bread, "1", consentTerms)
	text := e.mail.sent[0].Text
	for _, want := range []string{"\n-- \nHuber GmbH\n", "Hauptplatz 1", "8010 Graz", "Telefon: +43 316 1234",
		"E-Mail: office@huber.example", "Firmenbuch: FN 1a, LG Graz", "UID: ATU12345678"} {
		if !strings.Contains(text, want) {
			t.Errorf("Firmenblock ohne %q:\n%s", want, text)
		}
	}
	doc := readPDF(t, e.mail.sent[0].Attachments[0].Data)
	if !doc.has("Firmenbuch: FN 1a, LG Graz") || !doc.has("UID: ATU12345678") {
		t.Error("PDF ohne Firmenangaben")
	}
}

// ---------- Warteschlange ----------

func TestOutboxStripeAfterPayment(t *testing.T) {
	e := newCheckoutEnv(t)
	ctx := context.Background()
	e.ebookFile()
	// Bestellung wie über Stripe angelegt: keine Mail vor der Zahlung.
	num := e.placeOrder(e.ebook, "1", consentTerms, consentDigitalStart, consentDigitalLoss)
	e.exec(`UPDATE shop_orders SET payment_provider = 'stripe' WHERE number = ?`, num)
	e.exec(`DELETE FROM shop_mail_outbox`)
	e.mail.sent = nil
	pay := func(evt string) {
		if _, err := e.m.store.ApplyPayment(ctx, PaymentUpdate{Provider: "stripe", EventID: evt, EventType: "checkout.session.completed",
			OrderNumber: num, Status: PayPaid, Amount: 990, Currency: "eur"}); err != nil {
			t.Fatal(err)
		}
	}
	pay("evt_1")
	pay("evt_1") // doppelt zugestellt
	pay("evt_2") // anderes Ereignis, gleiche Zahlung
	if n := e.one(`SELECT COUNT(*) FROM shop_mail_outbox WHERE kind = 'confirmation'`); n != "1" {
		t.Fatalf("Bestätigungen in der Warteschlange: %s", n)
	}
	if n, err := e.m.flushOutbox(ctx, 10, time.Now()); err != nil || n != 1 {
		t.Fatalf("gesendet: %d %v", n, err)
	}
	text := e.mail.sent[0].Text
	if !strings.Contains(text, "Ihre Zahlung ist eingegangen") || !strings.Contains(text, "https://huber.example"+pathDownload) {
		t.Errorf("Stripe-Bestätigung ohne Zahlung/Download-Link:\n%s", text)
	}
	if n, _ := e.m.flushOutbox(ctx, 10, time.Now()); n != 0 || len(e.mail.sent) != 1 {
		t.Error("Mail doppelt gesendet")
	}
}

func TestOutboxRetryAndFail(t *testing.T) {
	e := newCheckoutEnv(t)
	ctx := context.Background()
	e.mail.fail = 100
	num := e.placeOrder(e.bread, "1", consentTerms)
	now := time.Now()
	if st := e.one(`SELECT status || attempts FROM shop_mail_outbox`); st != "pending1" {
		t.Fatalf("nach Fehlschlag: %s", st)
	}
	if strings.Contains(e.one(`SELECT last_error FROM shop_mail_outbox`), "kunde@example.at") {
		t.Error("Adresse im gespeicherten Fehler")
	}
	// Vor Ablauf der Wartezeit kein neuer Versuch.
	if n, _ := e.m.flushOutbox(ctx, 10, now.Add(time.Minute)); n != 0 || e.one(`SELECT attempts FROM shop_mail_outbox`) != "1" {
		t.Error("Wartezeit nicht eingehalten")
	}
	at := now
	for i := 2; i <= outboxMaxAttempts; i++ {
		at = at.Add(13 * time.Hour)
		_, _ = e.m.flushOutbox(ctx, 10, at)
	}
	if st := e.one(`SELECT status || attempts FROM shop_mail_outbox`); st != "failed"+strconv.Itoa(outboxMaxAttempts) {
		t.Fatalf("nach %d Versuchen: %s", outboxMaxAttempts, st)
	}
	tasks, err := e.m.orderTasks(ctx, at)
	if err != nil || !hasTask(tasks, "Bestellmail nicht gesendet") {
		t.Errorf("Aufgabe fehlt: %+v %v", tasks, err)
	}
	// „Erneut senden“ im Admin, Mailserver wieder erreichbar.
	e.mail.fail = 0
	id := e.one(`SELECT id FROM shop_mail_outbox`)
	if w := e.adminDo("POST", "/admin/shop/orders/"+num+"/mail/"+id, core.RoleAdmin, nil, ""); w.Code != http.StatusSeeOther {
		t.Fatalf("Erneut senden: %d %s", w.Code, w.Body)
	}
	if e.one(`SELECT status FROM shop_mail_outbox`) != "sent" || len(e.mail.sent) != 1 {
		t.Error("nicht erneut gesendet")
	}
}

func TestOutboxWaitsForMailSetup(t *testing.T) {
	e := newCheckoutEnv(t)
	e.placeOrder(e.bread, "1", consentTerms)
	ctx := context.Background()
	e.exec(`UPDATE shop_mail_outbox SET status = 'pending', attempts = 0`)
	_ = e.st.Set(ctx, core.KeySMTPHost, "")
	if n, err := e.m.flushOutbox(ctx, 10, time.Now()); n != 0 || err != nil || e.one(`SELECT attempts FROM shop_mail_outbox`) != "0" {
		t.Errorf("ohne SMTP verbraucht: %d %v", n, err)
	}
}

func hasTask(ts []core.Task, title string) bool {
	for _, t := range ts {
		if t.Title == title {
			return true
		}
	}
	return false
}

// ---------- Download-Links ----------

// ebookFile hängt eine Datei an das E-Book und liefert ihren Inhalt.
func (e *coEnv) ebookFile() []byte {
	data := []byte("%PDF-1.4 Weinguide")
	key := newFileKey()
	dir := e.m.downloadsDir()
	_ = os.MkdirAll(dir, 0o700)
	if err := os.WriteFile(filepath.Join(dir, key), data, 0o600); err != nil {
		e.t.Fatal(err)
	}
	pid := e.one(`SELECT product_id FROM shop_variants WHERE id = ?`, e.ebook)
	e.exec(`INSERT INTO shop_downloads (product_id, file_key, name, size_bytes, sha256) VALUES (?, ?, 'Weinführer.pdf', ?, 'x')`, pid, key, len(data))
	return data
}

var reDownloadLink = regexp.MustCompile(`https://huber\.example(/shop/download/[0-9]+\.[0-9]+\.[A-Za-z0-9_-]+)`)

func TestDownloadLinks(t *testing.T) {
	e := newCheckoutEnv(t)
	data := e.ebookFile()
	num := e.placeOrder(e.ebook, "1", consentTerms, consentDigitalStart, consentDigitalLoss)
	// Vorkasse: Bestätigung ohne Links, Hinweis auf spätere Mail.
	if strings.Contains(e.mail.sent[0].Text, pathDownload) || !strings.Contains(e.mail.sent[0].Text, "Download-Links erhalten Sie nach Zahlungseingang") {
		t.Fatal("Links vor der Zahlung")
	}
	if e.one(`SELECT COUNT(*) FROM shop_download_grants`) != "0" {
		t.Fatal("Freigabe vor der Zahlung")
	}
	// Zahlung eingegangen → Mail mit Link.
	if w := e.adminDo("POST", "/admin/shop/orders/"+num+"/paid", core.RoleAdmin, nil, ""); w.Code != http.StatusSeeOther {
		t.Fatalf("bezahlt: %d", w.Code)
	}
	// Download-Mail und – ohne Ware mit der Zahlung geliefert – die Rechnung (5.8).
	if len(e.mail.sent) != 3 || e.mail.sent[1].Subject != mailSubjectDownloads+num || e.mail.sent[2].Subject != mailSubjectInvoice+num {
		t.Fatalf("Download-Mail fehlt: %d", len(e.mail.sent))
	}
	m := reDownloadLink.FindStringSubmatch(e.mail.sent[1].Text)
	if m == nil || !strings.Contains(e.mail.sent[1].Text, "Weinführer.pdf") {
		t.Fatalf("Link fehlt:\n%s", e.mail.sent[1].Text)
	}
	link := m[1]
	s := e.shopper()

	// GET zeigt nur eine Seite und zählt nicht (Mail-Scanner).
	for i := 0; i < 3; i++ {
		w := s.do("GET", link, nil)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Datei herunterladen") || !strings.Contains(w.Body.String(), "noindex") {
			t.Fatalf("Seite: %d", w.Code)
		}
	}
	if e.one(`SELECT uses FROM shop_download_grants`) != "0" {
		t.Error("GET hat gezählt")
	}
	// POST ohne CSRF → abgelehnt, zählt nicht.
	if w := s.do("POST", link, url.Values{}); w.Code != http.StatusForbidden || e.one(`SELECT uses FROM shop_download_grants`) != "0" {
		t.Errorf("ohne CSRF: %d", w.Code)
	}
	get := func() *httptest.ResponseRecorder {
		s.do("GET", link, nil)
		return s.do("POST", link, url.Values{"csrf": {s.csrf()}})
	}
	w := get()
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), data) || w.Header().Get("Content-Type") != "application/octet-stream" ||
		!strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment; filename*=utf-8''Weinf%C3%BChrer.pdf") ||
		w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Datei: %d %v", w.Code, w.Header())
	}
	for i := 2; i <= grantMaxUses; i++ {
		if w := get(); w.Code != http.StatusOK {
			t.Fatalf("Abruf %d: %d", i, w.Code)
		}
	}
	if w := get(); w.Code != http.StatusGone || !strings.Contains(w.Body.String(), "Anzahl an Downloads ist erreicht") {
		t.Errorf("11. Abruf: %d", w.Code)
	}

	// Manipuliert: andere ID, anderes Ablaufdatum, andere Signatur.
	parts := strings.Split(strings.TrimPrefix(link, pathDownload), ".")
	for _, bad := range []string{
		pathDownload + "999." + parts[1] + "." + parts[2],
		pathDownload + parts[0] + "." + strconv.FormatInt(time.Now().Add(400*24*time.Hour).Unix(), 10) + "." + parts[2],
		pathDownload + parts[0] + "." + parts[1] + ".AAAA" + parts[2][4:],
		pathDownload + "x",
	} {
		if w := s.do("GET", bad, nil); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "ungültig") {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}

	// Erneuern: neue Mail, alter Link ungültig, Zähler zurück.
	if w := e.adminDo("POST", "/admin/shop/orders/"+num+"/downloads", core.RoleAdmin, nil, ""); w.Code != http.StatusSeeOther {
		t.Fatalf("erneuern: %d %s", w.Code, w.Body)
	}
	if w := s.do("GET", link, nil); w.Code != http.StatusNotFound {
		t.Errorf("alter Link nach Erneuern: %d", w.Code)
	}
	fresh := reDownloadLink.FindStringSubmatch(e.mail.sent[len(e.mail.sent)-1].Text)
	if fresh == nil || fresh[1] == link {
		t.Fatal("kein neuer Link")
	}
	if w := get2(s, fresh[1]); w.Code != http.StatusOK {
		t.Errorf("neuer Link: %d", w.Code)
	}

	// Abgelaufen.
	e.exec(`UPDATE shop_download_grants SET expires_at = ?`, time.Now().Add(-time.Hour).Unix())
	if w := s.do("GET", fresh[1], nil); w.Code != http.StatusNotFound {
		t.Errorf("Ablauf in der DB geändert, Link muss ungültig sein: %d", w.Code)
	}
	key, _ := e.m.downloadKey(context.Background())
	var gid, exp int64
	_ = e.db.QueryRow(`SELECT id, expires_at FROM shop_download_grants`).Scan(&gid, &exp)
	if w := s.do("GET", pathDownload+grantToken(key, gid, exp), nil); w.Code != http.StatusGone || !strings.Contains(w.Body.String(), "abgelaufen") {
		t.Errorf("abgelaufen: %d", w.Code)
	}

	// Storniert/erstattet → gesperrt.
	e.exec(`UPDATE shop_download_grants SET expires_at = ?`, time.Now().Add(time.Hour).Unix())
	_ = e.db.QueryRow(`SELECT expires_at FROM shop_download_grants`).Scan(&exp)
	e.exec(`UPDATE shop_orders SET status = 'refunded' WHERE number = ?`, num)
	if w := s.do("GET", pathDownload+grantToken(key, gid, exp), nil); w.Code != http.StatusNotFound {
		t.Errorf("erstattet: %d", w.Code)
	}
}

func get2(s *shopper, link string) *httptest.ResponseRecorder {
	s.do("GET", link, nil)
	return s.do("POST", link, url.Values{"csrf": {s.csrf()}})
}

func TestDownloadKeyNeverShown(t *testing.T) {
	e := newCheckoutEnv(t)
	k1, err := e.m.downloadKey(context.Background())
	k2, _ := e.m.downloadKey(context.Background())
	if err != nil || len(k1) != 32 || !bytes.Equal(k1, k2) {
		t.Fatalf("Schlüssel: %d %v", len(k1), err)
	}
}

// ---------- Garantielabel-Upload ----------

func TestLabelUploadRejects(t *testing.T) {
	e := newCheckoutEnv(t)
	pid, _ := e.watch()
	base := "/admin/shop/products/" + itoa64(pid) + "/garantielabel?src=" + url.QueryEscape("3|Zeitwerk|ZW-3")
	gray := image.NewGray(image.Rect(0, 0, 1400, 1474))
	var gb bytes.Buffer
	_ = jpeg.Encode(&gb, gray, nil)
	cases := []struct {
		name, path, role string
		body             []byte
		want             int
	}{
		{"kein JPEG", base, core.RoleEditor, []byte("<svg/>"), http.StatusBadRequest},
		{"zu klein", base, core.RoleEditor, labelJPEGBytes(t, 600), http.StatusBadRequest},
		{"Graustufen", base, core.RoleEditor, gb.Bytes(), http.StatusBadRequest},
		{"zu groß", base, core.RoleEditor, bytes.Repeat([]byte{0xff}, maxLabelBytes+10), http.StatusRequestEntityTooLarge},
		{"veraltete Werte", "/admin/shop/products/" + itoa64(pid) + "/garantielabel?src=2|x|y", core.RoleEditor, labelJPEGBytes(t, 1400), http.StatusConflict},
		{"Autor", base, core.RoleAuthor, labelJPEGBytes(t, 1400), http.StatusForbidden},
		{"ohne Label", "/admin/shop/products/" + e.one(`SELECT product_id FROM shop_variants WHERE id = ?`, e.bread) + "/garantielabel?src=x", core.RoleEditor, labelJPEGBytes(t, 1400), http.StatusBadRequest},
	}
	for _, c := range cases {
		if w := e.adminDo("POST", c.path, c.role, bytes.NewReader(c.body), "image/jpeg"); w.Code != c.want {
			t.Errorf("%s: %d, erwartet %d", c.name, w.Code, c.want)
		}
	}
	if e.one(`SELECT label_jpeg FROM shop_products WHERE id = ?`, pid) != "" {
		t.Error("abgelehntes Bild gespeichert")
	}
	// Vorlage für den Browser: auch für Entwürfe, mit fester Pixelgröße.
	e.exec(`UPDATE shop_products SET status = 'draft' WHERE id = ?`, pid)
	w := e.adminDo("GET", "/admin/shop/products/"+itoa64(pid)+"/garantielabel.svg", core.RoleEditor, nil, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `<svg width="1400" height="1474" `) || !strings.Contains(w.Body.String(), "Zeitwerk") {
		t.Errorf("Admin-SVG: %d", w.Code)
	}
	// Aufgabe, solange ein aktives Produkt kein passendes Bild hat.
	e.exec(`UPDATE shop_products SET status = 'active' WHERE id = ?`, pid)
	if n, err := e.m.missingLabelImages(context.Background()); n != 1 || err != nil {
		t.Errorf("fehlende Label-Bilder: %d %v", n, err)
	}
}

// Das Formular gibt die Soll-Werte des Label-Bilds unkodiert an das Skript
// (ein Attribut auf „src“ würde html/template als URL kodieren → 409).
func TestLabelImageFormAttributes(t *testing.T) {
	e := newShopEnv(t)
	res, err := e.db.Exec(`INSERT INTO shop_products (slug, title, status, product_type, warranty_months, warranty_brand, warranty_model)
		VALUES ('uhr', 'Uhr', 'draft', 'physical', 30, 'Zeitwerk', 'ZW 3')`)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	w := e.do("GET", "/admin/shop/products/"+strconv.FormatInt(id, 10), core.RoleEditor, nil)
	e.mustStatus(w, http.StatusOK)
	if !strings.Contains(w.Body.String(), `data-values="2,5|Zeitwerk|ZW 3"`) || !strings.Contains(w.Body.String(), "data-shop-label ") {
		t.Errorf("Label-Bild-Attribute fehlen oder sind kodiert")
	}
}

// TestOutboxTimeout (Abnahme 5.10): Läuft das Zeitbudget beim Senden ab
// (Mail mit PDF im CGI-Budget), wird der Versuch trotzdem gespeichert – als
// Zeitlimit markiert, nicht auf „sending“ hängend – und „Zu erledigen“ rät
// zum Cron-Aufruf bzw. mit Cron zur Prüfung von Cron und Mailserver.
func TestOutboxTimeout(t *testing.T) {
	e := newCheckoutEnv(t)
	e.mail.fail = 1 // Bestellung legt den Eintrag an, erster Versuch scheitert normal
	e.placeOrder(e.bread, "1", consentTerms)
	e.mail.block = true
	at := time.Now().Add(time.Hour)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if n, err := e.m.flushOutbox(ctx, 10, at); err != nil || n != 0 {
		t.Fatalf("flush: %d %v", n, err)
	}
	if st := e.one(`SELECT status || '|' || attempts || '|' || last_error FROM shop_mail_outbox`); !strings.HasPrefix(st, "pending|2|"+outboxTimeoutPrefix) {
		t.Fatalf("Eintrag nach Zeitlimit: %q", st)
	}
	tasks, err := e.m.orderTasks(context.Background(), at)
	if err != nil || !hasTask(tasks, "Cron-Aufruf einrichten") {
		t.Fatalf("Aufgabe ohne Cron fehlt: %+v %v", tasks, err)
	}
	if err := e.m.d.Settings.Set(context.Background(), core.KeyCronTokenHash, "abc"); err != nil {
		t.Fatal(err)
	}
	tasks, _ = e.m.orderTasks(context.Background(), at)
	if !hasTask(tasks, "Mails scheitern am Zeitlimit") || hasTask(tasks, "Cron-Aufruf einrichten") {
		t.Fatalf("Aufgabe mit Cron: %+v", tasks)
	}
	// Mailserver wieder schnell: Eintrag geht hinaus, Hinweis verschwindet.
	e.mail.block = false
	if n, _ := e.m.flushOutbox(context.Background(), 10, at.Add(time.Hour)); n != 1 {
		t.Fatalf("nicht gesendet: %d", n)
	}
	if tasks, _ = e.m.orderTasks(context.Background(), at); hasTask(tasks, "Mails scheitern am Zeitlimit") {
		t.Error("Hinweis bleibt nach Versand")
	}
}
