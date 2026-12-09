package catalog

// Build bei Bedarf (ADR-015): Für eine gültige, noch nicht gebaute Kombination
// startet der Builder den Workflow build.yml über die GitHub-API und verfolgt
// den Lauf. Die Factory baut nie selbst; das Paket erscheint nach dem Lauf
// signiert am Release und wird wie jedes andere geprüft.
//
// Token: fein abgestuft, nur actions:write auf dieses Repository, nur aus der
// Umgebungsvariable (main.go). Es steht ausschließlich im Authorization-Header;
// Fehlertexte enthalten nur Pfad und Status-Code, nie Antwort oder Header.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Zustände eines Baus (JSON-Feld "status").
const (
	BuildQueued   = "queued"
	BuildBuilding = "building"
	BuildReady    = "ready"
	BuildFailed   = "failed"
)

// Kundenmeldungen ohne Technik.
const (
	msgQueued      = "Dein Paket ist bestellt und wartet auf einen freien Bauplatz."
	msgBuilding    = "Dein Paket wird gebaut, signiert und geprüft."
	msgReady       = "Dein Paket ist fertig, signiert und geprüft."
	msgFailed      = "Das Paket konnte gerade nicht gebaut werden. Bitte versuche es in einigen Minuten erneut oder wähle eine Vorlage."
	msgUnavailable = "Diese Zusammenstellung kann gerade nicht gebaut werden. Bitte wähle eine Vorlage oder versuche es später erneut."
)

// ErrBuildUnavailable: kein Build bei Bedarf möglich (kein Token oder GitHub nicht erreichbar).
var ErrBuildUnavailable = errors.New(msgUnavailable)

// ErrNoBuild: für die Kombination läuft kein Bau.
var ErrNoBuild = errors.New("Für diese Zusammenstellung läuft kein Bau")

// BuildStatus ist die Antwort auf Start und Statusabfrage.
type BuildStatus struct {
	ID       string `json:"id"`       // Paket-Key der Kombination, z. B. "media-seo"
	Status   string `json:"status"`   // queued | building | ready | failed
	Progress int    `json:"progress"` // 0–100
	Message  string `json:"message"`
}

// buildJobs = Jobs in build.yml: check, build × 4 Plattformen, publish, record.
const buildJobs = 7

// Builder startet und verfolgt Läufe von build.yml.
type Builder struct {
	Repo     string        // "owner/name"
	APIBase  string        // Standard https://api.github.com
	Workflow string        // Standard build.yml
	Ref      string        // Branch mit dem Workflow, Standard main
	HTTP     *http.Client  // Standard: 30 s Timeout
	Retry    time.Duration // Sperre nach Fehlschlag, Standard 10 min
	PollTTL  time.Duration // Mindestabstand der Statusabfragen je Bau, Standard 10 s
	Lost     time.Duration // Lauf nach dem Start nicht gefunden → Fehler, Standard 3 min

	auth func() string // Token nur als Funktion: taucht in keiner Struct-Ausgabe (%+v) auf

	mu   sync.Mutex
	jobs map[string]*buildJob // release + " " + key
}

type buildJob struct {
	release, key, modules string
	started               time.Time
	runID                 int64
	status                string
	progress              int
	checked               time.Time
	failedAt              time.Time
}

// NewBuilder legt einen Builder für repo an. Ohne Token gibt es keinen Build
// bei Bedarf (nil).
func NewBuilder(repo, token string) *Builder {
	if token == "" {
		return nil
	}
	return &Builder{Repo: repo, auth: func() string { return token }}
}

func (b *Builder) durations() (retry, poll, lost time.Duration) {
	retry, poll, lost = b.Retry, b.PollTTL, b.Lost
	if retry <= 0 {
		retry = 10 * time.Minute
	}
	if poll <= 0 {
		poll = 10 * time.Second
	}
	if lost <= 0 {
		lost = 3 * time.Minute
	}
	return
}

func runName(release, modules string) string {
	if modules == "" {
		modules = "core"
	}
	return "Build " + release + " " + modules
}

