package shop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Kundendaten und DSGVO (Session 5.9, R-DSG-2/3).
//
// Auskunft: alles zu einer E-Mail-Adresse (Bestellungen samt Adressen,
// Zustimmungen, Belegen, Erstattungen, Mails, Downloads; Widerrufe).
//
// Anonymisieren: E-Mail, Adressen, Notizen, Sendungsnummer, Widerrufsangaben
// werden in einer Transaktion ersetzt; Download-Links und nicht versendete
// Mails gelöscht. Beträge, Steuern, Erstattungen und Belege bleiben
// unverändert – sie sind 7 Jahre aufzubewahren (§ 132 BAO, Art. 17 Abs. 3
// lit. b DSGVO). Nach Fristablauf bereinigt der Job shop.retention den
// Empfänger in den Belegen anonymisierter Bestellungen (Entscheidung 09.12.2026).
// Solange etwas offen ist (Zahlung, Versand, Widerruf, Erstattung), ist
// Anonymisieren gesperrt.

const (
	textAnonymized = "[anonymisiert]"
	retentionYears = 7
)

func init() {
	core.RegisterJob("shop.retention", 24*time.Hour, func(ctx context.Context, d core.Deps) error {
		_, err := (&module{d: d}).clearExpiredRecipients(ctx, time.Now())
		return err
	})
}

// ---------- Auskunft ----------

type exportItem struct {
	Artikel     string `json:"artikel"`
	Artikelnr   string `json:"artikelnummer,omitempty"`
	Menge       int64  `json:"menge"`
	Einzelpreis string `json:"einzelpreis"`
	Summe       string `json:"summe"`
}

type exportConsent struct {
	Art       string `json:"art"`
	Text      string `json:"text"`
	Zeitpunkt string `json:"zeitpunkt"`
}

type exportEvent struct {
	Zeit  string `json:"zeit"`
	Art   string `json:"art"`
	Daten string `json:"daten,omitempty"`
}

type exportDoc struct {
	Art        string  `json:"art"`
	Nummer     string  `json:"nummer"`
	Datum      string  `json:"datum"`
	Betrag     string  `json:"betrag"`
	Empfaenger address `json:"empfaenger"`
}

type exportRefund struct {
	Angelegt string `json:"angelegt"`
	Status   string `json:"status"`
	Betrag   string `json:"betrag"`
	Grund    string `json:"grund,omitempty"`
}

type exportMail struct {
	Art      string `json:"art"`
	Status   string `json:"status"`
	Angelegt string `json:"angelegt"`
	Gesendet string `json:"gesendet,omitempty"`
}

type exportDownload struct {
	Datei      string `json:"datei"`
	GueltigBis string `json:"gueltig_bis"`
	Abrufe     int64  `json:"abrufe"`
}

type exportOrder struct {
	Nummer         string           `json:"nummer"`
	Bestellt       string           `json:"bestellt"`
	Status         string           `json:"status"`
	Zahlung        string           `json:"zahlung"`
	Email          string           `json:"email"`
	Rechnungsadr   address          `json:"rechnungsadresse"`
	Lieferadr      *address         `json:"lieferadresse,omitempty"`
	Versandart     string           `json:"versandart,omitempty"`
	Sendungsnummer string           `json:"sendungsnummer,omitempty"`
	Positionen     []exportItem     `json:"positionen"`
	Gesamt         string           `json:"gesamtbetrag"`
	Zustimmungen   []exportConsent  `json:"zustimmungen,omitempty"`
	Rechtstexte    map[string]int64 `json:"rechtstexte_fassung,omitempty"`
	Verlauf        []exportEvent    `json:"verlauf,omitempty"`
	Belege         []exportDoc      `json:"belege,omitempty"`
	Erstattungen   []exportRefund   `json:"erstattungen,omitempty"`
	Mails          []exportMail     `json:"mails,omitempty"`
	Downloads      []exportDownload `json:"downloads,omitempty"`
	AnonymisiertAm string           `json:"anonymisiert_am,omitempty"`
}

type exportWithdrawal struct {
	Eingang       string   `json:"eingang"`
	Name          string   `json:"name"`
	Bestellnummer string   `json:"bestellnummer"`
	Email         string   `json:"email"`
	Artikel       string   `json:"artikel,omitempty"`
	Grund         string   `json:"grund,omitempty"`
	Status        string   `json:"status"`
	Mitteilungen  []string `json:"mitteilungen,omitempty"`
}

