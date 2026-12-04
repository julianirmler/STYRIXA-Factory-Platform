package shop

import (
	"context"
	"strconv"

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
	n, err := m.OpenOrders(ctx)
	if err != nil || n == 0 {
		return nil, err
	}
	return map[string]string{pathOrders: strconv.Itoa(n) + " offen"}, nil
}

// Tasks implementiert core.TaskSource: Solange die Bereitschaftsprüfung etwas
// meldet, ist die Kasse gesperrt (R-SYS-1). Beheben kann das nur der Admin.
func (m *module) Tasks(ctx context.Context, role string) ([]core.Task, error) {
	if role != core.RoleAdmin {
		return nil, nil
	}
	issues, err := m.readiness(ctx)
	if err != nil {
		return nil, err
	}
	if len(issues) == 0 {
		return nil, nil
	}
	text := "1 Pflichtangabe fehlt"
	if len(issues) > 1 {
		text = strconv.Itoa(len(issues)) + " Pflichtangaben fehlen"
	}
	return []core.Task{{Title: "Shop noch nicht bereit", Text: text + " – die Kasse bleibt bis dahin gesperrt.",
		Link: core.PathLegal, Level: core.TaskWarn}}, nil
}
