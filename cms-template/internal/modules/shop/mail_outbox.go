package shop

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Bestellmails über eine Warteschlange in der DB (Session 5.6, CGI-tauglich):
// Einträge entstehen in der Transaktion des Ereignisses, versendet wird nach
// der Antwort derselben Anfrage (core.Defer) oder später vom Lazy-Job
// shop.mail. Die Mail wird bei jedem Versuch aus dem Snapshot neu gebaut.

const (
	mailConfirmation = "confirmation" // Bestätigung mit Vertragsunterlagen (PDF)
	mailDownloads    = "downloads"    // Download-Links nach Zahlungseingang (Vorkasse) oder Erneuerung

	outboxMaxAttempts = 6
	outboxClaim       = 10 * time.Minute // so lange gilt ein Eintrag als „wird gesendet“
	outboxNow         = 3                // Mails direkt nach der Antwort
	outboxRecord      = time.Second      // Zeit, das Ergebnis eines Versuchs zu speichern
	// outboxTimeoutPrefix markiert Versuche, die am Zeitlimit scheiterten
	// (meist Mails mit PDF im knappen CGI-Budget) – Anlass für den Hinweis
	// „Cron einrichten“ unter „Zu erledigen“.
	outboxTimeoutPrefix = "Zeitlimit: "
	outboxJob           = 20 // Mails pro Job-Lauf
)

// outboxBackoff: Wartezeit nach dem n-ten Fehlschlag.
var outboxBackoff = []time.Duration{5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 12 * time.Hour, 12 * time.Hour}

func init() {
	core.RegisterJob("shop.mail", 5*time.Minute, func(ctx context.Context, d core.Deps) error {
		m := &module{d: d}
		if d.DB != nil {
			m.store, m.cat = SQLPaymentStore{DB: d.DB}, &catalogStore{db: d.DB}
		}
		// Fällige Rechnungen nachholen (5.8), dann senden.
		if _, err := m.issueDue(ctx, time.Now()); err != nil {
			return err
		}
		_, err := m.flushOutbox(ctx, outboxJob, time.Now())
		return err
	})
}

