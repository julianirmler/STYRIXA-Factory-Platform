package shop

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Online-Widerruf (§ 13a FAGG, Session 5.7): R-WID-1…5.
//
//	GET  /vertrag-widerrufen  Formular (ohne Login, auch für Gastbestellungen)
//	POST /vertrag-widerrufen  Erklärung speichern, Eingang mit Datum und Uhrzeit
//	                          anzeigen, Bestätigungsmail sofort nach der Antwort
//
// Jede Erklärung wird gespeichert – auch wenn Bestellnummer und E-Mail nicht
// zusammenpassen. Die Seite und die Mail sind neutral formuliert und geben nie
// Auskunft über Bestellungen. Rate-Limit: über der Grenze wird gespeichert,
// aber keine Mail gesendet (Entscheidung 09.12.2026); nur bei offensichtlicher
// Flut (withdrawHardPerIP) wird abgewiesen, damit die DB nicht vollläuft.

// Feste Texte (Konstanten, nicht theme-überschreibbar).
const (
	TextWithdrawConfirm   = "Widerruf bestätigen" // § 13a Abs. 3 FAGG, R-WID-4
	TextWithdrawStatement = "Hiermit widerrufe(n) ich/wir den von mir/uns abgeschlossenen Vertrag."

	mailWithdrawalReceipt  = "withdrawal_receipt"  // Eingangsbestätigung an den Kunden (R-WID-5)
	mailWithdrawalOperator = "withdrawal_operator" // Hinweis an die Betreiberadresse
	mailWithdrawalMessage  = "withdrawal_message"  // Mitteilung aus dem Admin

	mailSubjectWithdrawalReceipt = "Eingangsbestätigung Ihres Widerrufs"
	mailSubjectWithdrawalMessage = "Ihr Widerruf"
	mailSubjectWithdrawalNotice  = "Neuer Widerruf eingegangen"
)

// Rate-Limit (gezählt in shop_withdrawals selbst – CGI-tauglich).
const (
	withdrawMailPerEmail = 3              // Bestätigungsmails je Adresse …
	withdrawEmailWindow  = 24 * time.Hour // … pro Tag
	withdrawMailPerIP    = 10             // Bestätigungsmails je IP …
	withdrawIPWindow     = time.Hour      // … pro Stunde
	withdrawHardPerIP    = 100            // darüber wird gar nicht mehr gespeichert (429)
	withdrawRetryAfter   = "3600"
)

// Feldlängen (Zeichen).
var withdrawMax = struct{ Name, Order, Email, Items, Reason int }{100, 40, 254, 1000, 1000}

//go:embed public/withdraw.html
var withdrawFS embed.FS

var withdrawTmpl = sync.OnceValue(func() *template.Template {
	return template.Must(template.New("withdraw").ParseFS(withdrawFS, "public/withdraw.html"))
})

// withdrawInput sind die Formularfelder.
type withdrawInput struct {
	Name, Order, Email, Items, Reason string
}

func (m *module) mountWithdraw(mux *http.ServeMux) {
	mux.HandleFunc("GET /vertrag-widerrufen", m.withdrawPage) // = core.PathWithdraw
	mux.Handle("POST /vertrag-widerrufen", core.PublicPOST(m.withdrawSubmit))
}

func (m *module) withdrawPage(w http.ResponseWriter, r *http.Request) {
	m.renderWithdrawForm(w, r, http.StatusOK, withdrawInput{}, "", nil)
}

func (m *module) renderWithdrawForm(w http.ResponseWriter, r *http.Request, status int, in withdrawInput, msg string, bad map[string]bool) {
	m.renderWithdraw(w, r, status, "form", map[string]any{
		"Action": core.PathWithdraw, "CSRF": core.PublicCSRF(w, r), "In": in, "Error": msg, "Bad": bad,
		"Max": withdrawMax, "Statement": TextWithdrawStatement, "Button": TextWithdrawConfirm,
	})
}

