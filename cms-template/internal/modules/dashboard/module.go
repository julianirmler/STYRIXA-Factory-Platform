// Package dashboard ist Pflichtmodul 01 (mod_dashboard): Admin-Startseite mit
// cookiefreier Besucherzählung (Tag × Pfad), Status und Schnellzugriffen.
// Es wird nur über cmd/styrixa/mod_dashboard.go (//go:build mod_dashboard)
// importiert.
package dashboard

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

//go:embed migrations/*.sql
var migrations embed.FS

//go:embed templates/*.html
var templates embed.FS

//go:embed static/*.css
var static embed.FS

type module struct {
	d  core.Deps
	st *store
}

func (*module) ID() string         { return "dashboard" }
func (*module) Requires() []string { return nil }
func (*module) Migrations() fs.FS {
	sub, _ := fs.Sub(migrations, "migrations")
	return sub
}

func (*module) Templates() fs.FS {
	sub, _ := fs.Sub(templates, "templates")
	return sub
}

func (*module) Assets() fs.FS {
	sub, _ := fs.Sub(static, "static")
	return sub
}

// Der Navigationseintrag „Übersicht“ (/admin) kommt vom Kern.
func (*module) AdminNav() []core.NavItem { return nil }

// AdminHome: Dieses Modul liefert GET /admin (core.AdminHome).
func (*module) AdminHome() {}

func (m *module) Mount(mux *http.ServeMux, d core.Deps) {
	m.d = d
	if d.DB != nil {
		m.st = &store{db: d.DB}
	}
	mux.Handle("GET /admin", core.RequireRole(core.RoleAuthor, m.home))
	mux.Handle("GET /admin/{$}", core.RequireRole(core.RoleAuthor, m.home))
}

// CountHit implementiert core.HitCounter.
func (m *module) CountHit(ctx context.Context, h core.Hit) error {
	if m.st == nil {
		return nil
	}
	return m.st.count(ctx, h)
}

type homeView struct {
	Views7, Views30 int64
	Trend           string // „+12 % zur Vorwoche“, leer ohne Vergleich
	TrendUp         bool
	Days            []dayCount
	MaxDay          int64 // für die Balkenhöhe
	Top             []pageCount
	Version         string
	DBSize          string
	Job             *core.JobRun
	JobAt           string
	Error           string
	Date            string // „Donnerstag, 3. Dezember“

	Pages  *core.PageCounts // nil = kein Modul mit Seiten
	Orders *int             // nil = kein Shop (oder keine Berechtigung)
	Media  bool             // „Bild hochladen“ anzeigen
	Tasks  []core.Task
	Recent []recentRow
}

type recentRow struct {
	Title, Link, When string
}

