package shop

import (
	"context"
	"strconv"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Admin-Übersicht und Navigation (Session D.1): offene Bestellungen als Zahl
// und Badge, Shop-Bereitschaft als Aufgabe.

var (
	_ core.TaskSource = (*module)(nil)
	_ core.NavBadges  = (*module)(nil)
	_ core.OrderStats = (*module)(nil)
)

const pathOrders = "/admin/shop/orders"

// OpenOrders implementiert core.OrderStats: Bestellungen, die noch jemand
// anfassen muss (auf Zahlung wartend, bezahlt, in Bearbeitung).
func (m *module) OpenOrders(ctx context.Context) (int, error) {
	if m.d.DB == nil {
		return 0, nil
	}
	var n int
	err := m.d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM shop_orders WHERE status IN ('pending', 'paid', 'processing')`).Scan(&n)
	return n, err
}

// NavBadges implementiert core.NavBadges. Die Bestellungen sieht nur der Admin.
func (m *module) NavBadges(ctx context.Context) (map[string]string, error) {
	if !core.IsAdmin(ctx) {
		return nil, nil
	}
	out := map[string]string{}
	n, err := m.OpenOrders(ctx)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		out[pathOrders] = strconv.Itoa(n) + " offen"
	}
	if m.d.DB != nil {
		if n, err = m.newWithdrawals(ctx); err != nil {
			return nil, err
		}
		if n > 0 {
			out[pathWithdrawals] = strconv.Itoa(n) + " neu"
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// Tasks implementiert core.TaskSource: Solange die Bereitschaftsprüfung etwas
// meldet, ist die Kasse gesperrt (R-SYS-1). Beheben kann das nur der Admin.
func (m *module) Tasks(ctx context.Context, role string) ([]core.Task, error) {
	if role != core.RoleAdmin {
		return nil, nil
	}
	var out []core.Task
	issues, err := m.readiness(ctx)
	if err != nil {
		return nil, err
	}
	if len(issues) > 0 {
		text := "1 Pflichtangabe fehlt"
		if len(issues) > 1 {
			text = strconv.Itoa(len(issues)) + " Pflichtangaben fehlen"
		}
		out = append(out, core.Task{Title: "Shop noch nicht bereit", Text: text + " – die Kasse bleibt bis dahin gesperrt.",
			Link: core.PathLegal, Level: core.TaskWarn})
	}
	orders, err := m.orderTasks(ctx, time.Now())
	return append(out, orders...), err
}

// prepaymentStale: Vorkasse-Bestellungen ohne Zahlung werden nie automatisch
// storniert (Entscheidung 08.12.2026); nach dieser Zeit erinnert eine Aufgabe.
const prepaymentStale = 14 * 24 * time.Hour

// orderTasks: Überverkauf und lange offene Vorkasse-Bestellungen.
func (m *module) orderTasks(ctx context.Context, now time.Time) ([]core.Task, error) {
	if m.d.DB == nil {
		return nil, nil
	}
	out, err := m.withdrawalTasks(ctx, now)
	if err != nil {
		return nil, err
	}
	rt, err := m.refundTasks(ctx)
	if err != nil {
		return nil, err
	}
	out = append(out, rt...)
	var oversold, stale int
	if err := m.d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM shop_orders WHERE oversold = 1 AND status IN ('paid', 'processing')`).Scan(&oversold); err != nil {
		return nil, err
	}
	if oversold > 0 {
		out = append(out, core.Task{Title: "Überverkauf prüfen", Link: pathOrders + "?status=ueberverkauf", Level: core.TaskWarn, Icon: "package",
			Text: plural(oversold, "bezahlte Bestellung braucht", "bezahlte Bestellungen brauchen") + " mehr Ware, als auf Lager war – bitte nachbestellen oder mit dem Kunden klären."})
	}
	if err := m.d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM shop_orders WHERE payment_provider = 'prepayment'
		AND status = 'pending' AND payment_status = 'open' AND created_at < ?`, now.UTC().Add(-prepaymentStale).Format(historyLayout)).Scan(&stale); err != nil {
		return nil, err
	}
	if stale > 0 {
		out = append(out, core.Task{Title: "Vorkasse offen seit über 14 Tagen", Link: pathOrders + "?status=pending", Level: core.TaskInfo, Icon: "shopping-cart",
			Text: plural(stale, "Bestellung wartet", "Bestellungen warten") + " auf Zahlung – Zahlungseingang prüfen oder stornieren."})
	}
	var failed int
	if err := m.d.DB.QueryRowContext(ctx, `SELECT COUNT(DISTINCT order_id) FROM shop_mail_outbox WHERE status = 'failed' AND order_id IS NOT NULL`).Scan(&failed); err != nil {
		return nil, err
	}
	if failed > 0 {
		out = append(out, core.Task{Title: "Bestellmail nicht gesendet", Link: pathOrders, Level: core.TaskWarn, Icon: "alert",
			Text: plural(failed, "Bestellung hat", "Bestellungen haben") + " eine Mail, die nicht zugestellt werden konnte – Mail-Einstellungen prüfen und in der Bestellung „Erneut senden“ wählen."})
	}
	tt, err := m.mailTimeoutTask(ctx)
	if err != nil {
		return nil, err
	}
	out = append(out, tt...)
	missing, err := m.missingLabelImages(ctx)
	if err != nil {
		return nil, err
	}
	if missing > 0 {
		out = append(out, core.Task{Title: "Garantielabel-Bild fehlt", Link: pathProducts, Level: core.TaskInfo, Icon: "package",
			Text: plural(missing, "aktives Produkt braucht", "aktive Produkte brauchen") + " ein aktuelles Garantielabel-Bild für die Bestellbestätigung – Produkt im Admin öffnen, das Bild entsteht dabei automatisch."})
	}
	return out, nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// mailTimeoutTask meldet Mails, die am Zeitlimit scheitern – meist eine
// Bestellbestätigung mit PDF auf Webspace (CGI), wo nach einer Anfrage nur
// wenige Sekunden bleiben. Abhilfe ist der Cron-Aufruf (Admin „Website“).
func (m *module) mailTimeoutTask(ctx context.Context) ([]core.Task, error) {
	var n int
	if err := m.d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM shop_mail_outbox
		WHERE status <> 'sent' AND last_error LIKE ?`, outboxTimeoutPrefix+"%").Scan(&n); err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, nil
	}
	cron := ""
	if m.d.Settings != nil {
		var err error
		if cron, err = m.d.Settings.Get(ctx, core.KeyCronTokenHash); err != nil {
			return nil, err
		}
	}
	if cron == "" {
		return []core.Task{{Title: "Cron-Aufruf einrichten", Link: core.PathSite + "#cron", Level: core.TaskWarn, Icon: "alert",
			Text: plural(n, "Mail scheitert", "Mails scheitern") + " am Zeitlimit – Mails mit PDF brauchen länger, als der Webserver nach einem Seitenaufruf Zeit lässt. Bitte unter „Website“ einen Cron-Aufruf einrichten; dann gehen sie automatisch hinaus."}}, nil
	}
	return []core.Task{{Title: "Mails scheitern am Zeitlimit", Link: core.PathSite + "#mail", Level: core.TaskWarn, Icon: "alert",
		Text: plural(n, "Mail scheitert", "Mails scheitern") + " trotz Cron-Aufruf am Zeitlimit – bitte prüfen, ob der Cron-Job beim Hoster läuft und der Mailserver erreichbar ist."}}, nil
}