// ordersOf: IDs der Bestellungen zur Adresse (ohne Beachtung der Schreibweise).
func ordersOf(ctx context.Context, q dbQuery, email string) ([]int64, error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM shop_orders WHERE customer_email = ? COLLATE NOCASE ORDER BY id`, email)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func utcString(s string) string {
	t, err := time.ParseInLocation(historyLayout, s, time.UTC)
	if err != nil {
		return s
	}
	return t.Format(time.RFC3339)
}

// PersonalData implementiert core.PersonalData.
func (m *module) PersonalData(ctx context.Context, email string) (any, error) {
	if m.d.DB == nil {
		return nil, nil
	}
	e, err := m.env(ctx)
	if err != nil {
		return nil, err
	}
	ids, err := ordersOf(ctx, m.d.DB, email)
	if err != nil {
		return nil, err
	}
	var orders []exportOrder
	for _, id := range ids {
		o, err := m.exportOrder(ctx, e, id)
		if err != nil {
			return nil, fmt.Errorf("Bestellung %d: %w", id, err)
		}
		orders = append(orders, o)
	}
	ws, err := m.exportWithdrawals(ctx, email, ids)
	if err != nil {
		return nil, err
	}
	if len(orders) == 0 && len(ws) == 0 {
		return nil, nil
	}
	out := map[string]any{}
	if len(orders) > 0 {
		out["bestellungen"] = orders
	}
	if len(ws) > 0 {
		out["widerrufe"] = ws
	}
	return out, nil
}

func (m *module) exportOrder(ctx context.Context, e reqEnv, id int64) (exportOrder, error) {
	db := m.d.DB
	o, err := m.loadOrderDoc(ctx, id)
	if err != nil {
		return exportOrder{}, err
	}
	x := exportOrder{Nummer: o.Number, Bestellt: o.Created.Format(time.RFC3339), Status: orderStatusLabels[o.Status],
		Zahlung: providerLabels[o.Provider] + " – " + paymentStatusLabels[o.PayStatus], Email: o.Email,
		Rechnungsadr: o.Billing, Versandart: o.ShipMethod, Gesamt: e.money(o.Total), Rechtstexte: o.Legal}
	if o.HasShipping {
		s := o.Shipping
		x.Lieferadr = &s
	}
	var tracking, anon sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT tracking_number, anonymized_at FROM shop_orders WHERE id = ?`, id).Scan(&tracking, &anon); err != nil {
		return x, err
	}
	x.Sendungsnummer = tracking.String
	if anon.Valid {
		x.AnonymisiertAm = utcString(anon.String)
	}
	for _, it := range o.Items {
		x.Positionen = append(x.Positionen, exportItem{Artikel: it.Name(), Artikelnr: it.SKU, Menge: it.Qty,
			Einzelpreis: e.money(it.Unit), Summe: e.money(it.Line)})
	}
	for _, c := range o.Consents {
		x.Zustimmungen = append(x.Zustimmungen, exportConsent{Art: consentLabels[c.Kind], Text: c.Text, Zeitpunkt: c.At})
	}
	err = eachRow(ctx, db, `SELECT at, kind, data FROM shop_order_events WHERE order_id = ? ORDER BY rowid`, []any{id}, func(s rowScanner) error {
		var ev exportEvent
		if err := s.Scan(&ev.Zeit, &ev.Art, &ev.Daten); err != nil {
			return err
		}
		ev.Zeit = utcString(ev.Zeit)
		x.Verlauf = append(x.Verlauf, ev)
		return nil
	})
	if err != nil {
		return x, err
	}
	err = eachRow(ctx, db, `SELECT kind, number, issued_at, total_cents, data_json FROM shop_invoices WHERE order_id = ? ORDER BY id`, []any{id}, func(s rowScanner) error {
		var d exportDoc
		var kind, issued, data string
		var total int64
		if err := s.Scan(&kind, &d.Nummer, &issued, &total, &data); err != nil {
			return err
		}
		var doc invoiceDoc
		if err := json.Unmarshal([]byte(data), &doc); err != nil {
			return err
		}
		d.Art, d.Datum, d.Betrag, d.Empfaenger = textInvoiceTitle, utcString(issued), e.money(Cents(total)), doc.Customer
		if kind == kindCreditNote {
			d.Art = textCreditTitle
		}
		x.Belege = append(x.Belege, d)
		return nil
	})
	if err != nil {
		return x, err
	}
	err = eachRow(ctx, db, `SELECT created_at, status, amount_cents, reason FROM shop_refunds WHERE order_id = ? ORDER BY id`, []any{id}, func(s rowScanner) error {
		var rf exportRefund
		var amount int64
		if err := s.Scan(&rf.Angelegt, &rf.Status, &amount, &rf.Grund); err != nil {
			return err
		}
		rf.Angelegt, rf.Betrag = utcString(rf.Angelegt), e.money(Cents(amount))
		x.Erstattungen = append(x.Erstattungen, rf)
		return nil
	})
	if err != nil {
		return x, err
	}
	err = eachRow(ctx, db, `SELECT kind, status, created_at, COALESCE(sent_at, '') FROM shop_mail_outbox WHERE order_id = ? ORDER BY id`, []any{id}, func(s rowScanner) error {
		var ml exportMail
		if err := s.Scan(&ml.Art, &ml.Status, &ml.Angelegt, &ml.Gesendet); err != nil {
			return err
		}
		ml.Angelegt = utcString(ml.Angelegt)
		if ml.Gesendet != "" {
			ml.Gesendet = utcString(ml.Gesendet)
		}
		x.Mails = append(x.Mails, ml)
		return nil
	})
	if err != nil {
		return x, err
	}
	err = eachRow(ctx, db, `SELECT d.name, g.expires_at, g.uses FROM shop_download_grants g JOIN shop_downloads d ON d.id = g.download_id
		WHERE g.order_id = ? ORDER BY g.id`, []any{id}, func(s rowScanner) error {
		var dl exportDownload
		var exp int64
		if err := s.Scan(&dl.Datei, &exp, &dl.Abrufe); err != nil {
			return err
		}
		dl.GueltigBis = time.Unix(exp, 0).UTC().Format(time.RFC3339)
		x.Downloads = append(x.Downloads, dl)
		return nil
	})
	return x, err
}

