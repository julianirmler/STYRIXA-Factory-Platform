package shop

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Shop · Widerrufe (Session 5.7, R-WID-7): Posteingang mit Status, Zuordnung
// zur Bestellung, Mitteilung an den Kunden und Verlauf. Nur Admins. Die
// Erstattet wird in der Bestellung (5.8, invoice_admin.go); eine vollständige
// Erstattung setzt zugeordnete offene Widerrufe auf „erstattet“.

const pathWithdrawals = "/admin/shop/widerrufe"

// refundDeadline: Rückzahlung spätestens 14 Tage nach Eingang (§ 14 FAGG).
const refundDeadline = 14 * 24 * time.Hour

func (m *module) mountWithdrawals(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/shop/widerrufe", m.withdrawalList)
	mux.HandleFunc("GET /admin/shop/widerrufe/{id}", m.withdrawalDetail)
	mux.HandleFunc("POST /admin/shop/widerrufe/{id}/status", m.withdrawalSetStatus)
	mux.HandleFunc("POST /admin/shop/widerrufe/{id}/nachricht", m.withdrawalMessage)
	mux.HandleFunc("POST /admin/shop/widerrufe/{id}/bestellung", m.withdrawalAssign)
	mux.HandleFunc("POST /admin/shop/widerrufe/{id}/bestaetigung", m.withdrawalSendReceipt)
	mux.HandleFunc("POST /admin/shop/widerrufe/{id}/mail/{mail}", m.withdrawalResendMail)
}

var withdrawalStatuses = []struct{ Key, Label string }{
	{"received", "eingegangen"},
	{"checked", "geprüft – berechtigt"},
	{"goods_received", "Ware erhalten"},
	{"refunded", "erstattet"},
	{"rejected", "abgelehnt – unwirksam"},
}

func withdrawalStatusLabel(k string) string {
	for _, s := range withdrawalStatuses {
		if s.Key == k {
			return s.Label
		}
	}
	return k
}

// withdrawalFilters: Reiter der Liste (Wert von ?status=).
var withdrawalFilters = []struct{ Key, Label, Where string }{
	{"", "Offen", "status IN ('received', 'checked', 'goods_received')"},
	{"neu", "Neu", "status = 'received'"},
	{"erledigt", "Erledigt", "status IN ('refunded', 'rejected')"},
	{"alle", "Alle", "1=1"},
}

type withdrawalRow struct {
	ID                                            int64
	Ref, At, Name, Email, OrderRef, Order, Status string
	StatusKey                                     string
	Overdue                                       bool
}