func (m *module) renderWithdraw(w http.ResponseWriter, r *http.Request, status int, name string, data any) {
	var b bytes.Buffer
	if err := withdrawTmpl().ExecuteTemplate(&b, name, data); err != nil {
		m.fail(w, r, err)
		return
	}
	if m.d.Site == nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_, _ = w.Write(b.Bytes())
		return
	}
	m.d.Site.Page(w, r, status, core.PublicView{Title: core.TextWithdraw, Path: core.PathWithdraw, NoIndex: true, NoStore: true,
		Body: template.HTML(b.String())})
}

// readWithdraw liest und prüft das Formular. bad nennt die fehlerhaften Felder.
func readWithdraw(r *http.Request) (withdrawInput, string, map[string]bool) {
	in := withdrawInput{
		Name:   clip(cleanLine(r.PostFormValue("name")), withdrawMax.Name),
		Order:  clip(normalizeOrderRef(r.PostFormValue("order")), withdrawMax.Order),
		Email:  clip(strings.TrimSpace(r.PostFormValue("email")), withdrawMax.Email),
		Items:  clip(cleanText(r.PostFormValue("items")), withdrawMax.Items),
		Reason: clip(cleanText(r.PostFormValue("reason")), withdrawMax.Reason),
	}
	bad := map[string]bool{}
	var msgs []string
	if in.Name == "" {
		bad["name"] = true
		msgs = append(msgs, "Bitte Ihren Namen angeben.")
	}
	if in.Order == "" {
		bad["order"] = true
		msgs = append(msgs, "Bitte die Bestellnummer angeben.")
	}
	if !core.CheckEmail(in.Email) {
		bad["email"] = true
		msgs = append(msgs, "Bitte eine gültige E-Mail-Adresse angeben.")
	}
	return in, strings.Join(msgs, " "), bad
}

// normalizeOrderRef: Großbuchstaben, ohne Leerzeichen („ stx-2026-000123 “
// wird zu „STX-2026-000123“).
func normalizeOrderRef(s string) string {
	return strings.ToUpper(strings.Join(strings.Fields(cleanLine(s)), ""))
}