// withdrawalFilter: Widerrufe mit der Adresse oder zu einer ihrer Bestellungen.
func withdrawalFilter(email string, orderIDs []int64) (string, []any) {
	where := "email = ? COLLATE NOCASE"
	args := []any{email}
	if len(orderIDs) > 0 {
		where += " OR order_id IN (" + strings.TrimSuffix(strings.Repeat("?,", len(orderIDs)), ",") + ")"
		for _, id := range orderIDs {
			args = append(args, id)
		}
	}
	return "(" + where + ")", args
}

func (m *module) exportWithdrawals(ctx context.Context, email string, orderIDs []int64) ([]exportWithdrawal, error) {
	where, args := withdrawalFilter(email, orderIDs)
	type wRow struct {
		id int64
		x  exportWithdrawal
	}
	var ws []wRow
	err := eachRow(ctx, m.d.DB, `SELECT id, received_at, name, order_ref, email, items_text, reason, status FROM shop_withdrawals
		WHERE `+where+` ORDER BY id`, args, func(s rowScanner) error {
		var w wRow
		if err := s.Scan(&w.id, &w.x.Eingang, &w.x.Name, &w.x.Bestellnummer, &w.x.Email, &w.x.Artikel, &w.x.Grund, &w.x.Status); err != nil {
			return err
		}
		w.x.Eingang, w.x.Status = utcString(w.x.Eingang), withdrawalStatusLabel(w.x.Status)
		ws = append(ws, w)
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]exportWithdrawal, 0, len(ws))
	for _, w := range ws {
		err := eachRow(ctx, m.d.DB, `SELECT body FROM shop_withdrawal_messages WHERE withdrawal_id = ? ORDER BY id`, []any{w.id}, func(s rowScanner) error {
			var b string
			if err := s.Scan(&b); err != nil {
				return err
			}
			w.x.Mitteilungen = append(w.x.Mitteilungen, b)
			return nil
		})
		if err != nil {
			return nil, err
		}
		out = append(out, w.x)
	}
	return out, nil
}

type rowScanner interface{ Scan(dest ...any) error }

