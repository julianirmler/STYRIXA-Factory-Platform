package core

import (
	"context"
	"log/slog"
	"strconv"
	"time"
)

// Schnittstellen für die Admin-Übersicht und die Navigation (Session D.1).
// Module melden Aufgaben, Zahlen und Badges, ohne dass sich Übersicht und
// Module kennen (Regel 2: Kommunikation nur über internal/core).

// Task ist ein Eintrag in „Zu erledigen“.
type Task struct {
	Title string // kurz, z. B. „Shop noch nicht bereit“
	Text  string // ein Satz Erklärung
	Link  string // Admin-Pfad zur Behebung
	Level string // TaskWarn oder TaskInfo
	Icon  string // Name aus adminIcons, leer = nach Level
}

// Stufen einer Aufgabe.
const (
	TaskWarn = "warn" // blockiert etwas (z. B. Kasse gesperrt)
	TaskInfo = "info" // Empfehlung
)

// TaskSource implementiert ein Modul, das Aufgaben meldet. role ist die Rolle
// des angemeldeten Kontos; das Modul liefert nur, was diese Rolle beheben kann.
type TaskSource interface {
	Tasks(ctx context.Context, role string) ([]Task, error)
}

// CollectTasks fragt alle Module ab: Warnungen zuerst, sonst in
// Modul-Reihenfolge. Scheitert ein Modul, steht dafür ein Warn-Eintrag in der
// Liste – die Übersicht bleibt erreichbar.
func CollectTasks(ctx context.Context, mods []Module, role string) []Task {
	var warn, info []Task
	for _, m := range mods {
		ts, ok := m.(TaskSource)
		if !ok {
			continue
		}
		got, err := ts.Tasks(ctx, role)
		if err != nil {
			slog.Error("admin: Aufgaben nicht lesbar", "module", m.ID(), "err", err)
			got = []Task{{Title: "Aufgaben gerade nicht prüfbar",
				Text: "Ein Bereich konnte seine offenen Punkte nicht melden. Bitte später erneut versuchen.", Level: TaskWarn}}
		}
		for _, t := range got {
			if t.Icon == "" {
				t.Icon = "file-text"
				if t.Level == TaskWarn {
					t.Icon = "alert"
				}
			}
			if t.Level == TaskWarn {
				warn = append(warn, t)
			} else {
				info = append(info, t)
			}
		}
	}
	return append(warn, info...)
}

// NavBadges implementiert ein Modul, das kurze Hinweise an Einträge der
// Admin-Navigation hängt: Pfad → Text, z. B. {"/admin/shop/orders": "3 offen"}.
type NavBadges interface {
	NavBadges(ctx context.Context) (map[string]string, error)
}

// PageStats implementiert das Modul, das die Seiten verwaltet (Content).
type PageStats interface {
	PageCounts(ctx context.Context) (PageCounts, error)
	// RecentPages liefert die zuletzt geänderten Seiten, neueste zuerst.
	RecentPages(ctx context.Context, n int) ([]RecentPage, error)
}

// PageCounts zählt Seiten: veröffentlicht und nie veröffentlicht (Entwurf).
type PageCounts struct {
	Published, Drafts int
}

// RecentPage ist eine zuletzt geänderte Seite.
type RecentPage struct {
	Title   string
	Link    string // Admin-Pfad zum Bearbeiten
	Changed time.Time
}

// OrderStats implementiert der Shop.
type OrderStats interface {
	// OpenOrders zählt Bestellungen, die noch bearbeitet werden müssen.
	OpenOrders(ctx context.Context) (int, error)
}

// RelativeDay beschreibt einen Zeitpunkt grob relativ zu now (de-AT):
// „heute“, „gestern“, „vor 3 Tagen“, „vor 2 Wochen“, sonst das Datum.
func RelativeDay(t, now time.Time) string {
	loc := now.Location()
	y1, m1, d1 := t.In(loc).Date()
	y2, m2, d2 := now.Date()
	// Kalendertage; +12 h gleicht Sommerzeit-Tage (23/25 h) aus.
	days := int((time.Date(y2, m2, d2, 0, 0, 0, 0, loc).Sub(time.Date(y1, m1, d1, 0, 0, 0, 0, loc)) + 12*time.Hour) / (24 * time.Hour))
	switch {
	case days <= 0:
		return "heute"
	case days == 1:
		return "gestern"
	case days < 7:
		return "vor " + strconv.Itoa(days) + " Tagen"
	case days < 14:
		return "vor 1 Woche"
	case days < 35:
		return "vor " + strconv.Itoa(days/7) + " Wochen"
	}
	return t.In(loc).Format("02.01.2006")
}
