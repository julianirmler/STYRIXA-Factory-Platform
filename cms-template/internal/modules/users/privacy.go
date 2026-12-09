package users

import (
	"context"
	"github.com/julianirmler/styrixa-cms/internal/core"
	"time"
)

// Datenschutz (Session 5.9): Das Aktivitätsprotokoll eines Kontos gehört zur
// Auskunft; beim Anonymisieren wird es gelöscht (das Konto selbst löscht der
// Kern, wenn es ein Kundenkonto ist).

type activityEntry struct {
	Zeit   string `json:"zeit"`
	Aktion string `json:"aktion"`
}

func (m *module) PersonalData(ctx context.Context, email string) (any, error) {
	rows, err := m.d.DB.QueryContext(ctx,
		`SELECT a.at, a.action FROM users_activity a JOIN core_users u ON u.id = a.user_id
		 WHERE u.email = ? ORDER BY a.at`, email)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []activityEntry
	for rows.Next() {
		var at int64
		var e activityEntry
		if err := rows.Scan(&at, &e.Aktion); err != nil {
			return nil, err
		}
		e.Zeit = time.Unix(at, 0).UTC().Format(time.RFC3339)
		if l, ok := actionLabels[e.Aktion]; ok {
			e.Aktion = l
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil || len(out) == 0 {
		return nil, err
	}
	return map[string]any{"aktivitaetsprotokoll": out}, nil
}

func (m *module) AnonymizeBlockers(context.Context, string) ([]string, error) { return nil, nil }

// Anonymize löscht das Protokoll nur bei Kundenkonten; bei Mitarbeiterkonten
// bleibt es (Nachvollziehbarkeit, 180 Tage), das Konto ebenso.
func (m *module) Anonymize(ctx context.Context, email string, _ time.Time) (rep core.AnonymizeReport, err error) {
	res, err := m.d.DB.ExecContext(ctx,
		`DELETE FROM users_activity WHERE user_id IN (SELECT id FROM core_users WHERE email = ? AND role = 'customer')`, email)
	if err != nil {
		return rep, err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		rep.Done = append(rep.Done, "Aktivitätsprotokoll des Kundenkontos gelöscht")
	}
	return rep, nil
}