var (
	weekdays = [...]string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"}
	months   = [...]string{"Jänner", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"}
)

// longDate: „Donnerstag, 3. Dezember“ (de-AT: Jänner).
func longDate(t time.Time) string {
	return weekdays[t.Weekday()] + ", " + strconv.Itoa(t.Day()) + ". " + months[t.Month()-1]
}

// trend vergleicht zwei Wochen: „+25 % zur Vorwoche“; ohne Vorwoche leer.
func trend(now, prev int64) (string, bool) {
	if prev <= 0 {
		return "", false
	}
	pct := (now - prev) * 100 / prev
	if pct >= 0 {
		return "+" + strconv.FormatInt(pct, 10) + " % zur Vorwoche", true
	}
	return "−" + strconv.FormatInt(-pct, 10) + " % zur Vorwoche", false
}

// recentMax: so viele Seiten zeigt „Zuletzt geändert“.
const recentMax = 5

func (m *module) home(w http.ResponseWriter, r *http.Request) {
	if m.st == nil || m.d.Admin == nil {
		http.Error(w, "Diese Seite ist noch nicht verfügbar.", http.StatusServiceUnavailable)
		return
	}
	ctx := r.Context()
	now := time.Now()
	if m.st.now != nil {
		now = m.st.now()
	}
	v := homeView{Version: core.Version, Date: longDate(now)}
	err := m.load(ctx, &v)
	if err == nil {
		err = m.loadModules(ctx, &v, now)
	}
	code := http.StatusOK
	if err != nil {
		slog.Error("dashboard", "err", err)
		code, v.Error = http.StatusInternalServerError, "Die Statistik ist gerade nicht lesbar – bitte später erneut versuchen."
	}
	m.d.Admin.Render(w, r, code, core.AdminPage{Title: "Übersicht", Template: "dashboard/home.html", Data: v})
}

// loadModules holt Zahlen und Aufgaben anderer Module über Kern-Schnittstellen.
func (m *module) loadModules(ctx context.Context, v *homeView, now time.Time) error {
	role := core.CurrentRole(ctx)
	v.Tasks = core.CollectTasks(ctx, m.d.Modules, role)
	for _, mod := range m.d.Modules {
		switch x := mod.(type) {
		case core.PageStats:
			c, err := x.PageCounts(ctx)
			if err != nil {
				return err
			}
			v.Pages = &c
			recent, err := x.RecentPages(ctx, recentMax)
			if err != nil {
				return err
			}
			for _, p := range recent {
				v.Recent = append(v.Recent, recentRow{Title: p.Title, Link: p.Link, When: core.RelativeDay(p.Changed, now)})
			}
		}
		if os, ok := mod.(core.OrderStats); ok && core.IsAdmin(ctx) {
			n, err := os.OpenOrders(ctx)
			if err != nil {
				return err
			}
			v.Orders = &n
		}
	}
	v.Media = core.Has("media") && core.HasRole(ctx, core.RoleEditor)
	return nil
}

func (m *module) load(ctx context.Context, v *homeView) (err error) {
	if v.Views7, err = m.st.total(ctx, 7); err != nil {
		return err
	}
	if v.Views30, err = m.st.total(ctx, 30); err != nil {
		return err
	}
	views14, err := m.st.total(ctx, 14)
	if err != nil {
		return err
	}
	v.Trend, v.TrendUp = trend(v.Views7, views14-v.Views7)
	if v.Days, err = m.st.daily(ctx, 7); err != nil {
		return err
	}
	for _, d := range v.Days {
		v.MaxDay = max(v.MaxDay, d.Count)
	}
	for i := range v.Days {
		v.Days[i].Height = barHeight(v.Days[i].Count, v.MaxDay)
	}
	if n := len(v.Days); n > 0 {
		v.Days[n-1].Today = true
	}
	if v.Top, err = m.st.topPages(ctx, 30); err != nil {
		return err
	}
	size, err := m.st.dbSize(ctx)
	if err != nil {
		return err
	}
	v.DBSize = formatBytes(size)
	job, ok, err := core.LastJobRun(ctx, m.st.db)
	if err != nil {
		return err
	}
	if ok {
		v.Job, v.JobAt = &job, job.At.Format("02.01.2006 15:04")
	}
	return nil
}

// barHeight: Balkenhöhe in Zehnteln (CSS-Klassen h-0 … h-10; Inline-Styles
// verbietet die Admin-CSP). Ein Tag mit Aufrufen bekommt mindestens h-1.
func barHeight(n, maxN int64) int {
	if n <= 0 || maxN <= 0 {
		return 0
	}
	h := int((n*10 + maxN/2) / maxN)
	return max(1, min(10, h))
}

// formatBytes: deutsche Schreibweise, z. B. „1,4 MB“.
func formatBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return decimal(float64(n)/(1<<30)) + " GB"
	case n >= 1<<20:
		return decimal(float64(n)/(1<<20)) + " MB"
	case n >= 1<<10:
		return decimal(float64(n)/(1<<10)) + " KB"
	}
	return fmt.Sprintf("%d Bytes", n)
}

func decimal(f float64) string {
	s := fmt.Sprintf("%.1f", f)
	for i := range s {
		if s[i] == '.' {
			return s[:i] + "," + s[i+1:]
		}
	}
	return s
}

func init() {
	core.Register(&module{})
	core.RegisterJob("dashboard.prune_hits", 24*time.Hour, func(ctx context.Context, d core.Deps) error {
		_, err := (&store{db: d.DB}).prune(ctx)
		return err
	})
}