// cleanText entfernt Steuerzeichen außer Zeilenumbrüchen und kürzt Leerzeilen.
func cleanText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	out := lines[:0]
	for _, l := range lines {
		out = append(out, cleanLine(l))
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func (m *module) withdrawSubmit(w http.ResponseWriter, r *http.Request) {
	if m.d.DB == nil {
		http.Error(w, msgUnavailable, http.StatusServiceUnavailable)
		return
	}
	in, msg, bad := readWithdraw(r)
	if !core.CheckPublicCSRF(r) {
		m.renderWithdrawForm(w, r, http.StatusForbidden, in, "Sicherheitsprüfung fehlgeschlagen. Bitte erneut auf „"+TextWithdrawConfirm+"“ klicken.", nil)
		return
	}
	if msg != "" {
		m.renderWithdrawForm(w, r, http.StatusUnprocessableEntity, in, msg, bad)
		return
	}
	now := time.Now()
	res, err := m.storeWithdrawal(r.Context(), in, core.ClientIP(r), now)
	if errors.Is(err, errWithdrawFlood) {
		w.Header().Set("Retry-After", withdrawRetryAfter)
		m.renderWithdrawForm(w, r, http.StatusTooManyRequests, in,
			"Zu viele Anfragen von Ihrem Anschluss. Bitte versuchen Sie es in einer Stunde erneut oder senden Sie Ihren Widerruf per E-Mail oder Brief an die Adresse im Impressum.", nil)
		return
	}
	if err != nil {
		m.fail(w, r, err)
		return
	}
	if !res.mailSkipped {
		m.kickMail(r) // Eingangsbestätigung sofort nach der Antwort (R-WID-5)
	}
	local, zone := viennaTime(res.at)
	m.renderWithdraw(w, r, http.StatusOK, "done", map[string]any{
		"In": in, "Date": local.Format("02.01.2006"), "Time": local.Format("15:04:05"), "Zone": zone,
		"Statement": TextWithdrawStatement, "MailSkipped": res.mailSkipped,
	})
}

var errWithdrawFlood = errors.New("shop: zu viele Widerrufe von einer IP")

type withdrawResult struct {
	id          int64
	at          time.Time
	mailSkipped bool
	orderID     int64
}

// storeWithdrawal speichert die Erklärung, ordnet sie einer Bestellung zu
// (Bestellnummer und E-Mail müssen zusammenpassen) und reiht die Mails ein –
// alles in einer Transaktion.
func (m *module) storeWithdrawal(ctx context.Context, in withdrawInput, ip string, now time.Time) (withdrawResult, error) {
	res := withdrawResult{at: now.UTC().Truncate(time.Second)}
	ipHash, err := m.ipHash(ctx, ip)
	if err != nil {
		return res, err
	}
	tx, err := m.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	count := func(col, val string, since time.Time, mailOnly bool) (int, error) {
		q := `SELECT COUNT(*) FROM shop_withdrawals WHERE ` + col + ` = ? AND received_at > ?`
		if mailOnly {
			q += ` AND mail_skipped = 0`
		}
		var n int
		err := tx.QueryRowContext(ctx, q, val, since.UTC().Format(historyLayout)).Scan(&n)
		return n, err
	}
	email := strings.ToLower(in.Email)
	nIP, err := count("ip_hash", ipHash, now.Add(-withdrawIPWindow), false)
	if err != nil {
		return res, err
	}
	if nIP >= withdrawHardPerIP {
		return res, errWithdrawFlood
	}
	nMailIP, err := count("ip_hash", ipHash, now.Add(-withdrawIPWindow), true)
	if err != nil {
		return res, err
	}
	nMailEmail, err := count("lower(email)", email, now.Add(-withdrawEmailWindow), true)
	if err != nil {
		return res, err
	}
	res.mailSkipped = nMailIP >= withdrawMailPerIP || nMailEmail >= withdrawMailPerEmail

	var orderID sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT id FROM shop_orders WHERE number = ? AND lower(customer_email) = ?`, in.Order, email).Scan(&orderID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return res, err
	}
	r, err := tx.ExecContext(ctx, `INSERT INTO shop_withdrawals (received_at, name, order_ref, email, items_text, reason, order_id, ip_hash, mail_skipped)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, res.at.Format(historyLayout), in.Name, in.Order, in.Email, in.Items, in.Reason, orderID, ipHash, res.mailSkipped)
	if err != nil {
		return res, err
	}
	if res.id, err = r.LastInsertId(); err != nil {
		return res, err
	}
	event := "Widerruf eingegangen"
	if orderID.Valid {
		res.orderID = orderID.Int64
		event += ", Bestellung zugeordnet"
		if _, err = tx.ExecContext(ctx, `INSERT INTO shop_order_events (order_id, kind, data) VALUES (?, 'withdrawal', ?)`,
			orderID.Int64, "Widerruf eingegangen ("+withdrawalRef(res.id)+")"); err != nil {
			return res, err
		}
	} else {
		event += ", keine passende Bestellung (Bestellnummer und E-Mail)"
	}
	if res.mailSkipped {
		event += "; Rate-Limit: keine Mails gesendet"
	}
	if err = addWithdrawalEvent(ctx, tx, res.id, event); err != nil {
		return res, err
	}
	if !res.mailSkipped {
		if err = enqueueWithdrawalMail(ctx, tx, res.id, 0, mailWithdrawalReceipt, now); err != nil {
			return res, err
		}
		if err = enqueueWithdrawalMail(ctx, tx, res.id, 0, mailWithdrawalOperator, now); err != nil {
			return res, err
		}
	}
	return res, tx.Commit()
}

// ipHash: HMAC der IP mit dem Shop-Schlüssel – die Adresse selbst wird nicht
// gespeichert und ist aus dem Wert nicht zurückzurechnen.
func (m *module) ipHash(ctx context.Context, ip string) (string, error) {
	key, err := m.downloadKey(ctx)
	if err != nil {
		return "", err
	}
	h := hmac.New(sha256.New, key)
	h.Write([]byte("withdraw-ip|" + ip))
	return hex.EncodeToString(h.Sum(nil)[:16]), nil
}