// enqueueMail reiht eine Mail in der laufenden Transaktion ein.
func enqueueMail(ctx context.Context, tx *sql.Tx, orderID int64, kind string, now time.Time) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO shop_mail_outbox (order_id, kind, next_at) VALUES (?, ?, ?)`,
		orderID, kind, now.UTC().Format(historyLayout))
	return err
}

// kickMail versendet fällige Mails nach der Antwort (gleiche Anfrage, keine
// Goroutine). Fehler bleiben in der Warteschlange für den Job.
func (m *module) kickMail(r *http.Request) {
	if m.d.DB == nil {
		return
	}
	core.Defer(r, func(ctx context.Context) {
		// Fällige Rechnungen (Zahlung ohne Waren, Versand) zuerst ausstellen.
		if _, err := m.issueDue(ctx, time.Now()); err != nil {
			slog.Error("shop: Rechnungen ausstellen", "err", err)
		}
		if _, err := m.flushOutbox(ctx, outboxNow, time.Now()); err != nil {
			slog.Error("shop: Bestellmails", "err", err)
		}
	})
}

// flushOutbox sendet bis zu limit fällige Mails und liefert die Anzahl
// gesendeter. Ohne eingerichteten Mailversand bleibt alles liegen (keine
// verbrauchten Versuche) – die Bereitschaftsprüfung sperrt dann die Kasse.
func (m *module) flushOutbox(ctx context.Context, limit int, now time.Time) (int, error) {
	if m.d.DB == nil || m.d.Mail == nil {
		return 0, nil
	}
	if ok, err := core.MailConfigured(ctx, m.d.Settings); err != nil || !ok {
		return 0, err
	}
	nowS := now.UTC().Format(historyLayout)
	rows, err := m.d.DB.QueryContext(ctx, `SELECT id FROM shop_mail_outbox WHERE status IN ('pending', 'sending') AND next_at <= ?
		ORDER BY next_at, id LIMIT ?`, nowS, limit)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	sent := 0
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		ok, err := m.sendOutbox(ctx, id, now)
		if err != nil {
			return sent, err
		}
		if ok {
			sent++
		}
	}
	return sent, nil
}

// sendOutbox beansprucht einen Eintrag (nur ein Prozess gewinnt), baut die
// Mail und sendet sie. Fehler beim Senden sind kein Fehler der Funktion: Der
// Eintrag bekommt einen neuen Termin bzw. „failed“.
func (m *module) sendOutbox(ctx context.Context, id int64, now time.Time) (bool, error) {
	nowS := now.UTC().Format(historyLayout)
	res, err := m.d.DB.ExecContext(ctx, `UPDATE shop_mail_outbox SET status = 'sending', attempts = attempts + 1, next_at = ?
		WHERE id = ? AND status IN ('pending', 'sending') AND next_at <= ?`, now.Add(outboxClaim).UTC().Format(historyLayout), id, nowS)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil // anderer Prozess war schneller
	}
	var orderID, wID, msgID, invID, refundID sql.NullInt64
	var kind string
	var attempts int
	if err := m.d.DB.QueryRowContext(ctx, `SELECT order_id, withdrawal_id, message_id, invoice_id, refund_id, kind, attempts
		FROM shop_mail_outbox WHERE id = ?`, id).Scan(&orderID, &wID, &msgID, &invID, &refundID, &kind, &attempts); err != nil {
		return false, err
	}
	var msg core.Message
	var ref string
	switch {
	case wID.Valid:
		msg, ref, err = m.withdrawalMail(ctx, wID.Int64, msgID.Int64, kind)
	case kind == mailInvoice || kind == mailCreditNote || kind == mailRefund:
		msg, ref, err = m.docMail(ctx, orderID.Int64, invID.Int64, refundID.Int64, kind)
	default:
		msg, ref, err = m.orderMail(ctx, orderID.Int64, kind)
	}
	if err == nil {
		err = m.d.Mail.SendMessage(ctx, msg)
	}
	// Ergebnis auch dann festhalten, wenn das Zeitbudget gerade abgelaufen ist –
	// sonst bleibt der Eintrag ohne Fehlertext auf „sending“ (bzw. eine schon
	// gesendete Mail ginge erneut hinaus).
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), outboxRecord)
	defer cancel()
	logEvent := func(text string) error {
		if wID.Valid {
			_, err := m.d.DB.ExecContext(ctx, `INSERT INTO shop_withdrawal_events (withdrawal_id, data) VALUES (?, ?)`, wID.Int64, text)
			return err
		}
		_, err := m.d.DB.ExecContext(ctx, `INSERT INTO shop_order_events (order_id, kind, data) VALUES (?, 'mail', ?)`, orderID.Int64, text)
		return err
	}
	if err == nil {
		_, err = m.d.DB.ExecContext(ctx, `UPDATE shop_mail_outbox SET status = 'sent', sent_at = ?, last_error = '' WHERE id = ?`, nowS, id)
		if err == nil {
			err = logEvent(mailKindLabels[kind] + " gesendet")
		}
		return err == nil, err
	}
	// Nur Bestell- bzw. Widerrufsnummer ins Log – Adressen nie.
	slog.Warn("shop: Mail nicht gesendet", "ref", ref, "kind", kind, "attempt", attempts, "err", scrubAddresses(err.Error()))
	status, next := "pending", now
	if attempts >= outboxMaxAttempts {
		status = "failed"
	} else {
		next = now.Add(outboxBackoff[min(attempts, len(outboxBackoff))-1])
	}
	lastErr := scrubAddresses(err.Error())
	if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		lastErr = outboxTimeoutPrefix + lastErr
	}
	_, uerr := m.d.DB.ExecContext(ctx, `UPDATE shop_mail_outbox SET status = ?, next_at = ?, last_error = ? WHERE id = ?`,
		status, next.UTC().Format(historyLayout), truncate(lastErr, 300), id)
	if uerr == nil && status == "failed" {
		uerr = logEvent(mailKindLabels[kind] + " konnte nicht gesendet werden")
	}
	return false, uerr
}

var mailKindLabels = map[string]string{mailConfirmation: "Bestellbestätigung", mailDownloads: "Download-Links",
	mailWithdrawalReceipt: "Eingangsbestätigung", mailWithdrawalOperator: "Benachrichtigung an den Betreiber", mailWithdrawalMessage: "Mitteilung an den Kunden",
	mailInvoice: "Rechnung", mailCreditNote: "Rechnungskorrektur", mailRefund: "Erstattung"}

var reAddress = regexp.MustCompile(`[^\s<>"',;:]+@[^\s<>"',;:]+`)

// scrubAddresses entfernt E-Mail-Adressen aus Fehlertexten (SMTP-Antworten
// nennen oft den Empfänger).
func scrubAddresses(s string) string { return reAddress.ReplaceAllString(s, "<Adresse>") }

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// resendMail setzt einen Eintrag zurück auf „pending“ (Admin: „Erneut senden“).
// owner ist "order_id" oder "withdrawal_id".
func resendMail(ctx context.Context, db *sql.DB, owner string, ownerID, outboxID int64, now time.Time) error {
	if owner != "order_id" && owner != "withdrawal_id" {
		return errors.New("shop: resendMail " + owner)
	}
	res, err := db.ExecContext(ctx, `UPDATE shop_mail_outbox SET status = 'pending', attempts = 0, next_at = ?, last_error = ''
		WHERE id = ? AND `+owner+` = ? AND status IN ('sent', 'failed')`, now.UTC().Format(historyLayout), outboxID, ownerID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errOrderState
	}
	return nil
}

// ---------- Inhalt ----------

// Feste Texte der Bestellmails.
const (
	mailSubjectConfirmation = "Bestellbestätigung "
	mailSubjectDownloads    = "Ihre Downloads zur Bestellung "
	textGuaranteeLink       = "Ihre gesetzlichen Gewährleistungsrechte"
	textCommercialLink      = "Herstellergarantie (EU-Garantielabel)"
)

// mailEnv sind die Angaben aus den Settings, die jede Bestellmail braucht.
type mailEnv struct {
	reqEnv
	op   core.Operator
	gisa string
	bank Prepayment
	base string // Website-Adresse ohne „/“ am Ende
}

func (m *module) mailEnv(ctx context.Context) (mailEnv, error) {
	var me mailEnv
	var err error
	if me.reqEnv, err = m.env(ctx); err != nil {
		return me, err
	}
	if m.d.Settings == nil {
		return me, nil
	}
	if me.op, err = core.LoadOperator(ctx, m.d.Settings); err != nil {
		return me, err
	}
	if me.gisa, err = m.d.Settings.Get(ctx, core.KeySiteGISA); err != nil {
		return me, err
	}
	if me.bank, err = loadPrepayment(ctx, m.d.Settings); err != nil {
		return me, err
	}
	me.base = strings.TrimRight(me.siteURL, "/")
	return me, nil
}

// orderMail baut die Mail eines Warteschlangen-Eintrags.
func (m *module) orderMail(ctx context.Context, orderID int64, kind string) (core.Message, string, error) {
	o, err := m.loadOrderDoc(ctx, orderID)
	if err != nil {
		return core.Message{}, "", err
	}
	me, err := m.mailEnv(ctx)
	if err != nil {
		return core.Message{}, o.Number, err
	}
	links, err := m.grantLinks(ctx, o, me.base)
	if err != nil {
		return core.Message{}, o.Number, err
	}
	switch kind {
	case mailConfirmation:
		pdfBytes, err := m.contractPDF(ctx, o, me)
		if err != nil {
			return core.Message{}, o.Number, err
		}
		return core.Message{To: o.Email, Subject: mailSubjectConfirmation + o.Number, Text: confirmationText(o, me, links),
			Attachments: []core.Attachment{{Name: "Vertragsunterlagen-" + o.Number + ".pdf", ContentType: "application/pdf", Data: pdfBytes}}}, o.Number, nil
	case mailDownloads:
		return core.Message{To: o.Email, Subject: mailSubjectDownloads + o.Number, Text: downloadsText(o, me, links)}, o.Number, nil
	}
	return core.Message{}, o.Number, errors.New("shop: unbekannte Mail-Art " + kind)
}

// confirmationText ist der Text der Bestellbestätigung (R-BEST-1, R-IMP-3).
func confirmationText(o orderDoc, me mailEnv, links []grantLink) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	w("Guten Tag %s,\n\n", o.Billing.Name)
	w("vielen Dank für Ihre Bestellung %s vom %s. ", o.Number, o.Created.Format("02.01.2006"))
	if o.Provider != "prepayment" && o.PayStatus == PayPaid {
		w("Ihre Zahlung ist eingegangen. ")
	}
	w("Hiermit bestätigen wir den Vertrag.\n\n")
	w("Im Anhang finden Sie die Vertragsunterlagen als PDF: Ihre Bestellung, die AGB, die Widerrufsbelehrung und das Muster-Widerrufsformular in der bei Ihrer Bestellung gültigen Fassung, Ihre abgegebenen Erklärungen")
	if o.HasPhysical {
		w(" sowie den EU-Hinweis zur gesetzlichen Gewährleistung")
		if o.HasGuaranteed {
			w(" und das EU-Garantielabel")
		}
	}
	w(". Bitte bewahren Sie die Unterlagen auf.\n\n")

	w("IHRE BESTELLUNG\n")
	for _, it := range o.Items {
		w("%d × %s: %s\n", it.Qty, it.Name(), me.money(it.Line))
		if it.Type == TypePhysical && it.DeliveryDays > 0 {
			w("   Lieferzeit: %s\n", deliveryText(it.DeliveryDays))
		}
	}
	if o.HasShipping {
		w("Versand (%s): %s\n", o.ShipMethod, me.money(o.ShippingCost))
	}
	if o.Discount > 0 {
		w("Rabatt: -%s\n", me.money(o.Discount))
	}
	w("Gesamt: %s %s\n", me.money(o.Total), totalTaxNote(o, me))
	if !me.smallBusiness && len(o.Taxes) > 0 {
		for _, t := range o.Taxes {
			w("   darin %s %% USt.: %s\n", rateText(t.RateBP), me.money(t.Tax))
		}
	}
	w("\n")

	w("ZAHLUNG\n")
	switch {
	case o.PayStatus == PayPaid:
		w("%s – bezahlt.\n", providerLabels[o.Provider])
	case o.Provider == "prepayment":
		w("Vorkasse. Bitte überweisen Sie %s auf folgendes Konto:\n", me.money(o.Total))
		w("Kontoinhaber: %s\nIBAN: %s\n", me.bank.Holder, me.bank.IBANText())
		if me.bank.BIC != "" {
			w("BIC: %s\n", me.bank.BIC)
		}
		if me.bank.Bank != "" {
			w("Bank: %s\n", me.bank.Bank)
		}
		w("Verwendungszweck: %s\n", o.Number)
		w("Wir versenden bzw. liefern nach Zahlungseingang.")
		if o.HasDigital {
			w(" Die Download-Links erhalten Sie nach Zahlungseingang per E-Mail.")
		}
		w("\n")
	default:
		w("%s\n", providerLabels[o.Provider])
	}
	w("\n")
	writeDownloads(&b, links)
	if o.HasPhysical {
		w("Lieferung an: %s\n\n", addressLine(o.deliveryAddress()))
	}

	w("WIDERRUF\n")
	w("Die Widerrufsbelehrung und das Muster-Widerrufsformular finden Sie im angehängten PDF. ")
	w("Sie können auch online widerrufen – Link „%s“:\n%s\n\n", core.TextWithdraw, me.base+core.PathWithdraw)
	if o.HasPhysical {
		w("%s:\n%s\n", textGuaranteeLink, urlGuaranteeInfo)
		if o.HasGuaranteed {
			w("%s:\n%s\n", textCommercialLink, urlCommercialGuara)
		}
		w("\n")
	}
	w("Mit freundlichen Grüßen\n%s\n\n", me.op.Name)
	w("%s", core.OperatorFooter(me.op, me.gisa))
	return b.String()
}