func (j *buildJob) view() BuildStatus {
	s := BuildStatus{ID: j.key, Status: j.status, Progress: j.progress}
	switch j.status {
	case BuildQueued:
		s.Message = msgQueued
	case BuildFailed:
		s.Message, s.Progress = msgFailed, 0
	default: // building, success (Lauf fertig, Paket noch nicht im Katalog)
		s.Status, s.Message = BuildBuilding, msgBuilding
	}
	return s
}

// start startet den Bau einer Kombination oder hängt sich an einen laufenden
// an. Für dieselbe Kombination wird nie ein zweiter Lauf gestartet; nach einem
// Fehlschlag erst wieder nach der Sperrzeit.
func (b *Builder) start(ctx context.Context, release, key, modules string) (BuildStatus, error) {
	retry, _, _ := b.durations()
	id := release + " " + key
	b.mu.Lock()
	if b.jobs == nil {
		b.jobs = map[string]*buildJob{}
	}
	if j, ok := b.jobs[id]; ok {
		if j.status != BuildFailed || time.Since(j.failedAt) < retry {
			v := j.view()
			b.mu.Unlock()
			return v, nil
		}
		delete(b.jobs, id)
	}
	// Platzhalter vor dem Netzwerkzugriff: parallele Bestellungen sehen ihn
	// und starten keinen zweiten Lauf.
	j := &buildJob{release: release, key: key, modules: modules, started: time.Now(), status: BuildQueued, progress: 2}
	b.jobs[id] = j
	b.mu.Unlock()

	// Läuft schon ein Bau (z. B. vor einem Neustart der factory-api gestartet)?
	run, err := b.findRun(ctx, release, modules, time.Time{}, true)
	if err == nil && run == nil {
		err = b.dispatch(ctx, release, modules)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err != nil {
		delete(b.jobs, id)
		slog.Warn("on-demand build could not be started", "release", release, "combination", key, "err", err)
		return BuildStatus{}, ErrBuildUnavailable
	}
	if run != nil {
		j.apply(*run)
	}
	slog.Info("on-demand build requested", "release", release, "combination", key)
	return j.view(), nil
}

// status liefert den Stand eines Baus; GitHub wird höchstens alle PollTTL je
// Bau gefragt.
func (b *Builder) status(ctx context.Context, release, key, modules string) (BuildStatus, bool, error) {
	_, poll, lost := b.durations()
	id := release + " " + key
	b.mu.Lock()
	if b.jobs == nil {
		b.jobs = map[string]*buildJob{}
	}
	j, ok := b.jobs[id]
	if !ok {
		// Neustart der factory-api: laufenden Bau bei GitHub suchen
		j = &buildJob{release: release, key: key, modules: modules, status: BuildQueued, progress: 2}
	}
	if ok && (j.status == BuildFailed || time.Since(j.checked) < poll) {
		v, done := j.view(), j.status == "success"
		b.mu.Unlock()
		return v, done, nil
	}
	j.checked = time.Now()
	started, runID := j.started, j.runID
	b.mu.Unlock()

	var run *ghRun
	var err error
	if runID != 0 {
		run, err = b.getRun(ctx, runID)
	} else {
		after := started.Add(-time.Minute) // Uhrenabweichung
		if !ok {
			after = time.Time{}
		}
		run, err = b.findRun(ctx, release, modules, after, !ok)
	}
	if err != nil {
		slog.Warn("on-demand build status unavailable", "release", release, "combination", key, "err", err)
		b.mu.Lock()
		defer b.mu.Unlock()
		if !ok {
			return BuildStatus{}, false, ErrBuildUnavailable
		}
		return j.view(), j.status == "success", nil // Stand von vorher
	}
	if run == nil && !ok {
		return BuildStatus{}, false, ErrNoBuild
	}
	var completed, total int
	if run != nil && run.Status != "completed" {
		completed, total, err = b.jobProgress(ctx, run.ID)
		if err != nil {
			slog.Warn("on-demand build progress unavailable", "combination", key, "err", err)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !ok {
		if cur, exists := b.jobs[id]; exists {
			j = cur
		} else {
			b.jobs[id] = j
		}
	}
	switch {
	case run != nil:
		j.apply(*run)
		if j.status == BuildBuilding && total > 0 {
			if total < buildJobs {
				total = buildJobs
			}
			j.progress = max(j.progress, 10+completed*85/total)
		}
		if j.status == BuildFailed {
			slog.Warn("on-demand build failed", "release", release, "combination", key, "run", run.ID)
		}
	case time.Since(j.started) > lost:
		j.status, j.failedAt = BuildFailed, time.Now()
		slog.Warn("on-demand build run not found", "release", release, "combination", key)
	}
	return j.view(), j.status == "success", nil
}

func (j *buildJob) apply(r ghRun) {
	j.runID = r.ID
	switch {
	case r.Status == "completed" && r.Conclusion == "success":
		j.status, j.progress = "success", 95 // fertig, sobald der Katalog das Paket sieht
	case r.Status == "completed":
		j.status, j.failedAt = BuildFailed, time.Now()
	case r.Status == "in_progress":
		j.status = BuildBuilding
		j.progress = max(j.progress, 10)
	default: // queued, requested, waiting, pending
		j.status = BuildQueued
	}
}

// forget entfernt einen fertigen Bau (Paket liegt im Katalog).
func (b *Builder) forget(release, key string) {
	b.mu.Lock()
	delete(b.jobs, release+" "+key)
	b.mu.Unlock()
}

// ---- GitHub-API ----

type ghRun struct {
	ID           int64     `json:"id"`
	DisplayTitle string    `json:"display_title"`
	Status       string    `json:"status"`
	Conclusion   string    `json:"conclusion"`
	CreatedAt    time.Time `json:"created_at"`
}

func (b *Builder) workflow() string {
	if b.Workflow != "" {
		return b.Workflow
	}
	return "build.yml"
}

func (b *Builder) dispatch(ctx context.Context, release, modules string) error {
	ref := b.Ref
	if ref == "" {
		ref = "main"
	}
	body, _ := json.Marshal(map[string]any{
		"ref":    ref,
		"inputs": map[string]string{"version": release, "modules": modules},
	})
	_, err := b.call(ctx, http.MethodPost, "/actions/workflows/"+url.PathEscape(b.workflow())+"/dispatches", body, http.StatusNoContent, http.StatusOK)
	return err
}

// findRun sucht den neuesten Lauf mit passendem run-name, der nach after
// erstellt wurde; activeOnly lässt abgeschlossene Läufe weg.
func (b *Builder) findRun(ctx context.Context, release, modules string, after time.Time, activeOnly bool) (*ghRun, error) {
	q := url.Values{"event": {"workflow_dispatch"}, "per_page": {"50"}}
	data, err := b.call(ctx, http.MethodGet, "/actions/workflows/"+url.PathEscape(b.workflow())+"/runs?"+q.Encode(), nil, http.StatusOK)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Runs []ghRun `json:"workflow_runs"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, errors.New("Läufe: ungültige Antwort")
	}
	want := runName(release, modules)
	var best *ghRun
	for i, r := range resp.Runs {
		if r.DisplayTitle != want || r.CreatedAt.Before(after) || (activeOnly && r.Status == "completed") {
			continue
		}
		if best == nil || r.CreatedAt.After(best.CreatedAt) {
			best = &resp.Runs[i]
		}
	}
	return best, nil
}

func (b *Builder) getRun(ctx context.Context, id int64) (*ghRun, error) {
	data, err := b.call(ctx, http.MethodGet, fmt.Sprintf("/actions/runs/%d", id), nil, http.StatusOK)
	if err != nil {
		return nil, err
	}
	var r ghRun
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, errors.New("Lauf: ungültige Antwort")
	}
	return &r, nil
}

func (b *Builder) jobProgress(ctx context.Context, id int64) (completed, total int, err error) {
	data, err := b.call(ctx, http.MethodGet, fmt.Sprintf("/actions/runs/%d/jobs?per_page=50", id), nil, http.StatusOK)
	if err != nil {
		return 0, 0, err
	}
	var resp struct {
		Jobs []struct {
			Status string `json:"status"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return 0, 0, errors.New("Jobs: ungültige Antwort")
	}
	for _, j := range resp.Jobs {
		if j.Status == "completed" {
			completed++
		}
	}
	return completed, len(resp.Jobs), nil
}

// call fragt die GitHub-API des Repositorys an. Fehler nennen nur Pfad und
// Status – nie Antwort-Body oder Header (könnten das Token spiegeln).
func (b *Builder) call(ctx context.Context, method, path string, body []byte, ok ...int) ([]byte, error) {
	base := b.APIBase
	if base == "" {
		base = "https://api.github.com"
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+"/repos/"+b.Repo+path, rd)
	if err != nil {
		return nil, errors.New("GitHub-Anfrage ungültig")
	}
	req.Header.Set("User-Agent", "styrixa-factory")
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if b.auth != nil {
		req.Header.Set("Authorization", "Bearer "+b.auth())
	}
	client := b.HTTP
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	shortPath, _, _ := strings.Cut(path, "?")
	resp, err := client.Do(req)
	if err != nil {
		// *url.Error enthält nur Methode und URL (ohne Token); trotzdem nur den Kern weitergeben.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("GitHub %s %s: %w", method, shortPath, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxReleaseJSON))
	if err != nil {
		return nil, fmt.Errorf("GitHub %s %s: Antwort unvollständig", method, shortPath)
	}
	for _, code := range ok {
		if resp.StatusCode == code {
			return data, nil
		}
	}
	return nil, fmt.Errorf("GitHub %s %s: HTTP %d", method, shortPath, resp.StatusCode)
}

// ---- Katalog-Seite ----

// StartBuild prüft die Auswahl wie Select (ungültig → *SelectionError, bevor
// irgendetwas gestartet wird) und startet den Bau, falls das Paket fehlt.
func (c *Catalog) StartBuild(ctx context.Context, modules []string, target string) (BuildStatus, error) {
	p, err := c.Select(ctx, modules, target)
	if err == nil {
		key, _, _ := strings.Cut(p.ID, "_")
		return BuildStatus{ID: key, Status: BuildReady, Progress: 100, Message: msgReady}, nil
	}
	var nb *NotBuiltError
	if !errors.As(err, &nb) {
		return BuildStatus{}, err
	}
	if c.Builder == nil {
		return BuildStatus{}, ErrBuildUnavailable
	}
	return c.Builder.start(ctx, nb.Release, nb.Key, nb.Modules)
}

// BuildStatus liefert den Stand des Baus einer Kombination (Paket-Key).
func (c *Catalog) BuildStatus(ctx context.Context, key string) (BuildStatus, error) {
	if !reKey.MatchString(key) {
		return BuildStatus{}, ErrNoBuild
	}
	r, err := c.current(ctx)
	if err != nil {
		return BuildStatus{}, err
	}
	ready := BuildStatus{ID: key, Status: BuildReady, Progress: 100, Message: msgReady}
	if r.hasKey(key) {
		if c.Builder != nil {
			c.Builder.forget(r.tag, key)
		}
		return ready, nil
	}
	if c.Builder == nil {
		return BuildStatus{}, ErrBuildUnavailable
	}
	// Key → Module; nur gültige Kombinationen des Releases
	var ids []string
	if key != "core" {
		ids = strings.Split(key, "-")
	}
	if _, _, err := r.resolve(ids, firstOr(r.targets)); err != nil {
		return BuildStatus{}, ErrNoBuild
	}
	modules := strings.Join(ids, ",")
	s, done, err := c.Builder.status(ctx, r.tag, key, modules)
	if err != nil || !done {
		return s, err
	}
	// Lauf erfolgreich: Katalog neu laden, damit das Paket sichtbar wird.
	c.reloadNow(ctx)
	if r, err := c.current(ctx); err == nil && r.hasKey(key) {
		c.Builder.forget(r.tag, key)
		return ready, nil
	}
	return s, nil
}

func firstOr(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}