type dbExec interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func addWithdrawalEvent(ctx context.Context, q dbExec, id int64, text string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO shop_withdrawal_events (withdrawal_id, data) VALUES (?, ?)`, id, text)
	return err
}

func enqueueWithdrawalMail(ctx context.Context, q dbExec, id, msgID int64, kind string, now time.Time) error {
	var mid any
	if msgID > 0 {
		mid = msgID
	}
	_, err := q.ExecContext(ctx, `INSERT INTO shop_mail_outbox (withdrawal_id, message_id, kind, next_at) VALUES (?, ?, ?, ?)`,
		id, mid, kind, now.UTC().Format(historyLayout))
	return err
}

// withdrawalRef ist die Kennung im Admin und im Log („W-12“) – ohne Personendaten.
func withdrawalRef(id int64) string { return "W-" + strconv.FormatInt(id, 10) }

// viennaTime rechnet UTC in österreichische Zeit um (MEZ/MESZ nach der
// EU-Sommerzeitregel: letzter Sonntag im März bzw. Oktober, 01:00 UTC). Ohne
// Zeitzonen-Datenbank – im CGI-Betrieb und unter Windows ist keine garantiert.
func viennaTime(t time.Time) (time.Time, string) {
	t = t.UTC()
	y := t.Year()
	start, end := lastSunday(y, time.March), lastSunday(y, time.October)
	if !t.Before(start) && t.Before(end) {
		return t.In(time.FixedZone("MESZ", 2*3600)), "MESZ"
	}
	return t.In(time.FixedZone("MEZ", 3600)), "MEZ"
}

// lastSunday: letzter Sonntag des Monats, 01:00 UTC.
func lastSunday(year int, month time.Month) time.Time {
	d := time.Date(year, month+1, 1, 1, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
	return d.AddDate(0, 0, -int(d.Weekday()))
}

// ---------- Mails ----------

// withdrawalDoc sind die gespeicherten Angaben eines Widerrufs.
type withdrawalDoc struct {
	ID                                   int64
	At                                   time.Time
	Name, OrderRef, Email, Items, Reason string
	OrderNumber                          string // nur bei Zuordnung
	Status, StatusNote                   string
	MailSkipped                          bool
}

func (m *module) loadWithdrawal(ctx context.Context, id int64) (withdrawalDoc, error) {
	var d withdrawalDoc
	var at string
	var number sql.NullString
	err := m.d.DB.QueryRowContext(ctx, `SELECT w.id, w.received_at, w.name, w.order_ref, w.email, w.items_text, w.reason,
		o.number, w.status, w.status_note, w.mail_skipped
		FROM shop_withdrawals w LEFT JOIN shop_orders o ON o.id = w.order_id WHERE w.id = ?`, id).
		Scan(&d.ID, &at, &d.Name, &d.OrderRef, &d.Email, &d.Items, &d.Reason, &number, &d.Status, &d.StatusNote, &d.MailSkipped)
	if errors.Is(err, sql.ErrNoRows) {
		return d, errNotFound
	}
	if err != nil {
		return d, err
	}
	d.OrderNumber = number.String
	d.At, err = time.ParseInLocation(historyLayout, at, time.UTC)
	return d, err
}

// withdrawalMail baut eine Widerrufsmail aus der Warteschlange.
func (m *module) withdrawalMail(ctx context.Context, id, msgID int64, kind string) (core.Message, string, error) {
	ref := withdrawalRef(id)
	d, err := m.loadWithdrawal(ctx, id)
	if err != nil {
		return core.Message{}, ref, err
	}
	me, err := m.mailEnv(ctx)
	if err != nil {
		return core.Message{}, ref, err
	}
	switch kind {
	case mailWithdrawalReceipt:
		return core.Message{To: d.Email, Subject: mailSubjectWithdrawalReceipt, Text: withdrawalReceiptText(d, me)}, ref, nil
	case mailWithdrawalOperator:
		if me.op.Email == "" {
			return core.Message{}, ref, errors.New("keine Betreiber-E-Mail in den Betreiberangaben")
		}
		return core.Message{To: me.op.Email, Subject: mailSubjectWithdrawalNotice + " (" + ref + ")", Text: withdrawalOperatorText(d, me)}, ref, nil
	case mailWithdrawalMessage:
		var body string
		if err := m.d.DB.QueryRowContext(ctx, `SELECT body FROM shop_withdrawal_messages WHERE id = ? AND withdrawal_id = ?`, msgID, id).Scan(&body); err != nil {
			return core.Message{}, ref, err
		}
		subject := mailSubjectWithdrawalMessage
		if d.OrderRef != "" {
			subject += " zur Bestellung " + d.OrderRef
		}
		return core.Message{To: d.Email, Subject: subject, Text: withdrawalMessageText(d, me, body)}, ref, nil
	}
	return core.Message{}, ref, errors.New("shop: unbekannte Mail-Art " + kind)
}

// writeDeclaration schreibt die Erklärung so, wie sie eingegangen ist.
func writeDeclaration(b *strings.Builder, d withdrawalDoc) {
	items := d.Items
	if items == "" {
		items = "gesamter Vertrag"
	}
	reason := d.Reason
	if reason == "" {
		reason = "nicht angegeben"
	}
	fmt.Fprintf(b, "%s\n\nName: %s\nBestellnummer: %s\nE-Mail-Adresse: %s\nArtikel: %s\nGrund: %s\n",
		TextWithdrawStatement, d.Name, d.OrderRef, d.Email, items, reason)
}

// withdrawalReceiptText: Eingangsbestätigung mit Erklärung, Datum und Uhrzeit
// (R-WID-5). Neutral – sagt nichts darüber, ob es die Bestellung gibt.
func withdrawalReceiptText(d withdrawalDoc, me mailEnv) string {
	var b strings.Builder
	local, zone := viennaTime(d.At)
	fmt.Fprintf(&b, "Guten Tag %s,\n\n", d.Name)
	fmt.Fprintf(&b, "wir bestätigen den Eingang Ihrer Widerrufserklärung am %s um %s Uhr (%s).\n\n",
		local.Format("02.01.2006"), local.Format("15:04:05"), zone)
	b.WriteString("IHRE ERKLÄRUNG\n")
	writeDeclaration(&b, d)
	b.WriteString("\nDiese Nachricht bestätigt den Eingang Ihrer Erklärung. Wir prüfen den Widerruf und melden uns bei Ihnen.\n\n")
	fmt.Fprintf(&b, "Mit freundlichen Grüßen\n%s\n\n%s", me.op.Name, core.OperatorFooter(me.op, me.gisa))
	return b.String()
}

// withdrawalOperatorText: Hinweis an die Betreiberadresse mit Link in den Admin.
func withdrawalOperatorText(d withdrawalDoc, me mailEnv) string {
	var b strings.Builder
	local, zone := viennaTime(d.At)
	fmt.Fprintf(&b, "Am %s um %s Uhr (%s) ist ein Widerruf eingegangen (%s).\n\n",
		local.Format("02.01.2006"), local.Format("15:04:05"), zone, withdrawalRef(d.ID))
	if d.OrderNumber != "" {
		fmt.Fprintf(&b, "Bestellnummer und E-Mail passen zur Bestellung %s.\n\n", d.OrderNumber)
	} else {
		b.WriteString("Bestellnummer und E-Mail passen zu keiner Bestellung – bitte im Admin prüfen und ggf. zuordnen.\n\n")
	}
	writeDeclaration(&b, d)
	fmt.Fprintf(&b, "\nIm Admin öffnen:\n%s%s/%d\n\n", me.base, pathWithdrawals, d.ID)
	b.WriteString("Rückzahlung spätestens 14 Tage nach Eingang des Widerrufs (bei Waren: Zurückbehaltung bis zum Erhalt der Ware oder des Nachweises der Rücksendung möglich).\n")
	return b.String()
}

func withdrawalMessageText(d withdrawalDoc, me mailEnv, body string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Guten Tag %s,\n\n%s\n\n", d.Name, body)
	local, zone := viennaTime(d.At)
	fmt.Fprintf(&b, "Ihr Widerruf vom %s um %s Uhr (%s)", local.Format("02.01.2006"), local.Format("15:04"), zone)
	if d.OrderRef != "" {
		fmt.Fprintf(&b, " zur Bestellung %s", d.OrderRef)
	}
	b.WriteString(".\n\n")
	fmt.Fprintf(&b, "Mit freundlichen Grüßen\n%s\n\n%s", me.op.Name, core.OperatorFooter(me.op, me.gisa))
	return b.String()
}