// downloadsText ist die Mail mit den Download-Links (nach Zahlungseingang
// bei Vorkasse oder nach „Download-Links erneuern“ im Admin).
func downloadsText(o orderDoc, me mailEnv, links []grantLink) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Guten Tag %s,\n\n", o.Billing.Name)
	fmt.Fprintf(&b, "zu Ihrer Bestellung %s stehen die Downloads bereit.\n\n", o.Number)
	writeDownloads(&b, links)
	fmt.Fprintf(&b, "Mit freundlichen Grüßen\n%s\n\n%s", me.op.Name, core.OperatorFooter(me.op, me.gisa))
	return b.String()
}

func writeDownloads(b *strings.Builder, links []grantLink) {
	if len(links) == 0 {
		return
	}
	b.WriteString("IHRE DOWNLOADS\n")
	for _, l := range links {
		fmt.Fprintf(b, "%s:\n%s\n", l.Name, l.URL)
	}
	fmt.Fprintf(b, "Jeder Link ist bis %s gültig und erlaubt %d Abrufe.\n\n", links[0].Expires.Format("02.01.2006"), grantMaxUses)
}

// totalTaxNote: „inkl. USt.“ bzw. der Kleinunternehmer-Hinweis (Konstanten).
func totalTaxNote(o orderDoc, me mailEnv) string {
	if me.smallBusiness && o.Tax == 0 {
		return "(" + TextSmallBusiness + ")"
	}
	return TextInclVAT
}

func deliveryText(days int) string {
	if days == 1 {
		return "1 Werktag"
	}
	return fmt.Sprintf("%d Werktage", days)
}

func (o orderDoc) deliveryAddress() address {
	if o.HasShipping {
		return o.Shipping
	}
	return o.Billing
}

func addressLine(a address) string {
	parts := []string{a.Name}
	if a.Company != "" {
		parts = append(parts, a.Company)
	}
	parts = append(parts, a.Street, strings.TrimSpace(a.Zip+" "+a.City), core.CountryName(a.Country))
	return strings.Join(parts, ", ")
}