func eachRow(ctx context.Context, q dbQuery, query string, args []any, fn func(rowScanner) error) error {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// ---------- Anonymisieren ----------

// AnonymizeBlockers implementiert core.PersonalData: offene Bestellungen,
// Widerrufe und Erstattungen (Entscheidung 09.12.2026).
func (m *module) AnonymizeBlockers(ctx context.Context, email string) ([]string, error) {
	if m.d.DB == nil {
		return nil, nil
	}
	var out []string
	add := func(query, text string, args ...any) error {
		return eachRow(ctx, m.d.DB, query, args, func(s rowScanner) error {
			var number string
			if err := s.Scan(&number); err != nil {
				return err
			}
			out = append(out, fmt.Sprintf(text, number))
			return nil
		})
	}
	if err := add(`SELECT number FROM shop_orders WHERE customer_email = ? COLLATE NOCASE AND anonymized_at IS NULL
		AND status = 'pending' ORDER BY id`, "Bestellung %s ist noch nicht bezahlt – stornieren oder Zahlung erfassen.", email); err != nil {
		return nil, err
	}
	if err := add(`SELECT number FROM shop_orders o WHERE customer_email = ? COLLATE NOCASE AND anonymized_at IS NULL
		AND status IN ('paid', 'processing') AND EXISTS (SELECT 1 FROM shop_order_items i WHERE i.order_id = o.id AND i.product_type = 'physical')
		ORDER BY id`, "Bestellung %s ist bezahlt, aber noch nicht versendet.", email); err != nil {
		return nil, err
	}
	if err := add(`SELECT DISTINCT o.number FROM shop_refunds r JOIN shop_orders o ON o.id = r.order_id
		WHERE o.customer_email = ? COLLATE NOCASE AND r.status IN ('requested', 'failed') ORDER BY o.id`,
		"Zu Bestellung %s ist eine Erstattung offen oder fehlgeschlagen.", email); err != nil {
		return nil, err
	}
	ids, err := ordersOf(ctx, m.d.DB, email)
	if err != nil {
		return nil, err
	}
	where, args := withdrawalFilter(email, ids)
	err = eachRow(ctx, m.d.DB, `SELECT id FROM shop_withdrawals WHERE `+where+
		` AND status IN ('received', 'checked', 'goods_received') ORDER BY id`, args, func(s rowScanner) error {
		var id int64
		if err := s.Scan(&id); err != nil {
			return err
		}
		out = append(out, "Widerruf "+withdrawalRef(id)+" ist noch nicht abgeschlossen (erstattet oder abgelehnt).")
		return nil
	})
	return out, err
}

// Anonymize implementiert core.PersonalData. Belege bleiben (siehe oben).
func (m *module) Anonymize(ctx context.Context, email string, now time.Time) (core.AnonymizeReport, error) {
	var rep core.AnonymizeReport
	if m.d.DB == nil {
		return rep, nil
	}
	stamp := now.UTC().Format(historyLayout)
	tx, err := m.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return rep, err
	}
	defer tx.Rollback()
	ids, err := ordersOf(ctx, tx, email)
	if err != nil {
		return rep, err
	}
	where, wargs := withdrawalFilter(email, ids)
	var orders, docs int64
	for _, id := range ids {
		res, err := tx.ExecContext(ctx, `UPDATE shop_orders SET customer_email = 'anonymisiert-' || id || '@invalid',
			billing_json = json_object('name', ?, 'street', '', 'zip', '', 'city', '', 'country', billing_country),
			shipping_json = json_object('country', ship_country), note = '', tracking_number = NULL, public_token = NULL,
			customer_user_id = NULL, anonymized_at = ?, updated_at = datetime('now') WHERE id = ?`, textAnonymized, stamp, id)
		if err != nil {
			return rep, err
		}
		n, _ := res.RowsAffected()
		orders += n
		for _, q := range []string{
			`DELETE FROM shop_download_grants WHERE order_id = ?`,
			`DELETE FROM shop_mail_outbox WHERE order_id = ? AND status != 'sent'`,
		} {
			if _, err := tx.ExecContext(ctx, q, id); err != nil {
				return rep, err
			}
		}
		var nd int64
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM shop_invoices WHERE order_id = ?`, id).Scan(&nd); err != nil {
			return rep, err
		}
		docs += nd
	}
	// Widerrufe: Angaben leeren, Mitteilungen ersetzen, offene Mails löschen.
	var wids []int64
	err = eachRow(ctx, tx, `SELECT id FROM shop_withdrawals WHERE `+where, wargs, func(s rowScanner) error {
		var id int64
		err := s.Scan(&id)
		wids = append(wids, id)
		return err
	})
	if err != nil {
		return rep, err
	}
	for _, id := range wids {
		for _, q := range []string{
			`UPDATE shop_withdrawals SET name = '` + textAnonymized + `', email = '', items_text = '', reason = '', ip_hash = '',
				anonymized_at = ?2, updated_at = datetime('now') WHERE id = ?1`,
			`UPDATE shop_withdrawal_messages SET body = '` + textAnonymized + `' WHERE withdrawal_id = ?1`,
			`DELETE FROM shop_mail_outbox WHERE withdrawal_id = ?1 AND status != 'sent'`,
		} {
			if _, err := tx.ExecContext(ctx, q, id, stamp); err != nil {
				return rep, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return rep, err
	}
	if orders > 0 {
		rep.Done = append(rep.Done, fmt.Sprintf("%d Bestellung(en) anonymisiert (Name, Anschrift, E-Mail, Sendungsnummer, Download-Links)", orders))
	}
	if len(wids) > 0 {
		rep.Done = append(rep.Done, fmt.Sprintf("%d Widerruf(e) anonymisiert", len(wids)))
	}
	if docs > 0 {
		rep.Kept = append(rep.Kept, fmt.Sprintf("%d Beleg(e) (Rechnung bzw. Rechnungskorrektur) mit Empfänger – Aufbewahrung 7 Jahre ab Ende des Ausstellungsjahres (§ 132 BAO), danach bereinigt das CMS den Empfänger automatisch", docs))
	}
	if orders > 0 {
		rep.Kept = append(rep.Kept, "Beträge, Steuern, Erstattungen und Zustimmungen der Bestellungen (Buchhaltung, OSS)")
	}
	return rep, nil
}

// ---------- Aufbewahrungsfrist der Belege ----------

// retentionOver: Die Frist endet mit Ablauf des 7. Kalenderjahres nach dem
// Ausstellungsjahr (Wiener Zeit).
func retentionOver(issued, now time.Time) bool {
	li, _ := viennaTime(issued)
	ln, _ := viennaTime(now)
	return ln.Year() > li.Year()+retentionYears
}

// clearExpiredRecipients bereinigt Belege anonymisierter Bestellungen nach
// Fristablauf: Empfänger im Snapshot ersetzen (Land bleibt), PDF löschen.
func (m *module) clearExpiredRecipients(ctx context.Context, now time.Time) (int, error) {
	if m.d.DB == nil {
		return 0, nil
	}
	type due struct {
		id             int64
		number, issued string
	}
	var list []due
	err := eachRow(ctx, m.d.DB, `SELECT v.id, v.number, v.issued_at FROM shop_invoices v JOIN shop_orders o ON o.id = v.order_id
		WHERE o.anonymized_at IS NOT NULL AND v.recipient_cleared_at IS NULL ORDER BY v.id`, nil, func(s rowScanner) error {
		var d due
		err := s.Scan(&d.id, &d.number, &d.issued)
		list = append(list, d)
		return err
	})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, d := range list {
		t, err := time.ParseInLocation(historyLayout, d.issued, time.UTC)
		if err != nil || !retentionOver(t, now) {
			continue
		}
		doc, _, _, err := m.loadInvoice(ctx, d.id)
		if err != nil {
			return n, err
		}
		doc.Customer = address{Name: textAnonymized, Country: doc.Customer.Country}
		doc.Email = ""
		b, err := json.Marshal(doc)
		if err != nil {
			return n, err
		}
		if _, err := m.d.DB.ExecContext(ctx, `UPDATE shop_invoices SET data_json = ?, pdf_sha256 = '', recipient_cleared_at = ? WHERE id = ?`,
			string(b), now.UTC().Format(historyLayout), d.id); err != nil {
			return n, err
		}
		if m.d.DataDir != "" {
			if err := os.Remove(filepath.Join(m.invoicesDir(), d.number+".pdf")); err != nil && !errors.Is(err, os.ErrNotExist) {
				return n, err
			}
		}
		n++
	}
	return n, nil
}

// ---------- Textbausteine Datenschutzerklärung (R-DSG-2) ----------

// PrivacySnippets implementiert core.PrivacySnippets.
func (m *module) PrivacySnippets(ctx context.Context, region string) []core.PrivacySnippet {
	out := []core.PrivacySnippet{
		{Title: "Bestellungen im Online-Shop", Text: `Bestellungen im Online-Shop

Wenn Sie bei uns bestellen, verarbeiten wir Ihre E-Mail-Adresse, Rechnungs- und gegebenenfalls Lieferadresse, die bestellten Artikel, die gewählte Zahl- und Versandart sowie Ihre Zustimmungen (z. B. zu den AGB) mit Zeitpunkt. Ein Kundenkonto ist dafür nicht nötig.

Zweck und Rechtsgrundlage: Abschluss und Erfüllung des Vertrags (Art. 6 Abs. 1 lit. b DSGVO), Rechnungslegung und Aufbewahrung nach Steuer- und Unternehmensrecht (Art. 6 Abs. 1 lit. c DSGVO, § 132 BAO, § 212 UGB).

Speicherdauer: Bestelldaten bis zum Ende der Gewährleistungs- und Verjährungsfristen; Rechnungen und Buchungsunterlagen 7 Jahre ab Ende des Kalenderjahres. Auf Wunsch anonymisieren wir Ihre Bestelldaten früher, soweit keine Aufbewahrungspflicht besteht.

Ihre Rechte: Auskunft, Berichtigung, Löschung, Einschränkung, Datenübertragbarkeit und Widerspruch (Art. 15–21 DSGVO); Beschwerde bei der Datenschutzbehörde ([zuständige Behörde, in Österreich: Österreichische Datenschutzbehörde, www.dsb.gv.at]).`},
		{Title: "Zahlung über Stripe", Text: `Zahlung über Stripe

Für Zahlungen mit Karte, EPS, Klarna, Apple Pay oder Google Pay nutzen wir Stripe (Stripe Payments Europe, Ltd., 1 Grand Canal Street Lower, Grand Canal Dock, Dublin, D02 H210, Irland). Beim Bezahlen werden Sie zu Stripe weitergeleitet; Ihre Zahlungsdaten gibt Stripe nicht an uns weiter. Wir übermitteln Stripe Bestellnummer, Betrag und E-Mail-Adresse.

Rechtsgrundlage: Vertragserfüllung (Art. 6 Abs. 1 lit. b DSGVO) und gesetzliche Pflichten von Stripe zur Betrugsprävention und Geldwäscheprävention (Art. 6 Abs. 1 lit. c DSGVO). Stripe ist für die Zahlungsabwicklung eigenständig verantwortlich; Daten können an Stripe, Inc. in den USA übermittelt werden, die nach dem EU-US Data Privacy Framework zertifiziert ist.

Mehr dazu: https://stripe.com/at/privacy`},
		{Title: "Zahlung per Vorkasse", Text: `Zahlung per Vorkasse

Bei Vorkasse überweisen Sie den Betrag auf unser Konto. Wir verarbeiten dabei die Angaben aus Ihrer Überweisung (Name, Kontoverbindung, Betrag, Verwendungszweck), um die Zahlung Ihrer Bestellung zuzuordnen (Art. 6 Abs. 1 lit. b und c DSGVO). Empfänger ist unsere Bank ([Name der Bank]).`},
		{Title: "Versand", Text: `Versand

Zur Zustellung geben wir Name und Lieferadresse sowie – falls der Versanddienstleister Sie über die Zustellung informiert – Ihre E-Mail-Adresse an den beauftragten Versanddienstleister weiter ([Name und Anschrift, z. B. Österreichische Post AG, Rochusplatz 1, 1030 Wien]). Rechtsgrundlage: Vertragserfüllung (Art. 6 Abs. 1 lit. b DSGVO); die E-Mail-Adresse nur, soweit für die Zustellung nötig bzw. mit Ihrer Zustimmung.`},
		{Title: "Widerruf", Text: `Widerruf

Wenn Sie über „` + core.TextWithdraw + `“ einen Vertrag widerrufen, speichern wir Name, Bestellnummer, E-Mail-Adresse, die genannten Artikel und den freiwillig angegebenen Grund mit Datum und Uhrzeit des Eingangs. Zum Schutz vor Missbrauch speichern wir außerdem einen nicht umkehrbaren Prüfwert Ihrer IP-Adresse. Zweck: Bearbeitung des Widerrufs und Nachweis des Eingangs (Art. 6 Abs. 1 lit. b und c DSGVO, § 13a FAGG).`},
	}
	if core.CustomerAccountsOn(m.d.Modules) {
		out = append(out, core.PrivacySnippet{Title: "Kundenkonto", Text: `Kundenkonto

Ein Kundenkonto ist freiwillig. Legen Sie eines an, speichern wir Ihre E-Mail-Adresse und Ihr Passwort (nur als nicht umkehrbarer Hash). Im Konto sehen Sie alle Bestellungen zu dieser E-Mail-Adresse, Rechnungen und Downloads. Für die Anmeldung setzen wir das technisch notwendige Cookie „stx_konto“.

Rechtsgrundlage: Ihre Anfrage bzw. Vertrag (Art. 6 Abs. 1 lit. b DSGVO). Sie können das Konto jederzeit selbst unter „Kundenkonto löschen“ entfernen; Ihre Bestellungen bleiben dann wie eine Bestellung ohne Konto erhalten.`})
	}
	return out
}