func (m *module) withdrawalList(w http.ResponseWriter, r *http.Request) {
	if m.d.DB == nil || m.d.Admin == nil {
		http.Error(w, msgUnavailable, http.StatusServiceUnavailable)
		return
	}
	ctx := r.Context()
	fail := func(err error) {
		slog.Error("shop: Widerrufe", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
	}
	status := r.URL.Query().Get("status")
	var tabs []tab
	where := ""
	for _, f := range withdrawalFilters {
		var n int
		if err := m.d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM shop_withdrawals WHERE `+f.Where).Scan(&n); err != nil {
			fail(err)
			return
		}
		u := pathWithdrawals
		if f.Key != "" {
			u += "?status=" + f.Key
		}
		tabs = append(tabs, tab{Label: f.Label, URL: u, Count: n, Current: f.Key == status})
		if f.Key == status {
			where = f.Where
		}
	}
	if where == "" {
		status, where = "", withdrawalFilters[0].Where
		tabs[0].Current = true
	}
	rows, err := m.d.DB.QueryContext(ctx, `SELECT w.id, w.received_at, w.name, w.email, w.order_ref, COALESCE(o.number, ''), w.status
		FROM shop_withdrawals w LEFT JOIN shop_orders o ON o.id = w.order_id WHERE `+strings.ReplaceAll(where, "status", "w.status")+`
		ORDER BY w.id DESC LIMIT 200`)
	if err != nil {
		fail(err)
		return
	}
	defer rows.Close()
	now := time.Now()
	var list []withdrawalRow
	for rows.Next() {
		var x withdrawalRow
		if err := rows.Scan(&x.ID, &x.At, &x.Name, &x.Email, &x.OrderRef, &x.Order, &x.StatusKey); err != nil {
			fail(err)
			return
		}
		x.Ref, x.Status = withdrawalRef(x.ID), withdrawalStatusLabel(x.StatusKey)
		if t, err := time.ParseInLocation(historyLayout, x.At, time.UTC); err == nil {
			x.At = adminLocal(t)
			x.Overdue = withdrawalOpen(x.StatusKey) && now.After(t.Add(refundDeadline))
		}
		list = append(list, x)
	}
	if err := rows.Err(); err != nil {
		fail(err)
		return
	}
	m.d.Admin.Render(w, r, http.StatusOK, core.AdminPage{Title: "Shop · Widerrufe", Template: "shop/withdrawals.html", Data: struct {
		Tabs       []tab
		Rows       []withdrawalRow
		Disclaimer string
	}{tabs, list, core.LegalDisclaimer}})
}

func withdrawalOpen(status string) bool {
	return status == "received" || status == "checked" || status == "goods_received"
}

// adminLocal: „09.12.2026 14:32:05 MEZ“.
func adminLocal(t time.Time) string {
	l, z := viennaTime(t)
	return l.Format("02.01.2006 15:04:05") + " " + z
}

// ---------- Detail ----------

type withdrawalView struct {
	withdrawalDoc
	Ref, At, StatusLabel, Deadline string
	Overdue, Open                  bool
	Order                          *withdrawalOrder
	Statuses                       []struct{ Key, Label string }
	Messages                       []struct{ At, Body string }
	Mails                          []orderMailView
	Events                         []struct{ At, Data string }
	CanSendReceipt                 bool
	Error, Saved                   string
}

type withdrawalOrder struct {
	Number, Created, Status, PayStatus, Total string
	Days                                      int
	Shipped                                   bool
}

func (m *module) loadWithdrawalView(ctx context.Context, id int64) (withdrawalView, error) {
	var v withdrawalView
	d, err := m.loadWithdrawal(ctx, id)
	if err != nil {
		return v, err
	}
	v.withdrawalDoc, v.Statuses = d, withdrawalStatuses
	v.Ref, v.At, v.StatusLabel = withdrawalRef(d.ID), adminLocal(d.At), withdrawalStatusLabel(d.Status)
	v.Open = withdrawalOpen(d.Status)
	dl, _ := viennaTime(d.At.Add(refundDeadline))
	v.Deadline, v.Overdue = dl.Format("02.01.2006"), v.Open && time.Now().After(d.At.Add(refundDeadline))
	if d.OrderNumber != "" {
		e, err := m.env(ctx)
		if err != nil {
			return v, err
		}
		var o withdrawalOrder
		var created, status, pay string
		var total int64
		if err := m.d.DB.QueryRowContext(ctx, `SELECT number, created_at, status, payment_status, total_cents FROM shop_orders WHERE number = ?`,
			d.OrderNumber).Scan(&o.Number, &created, &status, &pay, &total); err != nil {
			return v, err
		}
		o.Status, o.PayStatus, o.Total = orderStatusLabels[status], paymentStatusLabels[pay], e.money(Cents(total))
		o.Shipped = status == "shipped" || status == "completed"
		if t, err := time.ParseInLocation(historyLayout, created, time.UTC); err == nil {
			o.Created, o.Days = adminLocal(t), int(d.At.Sub(t).Hours()/24)
		}
		v.Order = &o
	}
	rows, err := m.d.DB.QueryContext(ctx, `SELECT created_at, body FROM shop_withdrawal_messages WHERE withdrawal_id = ? ORDER BY id`, id)
	if err != nil {
		return v, err
	}
	for rows.Next() {
		var x struct{ At, Body string }
		if err := rows.Scan(&x.At, &x.Body); err != nil {
			rows.Close()
			return v, err
		}
		x.At = adminTime(x.At)
		v.Messages = append(v.Messages, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return v, err
	}
	mrows, err := m.d.DB.QueryContext(ctx, `SELECT id, kind, status, attempts, last_error, COALESCE(sent_at, '')
		FROM shop_mail_outbox WHERE withdrawal_id = ? ORDER BY id`, id)
	if err != nil {
		return v, err
	}
	hasReceipt := false
	for mrows.Next() {
		var mv orderMailView
		var kind string
		if err := mrows.Scan(&mv.ID, &kind, &mv.StatusKey, &mv.Attempts, &mv.Error, &mv.SentAt); err != nil {
			mrows.Close()
			return v, err
		}
		hasReceipt = hasReceipt || kind == mailWithdrawalReceipt
		mv.Kind, mv.Status, mv.SentAt = mailKindLabels[kind], mailStatusLabels[mv.StatusKey], adminTime(mv.SentAt)
		mv.CanResend = mv.StatusKey == "sent" || mv.StatusKey == "failed"
		v.Mails = append(v.Mails, mv)
	}
	mrows.Close()
	if err := mrows.Err(); err != nil {
		return v, err
	}
	v.CanSendReceipt = !hasReceipt
	erows, err := m.d.DB.QueryContext(ctx, `SELECT at, data FROM shop_withdrawal_events WHERE withdrawal_id = ? ORDER BY id`, id)
	if err != nil {
		return v, err
	}
	defer erows.Close()
	for erows.Next() {
		var x struct{ At, Data string }
		if err := erows.Scan(&x.At, &x.Data); err != nil {
			return v, err
		}
		x.At = adminTime(x.At)
		v.Events = append(v.Events, x)
	}
	return v, erows.Err()
}

func (m *module) withdrawalDetail(w http.ResponseWriter, r *http.Request) {
	m.renderWithdrawal(w, r, http.StatusOK, "", r.URL.Query().Get("gespeichert"))
}

func (m *module) renderWithdrawal(w http.ResponseWriter, r *http.Request, status int, msg, saved string) {
	if m.d.DB == nil || m.d.Admin == nil {
		http.Error(w, msgUnavailable, http.StatusServiceUnavailable)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	v, err := m.loadWithdrawalView(r.Context(), id)
	if errors.Is(err, errNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		slog.Error("shop: Widerruf", "ref", withdrawalRef(id), "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	v.Error, v.Saved = msg, saved
	m.d.Admin.Render(w, r, status, core.AdminPage{Title: "Widerruf " + v.Ref, Template: "shop/withdrawal.html", Data: v})
}

// withdrawalAction führt eine Änderung aus und leitet zurück zum Detail.
func (m *module) withdrawalAction(w http.ResponseWriter, r *http.Request, do func(ctx context.Context, tx *sql.Tx, id int64) error, saved string) {
	if m.d.DB == nil {
		http.Error(w, msgUnavailable, http.StatusServiceUnavailable)
		return
	}
	ctx := r.Context()
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	err := func() error {
		tx, err := m.d.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM shop_withdrawals WHERE id = ?`, id).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return errNotFound
		}
		if err := do(ctx, tx, id); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if errors.Is(err, errNotFound) {
		http.NotFound(w, r)
		return
	}
	if msg := userMsg(err); msg != "" {
		m.renderWithdrawal(w, r, http.StatusUnprocessableEntity, msg, "")
		return
	}
	if err != nil {
		slog.Error("shop: Widerruf ändern", "ref", withdrawalRef(id), "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	m.kickMail(r)
	http.Redirect(w, r, pathWithdrawals+"/"+strconv.FormatInt(id, 10)+"?gespeichert="+saved, http.StatusSeeOther)
}

func (m *module) withdrawalSetStatus(w http.ResponseWriter, r *http.Request) {
	status := r.PostFormValue("status")
	note := clip(cleanText(r.PostFormValue("note")), 1000)
	m.withdrawalAction(w, r, func(ctx context.Context, tx *sql.Tx, id int64) error {
		label := ""
		for _, s := range withdrawalStatuses {
			if s.Key == status {
				label = s.Label
			}
		}
		if label == "" {
			return inputError("Bitte einen Status wählen.")
		}
		if status == "rejected" && note == "" {
			return inputError("Bitte begründen, warum der Widerruf abgelehnt wird.")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE shop_withdrawals SET status = ?, status_note = ?, updated_at = datetime('now') WHERE id = ?`,
			status, note, id); err != nil {
			return err
		}
		ev := "Status: " + label
		if note != "" {
			ev += " – " + note
		}
		return addWithdrawalEvent(ctx, tx, id, ev)
	}, "status")
}

// withdrawalMessage speichert eine Mitteilung an den Kunden und reiht die Mail ein.
func (m *module) withdrawalMessage(w http.ResponseWriter, r *http.Request) {
	body := clip(cleanText(r.PostFormValue("body")), 5000)
	m.withdrawalAction(w, r, func(ctx context.Context, tx *sql.Tx, id int64) error {
		if body == "" {
			return inputError("Bitte einen Text für die Mitteilung eingeben.")
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO shop_withdrawal_messages (withdrawal_id, body) VALUES (?, ?)`, id, body)
		if err != nil {
			return err
		}
		mid, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if err := addWithdrawalEvent(ctx, tx, id, "Mitteilung an den Kunden verfasst"); err != nil {
			return err
		}
		return enqueueWithdrawalMail(ctx, tx, id, mid, mailWithdrawalMessage, time.Now())
	}, "nachricht")
}

// withdrawalAssign ordnet den Widerruf einer Bestellung zu (z. B. wenn der
// Kunde eine andere E-Mail-Adresse angegeben hat) oder löst die Zuordnung.
func (m *module) withdrawalAssign(w http.ResponseWriter, r *http.Request) {
	number := normalizeOrderRef(r.PostFormValue("number"))
	m.withdrawalAction(w, r, func(ctx context.Context, tx *sql.Tx, id int64) error {
		if number == "" {
			if _, err := tx.ExecContext(ctx, `UPDATE shop_withdrawals SET order_id = NULL, updated_at = datetime('now') WHERE id = ?`, id); err != nil {
				return err
			}
			return addWithdrawalEvent(ctx, tx, id, "Zuordnung zur Bestellung gelöst")
		}
		var orderID int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM shop_orders WHERE number = ?`, number).Scan(&orderID)
		if errors.Is(err, sql.ErrNoRows) {
			return inputError("Keine Bestellung mit der Nummer " + number + " gefunden.")
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE shop_withdrawals SET order_id = ?, updated_at = datetime('now') WHERE id = ?`, orderID, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO shop_order_events (order_id, kind, data) VALUES (?, 'withdrawal', ?)`,
			orderID, "Widerruf "+withdrawalRef(id)+" im Admin zugeordnet"); err != nil {
			return err
		}
		return addWithdrawalEvent(ctx, tx, id, "Im Admin der Bestellung "+number+" zugeordnet")
	}, "bestellung")
}

// withdrawalSendReceipt sendet die Eingangsbestätigung nachträglich (z. B.
// nachdem das Rate-Limit den Versand verhindert hat).
func (m *module) withdrawalSendReceipt(w http.ResponseWriter, r *http.Request) {
	m.withdrawalAction(w, r, func(ctx context.Context, tx *sql.Tx, id int64) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM shop_mail_outbox WHERE withdrawal_id = ? AND kind = ?`,
			id, mailWithdrawalReceipt).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return inputError("Die Eingangsbestätigung ist bereits eingereiht – bei Bedarf unten „Erneut senden“ wählen.")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE shop_withdrawals SET mail_skipped = 0 WHERE id = ?`, id); err != nil {
			return err
		}
		if err := addWithdrawalEvent(ctx, tx, id, "Eingangsbestätigung im Admin ausgelöst"); err != nil {
			return err
		}
		return enqueueWithdrawalMail(ctx, tx, id, 0, mailWithdrawalReceipt, time.Now())
	}, "mail")
}

func (m *module) withdrawalResendMail(w http.ResponseWriter, r *http.Request) {
	mailID, _ := strconv.ParseInt(r.PathValue("mail"), 10, 64)
	m.withdrawalAction(w, r, func(ctx context.Context, tx *sql.Tx, id int64) error {
		res, err := tx.ExecContext(ctx, `UPDATE shop_mail_outbox SET status = 'pending', attempts = 0, next_at = ?, last_error = ''
			WHERE id = ? AND withdrawal_id = ? AND status IN ('sent', 'failed')`, time.Now().UTC().Format(historyLayout), mailID, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return inputError("Diese Mail kann gerade nicht erneut gesendet werden – bitte die Seite neu laden.")
		}
		return nil
	}, "mail")
}

// ---------- Übersicht ----------

// withdrawalTasks: neue und überfällige Widerrufe für „Zu erledigen“.
func (m *module) withdrawalTasks(ctx context.Context, now time.Time) ([]core.Task, error) {
	var out []core.Task
	var fresh, overdue int
	if err := m.d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM shop_withdrawals WHERE status = 'received'`).Scan(&fresh); err != nil {
		return nil, err
	}
	if err := m.d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM shop_withdrawals WHERE status IN ('received', 'checked', 'goods_received')
		AND received_at < ?`, now.UTC().Add(-refundDeadline).Format(historyLayout)).Scan(&overdue); err != nil {
		return nil, err
	}
	if overdue > 0 {
		out = append(out, core.Task{Title: "Widerruf: Rückzahlungsfrist überschritten", Link: pathWithdrawals, Level: core.TaskWarn, Icon: "alert",
			Text: plural(overdue, "Widerruf ist", "Widerrufe sind") + " seit über 14 Tagen offen – die Rückzahlung ist fällig."})
	}
	if fresh > 0 {
		out = append(out, core.Task{Title: "Neuer Widerruf", Link: pathWithdrawals + "?status=neu", Level: core.TaskWarn, Icon: "alert",
			Text: plural(fresh, "Widerruf wartet", "Widerrufe warten") + " auf Prüfung. Rückzahlung spätestens 14 Tage nach Eingang."})
	}
	var failed int
	if err := m.d.DB.QueryRowContext(ctx, `SELECT COUNT(DISTINCT withdrawal_id) FROM shop_mail_outbox WHERE status = 'failed' AND withdrawal_id IS NOT NULL`).Scan(&failed); err != nil {
		return nil, err
	}
	if failed > 0 {
		out = append(out, core.Task{Title: "Widerrufsmail nicht gesendet", Link: pathWithdrawals + "?status=alle", Level: core.TaskWarn, Icon: "alert",
			Text: plural(failed, "Widerruf hat", "Widerrufe haben") + " eine Mail, die nicht zugestellt werden konnte – Mail-Einstellungen prüfen und im Widerruf „Erneut senden“ wählen."})
	}
	return out, nil
}

// newWithdrawals zählt unbearbeitete Widerrufe (Badge in der Navigation).
func (m *module) newWithdrawals(ctx context.Context) (int, error) {
	var n int
	err := m.d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM shop_withdrawals WHERE status = 'received'`).Scan(&n)
	return n, err
}
