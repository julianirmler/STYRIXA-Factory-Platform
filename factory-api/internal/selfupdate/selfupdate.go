// Package selfupdate aktualisiert eine installierte Factory selbst (F.2,
// ADR-017): Paket vom GitHub-Release laden, Signatur und SHA-256 prüfen, in
// einen neuen Release-Ordner entpacken, den Symlink current umstellen, den
// Dienst neu starten und auf /healthz warten. Wird das neue Programm nicht
// gesund, ist sofort wieder die vorherige Version aktiv.
//
// Ordner (wie beim SSH-Deploy der CMS, internal/deploy):
//
//	<base>/releases/<20261213T101500Z>/factory-api   + VERSION
//	<base>/current -> releases/<…>
//	<base>/update.lock                               (nur während eines Updates)
//
// Vertrauenskette wie bei den CMS-Paketen: SHA256SUMS ist mit
// catalog.ReleasePublicKey signiert, nur darin genannte Pakete gelten. Version
// und Kanal stammen aus dem signierten Dateinamen
// styrixa-factory_<version>_<goos>_<goarch>.tar.gz, nie aus der GitHub-API.
package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/julianirmler/styrixa-factory-platform/factory-api/internal/catalog"
	"github.com/julianirmler/styrixa-factory-platform/factory-api/internal/deploy"
)

const (
	// BinaryName ist der Name des Programms im Paket und im Release-Ordner.
	BinaryName = "factory-api"
	// EdgeTag ist das Vorab-Release, das jeder Push auf main überschreibt.
	EdgeTag = "factory-edge"
	// StableTagPrefix: Tags der veröffentlichten Factory-Releases.
	StableTagPrefix = "factory-v"
	// VersionHeader trägt die laufende Version in /healthz (nur über Loopback).
	VersionHeader = "X-Styrixa-Factory-Version"

	maxReleaseJSON = 4 << 20
	maxSums        = 64 << 10
	maxSig         = 1 << 10
	maxPackage     = 128 << 20
	staleLock      = 30 * time.Minute
)

// Kanäle
const (
	ChannelEdge   = "edge"
	ChannelStable = "stable"
)

var (
	// ErrTampered: Paket passt nicht zur signierten Prüfsumme.
	ErrTampered = errors.New("Paket entspricht nicht der signierten Prüfsumme")
	// ErrBusy: ein anderes Update läuft gerade.
	ErrBusy = errors.New("ein anderes Update läuft gerade (update.lock)")

	reEdge   = regexp.MustCompile(`^edge-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{7,40}$`)
	reStable = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)
)

// PackageName ist der Dateiname eines Factory-Pakets im Release.
func PackageName(version, goos, goarch string) string {
	return fmt.Sprintf("styrixa-factory_%s_%s_%s.tar.gz", version, goos, goarch)
}

// ValidVersion prüft, ob version zum Kanal passt: edge-<zeit>-<commit> bzw. X.Y.Z.
func ValidVersion(channel, version string) bool {
	switch channel {
	case ChannelEdge:
		return reEdge.MatchString(version)
	case ChannelStable:
		return reStable.MatchString(version)
	}
	return false
}

// older meldet, ob a älter als b ist – nur innerhalb desselben Schemas
// (edge nach Zeitstempel, stable nach Versionsnummer). Ein Kanalwechsel ist
// kein Downgrade.
func older(a, b string) bool {
	switch {
	case reEdge.MatchString(a) && reEdge.MatchString(b):
		return a[5:21] < b[5:21]
	case reStable.MatchString(a) && reStable.MatchString(b):
		pa, pb := strings.Split(a, "."), strings.Split(b, ".")
		for i := range 3 {
			x, _ := strconv.Atoi(pa[i])
			y, _ := strconv.Atoi(pb[i])
			if x != y {
				return x < y
			}
		}
	}
	return false
}

// Updater führt ein Update aus. Leere Felder bekommen sinnvolle Standardwerte.
type Updater struct {
	Repo      string       // z. B. julianirmler/STYRIXA-Factory-Platform
	APIBase   string       // leer = https://api.github.com
	HTTP      *http.Client // leer = Client mit 10 Min. Zeitlimit
	PublicKey string       // leer = catalog.ReleasePublicKey
	Base      string       // Installationsordner, z. B. ~/factory
	GOOS      string       // leer = runtime.GOOS
	GOARCH    string       // leer = runtime.GOARCH

	// Restart startet den Dienst neu (Standard: systemctl --user restart <Service>).
	Restart func(ctx context.Context) error
	Service string // systemd-User-Unit, Standard styrixa-factory
	// NoRestart: nur installieren und umschalten (Erstinstallation vor dem Anlegen der Unit).
	NoRestart bool

	HealthURL      string        // Standard http://127.0.0.1:8090/healthz
	HealthAttempts int           // Standard 30
	HealthPause    time.Duration // Standard 1 s

	Now func() time.Time
	Log func(format string, args ...any) // Fortschritt für den Betreiber (stdout)
}

// Result beschreibt den Ausgang eines Updates.
type Result struct {
	Version    string // Version im Release
	Previous   string // vorher installierte Version (leer = Erstinstallation)
	Updated    bool   // neue Version ist aktiv
	RolledBack bool   // neue Version war nicht gesund, vorherige wieder aktiv
}

func (u *Updater) logf(format string, args ...any) {
	if u.Log != nil {
		u.Log(format, args...)
	}
}

func (u *Updater) client() *http.Client {
	if u.HTTP != nil {
		return u.HTTP
	}
	return &http.Client{Timeout: 10 * time.Minute}
}

func (u *Updater) now() time.Time {
	if u.Now != nil {
		return u.Now()
	}
	return time.Now()
}

func (u *Updater) platform() (string, string) {
	goos, goarch := u.GOOS, u.GOARCH
	if goos == "" {
		goos = runtime.GOOS
	}
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	return goos, goarch
}

// Installed liefert die Version, auf die current zeigt (leer = nichts installiert).
func Installed(base string) string {
	b, err := os.ReadFile(filepath.Join(base, "current", "VERSION"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Run aktualisiert auf die neueste Version des Kanals. Ist sie schon
// installiert, passiert nichts (Updated=false, kein Fehler).
func (u *Updater) Run(ctx context.Context, channel string) (*Result, error) {
	if channel != ChannelEdge && channel != ChannelStable {
		return nil, fmt.Errorf("Kanal %q: erlaubt sind edge und stable", channel)
	}
	if u.Base == "" {
		return nil, errors.New("Installationsordner fehlt (--base)")
	}
	base, err := filepath.Abs(u.Base)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(base, "releases"), 0o755); err != nil {
		return nil, err
	}
	unlock, err := lock(base, u.now())
	if err != nil {
		return nil, err
	}
	defer unlock()

	rel, err := u.findRelease(ctx, channel)
	if err != nil {
		return nil, err
	}
	sums, err := u.fetchSums(ctx, rel)
	if err != nil {
		return nil, err
	}
	goos, goarch := u.platform()
	version, file, want, err := pickPackage(sums, channel, goos, goarch)
	if err != nil {
		return nil, fmt.Errorf("release %s: %w", rel.TagName, err)
	}
	// Bei stable muss der Tag zur signierten Version passen: ein altes,
	// gültig signiertes Paket unter neuem Tag wird so nicht untergeschoben.
	if channel == ChannelStable && rel.TagName != StableTagPrefix+version {
		return nil, fmt.Errorf("release %s: signierte Version %s passt nicht zum Tag", rel.TagName, version)
	}
	res := &Result{Version: version, Previous: Installed(base)}
	if res.Previous == version {
		u.logf("Version %s ist bereits installiert – nichts zu tun.", version)
		return res, nil
	}
	if res.Previous != "" && older(version, res.Previous) {
		return nil, fmt.Errorf("Version %s ist älter als die installierte %s – abgebrochen", version, res.Previous)
	}
	u.logf("Neue Version %s (installiert: %s)", version, orNone(res.Previous))

	dir, err := u.install(ctx, base, rel, file, want, version)
	if err != nil {
		return nil, err
	}
	prevTarget, _ := os.Readlink(filepath.Join(base, "current"))
	if err := switchCurrent(base, filepath.Join("releases", filepath.Base(dir))); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	u.logf("current → %s", filepath.Base(dir))
	if u.NoRestart {
		u.logf("Kein Neustart (--no-restart). Dienst danach starten: systemctl --user restart %s", u.service())
		res.Updated = true
		u.cleanup(base)
		return res, nil
	}

	herr := u.restartAndWait(ctx, version)
	if herr == nil {
		res.Updated = true
		u.logf("Version %s läuft und ist gesund.", version)
		u.cleanup(base)
		return res, nil
	}
	u.logf("Neue Version nicht gesund: %v", herr)
	if prevTarget == "" {
		return res, fmt.Errorf("Version %s nicht gesund und keine vorherige Version zum Zurückschalten: %w", version, herr)
	}
	u.logf("Rollback auf %s …", filepath.Base(prevTarget))
	if err := switchCurrent(base, prevTarget); err != nil {
		return res, fmt.Errorf("Rollback fehlgeschlagen: %w (Ursache: %v)", err, herr)
	}
	os.RemoveAll(dir)
	res.RolledBack = true
	if err := u.restartAndWait(ctx, res.Previous); err != nil {
		return res, fmt.Errorf("Version %s nicht gesund; zurückgeschaltet, aber auch die vorherige Version antwortet nicht: %v (Ursache: %w)", version, err, herr)
	}
	u.logf("Vorherige Version %s wieder aktiv.", orNone(res.Previous))
	return res, fmt.Errorf("Version %s nicht gesund, vorherige Version wieder aktiv: %w", version, herr)
}

func orNone(s string) string {
	if s == "" {
		return "keine"
	}
	return s
}

func (u *Updater) service() string {
	if u.Service != "" {
		return u.Service
	}
	return "styrixa-factory"
}

// ---- GitHub ----

type ghRelease struct {
	TagName    string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

func (r *ghRelease) assetURL(name string) (string, error) {
	for _, a := range r.Assets {
		if a.Name == name {
			return a.URL, nil
		}
	}
	return "", fmt.Errorf("release %s: %s fehlt", r.TagName, name)
}

func (u *Updater) api() string {
	b := u.APIBase
	if b == "" {
		b = "https://api.github.com"
	}
	return strings.TrimRight(b, "/") + "/repos/" + u.Repo + "/releases"
}

// findRelease: edge = Vorab-Release factory-edge; stable = höchste Version
// unter den veröffentlichten factory-v*-Releases.
func (u *Updater) findRelease(ctx context.Context, channel string) (*ghRelease, error) {
	if channel == ChannelEdge {
		b, err := u.get(ctx, u.api()+"/tags/"+EdgeTag, maxReleaseJSON, true)
		if err != nil {
			return nil, fmt.Errorf("release %s: %w", EdgeTag, err)
		}
		var r ghRelease
		if err := json.Unmarshal(b, &r); err != nil {
			return nil, fmt.Errorf("release %s: %w", EdgeTag, err)
		}
		return &r, nil
	}
	b, err := u.get(ctx, u.api()+"?per_page=100", maxReleaseJSON, true)
	if err != nil {
		return nil, fmt.Errorf("releases: %w", err)
	}
	var list []ghRelease
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, fmt.Errorf("releases: %w", err)
	}
	var best *ghRelease
	for i := range list {
		r := &list[i]
		v, ok := strings.CutPrefix(r.TagName, StableTagPrefix)
		if r.Draft || r.Prerelease || !ok || !reStable.MatchString(v) {
			continue
		}
		if best == nil || older(strings.TrimPrefix(best.TagName, StableTagPrefix), v) {
			best = r
		}
	}
	if best == nil {
		return nil, errors.New("kein veröffentlichtes Factory-Release (factory-v*) gefunden")
	}
	return best, nil
}

func (u *Updater) fetchSums(ctx context.Context, rel *ghRelease) (map[string]string, error) {
	su, err := rel.assetURL("SHA256SUMS")
	if err != nil {
		return nil, err
	}
	gu, err := rel.assetURL("SHA256SUMS.sig")
	if err != nil {
		return nil, err
	}
	sums, err := u.get(ctx, su, maxSums, false)
	if err != nil {
		return nil, err
	}
	sig, err := u.get(ctx, gu, maxSig, false)
	if err != nil {
		return nil, err
	}
	m, err := catalog.VerifySums(u.PublicKey, sums, sig)
	if err != nil {
		return nil, fmt.Errorf("release %s: %w", rel.TagName, err)
	}
	return m, nil
}

// pickPackage sucht in den signierten Prüfsummen genau ein Paket für die
// Plattform und leitet daraus die Version ab.
func pickPackage(sums map[string]string, channel, goos, goarch string) (version, file, sum string, err error) {
	suffix := "_" + goos + "_" + goarch + ".tar.gz"
	for name, s := range sums {
		v, ok := strings.CutPrefix(name, "styrixa-factory_")
		if !ok || !strings.HasSuffix(v, suffix) {
			continue
		}
		if file != "" {
			return "", "", "", fmt.Errorf("mehrere Pakete für %s/%s", goos, goarch)
		}
		version, file, sum = strings.TrimSuffix(v, suffix), name, s
	}
	if file == "" {
		return "", "", "", fmt.Errorf("kein Paket für %s/%s", goos, goarch)
	}
	if !ValidVersion(channel, version) {
		return "", "", "", fmt.Errorf("Version %q gehört nicht zum Kanal %s", version, channel)
	}
	return version, file, sum, nil
}

func (u *Updater) get(ctx context.Context, url string, limit int64, api bool) ([]byte, error) {
	resp, err := u.do(ctx, url, api)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s: größer als %d Bytes", url, limit)
	}
	return b, nil
}

// do lädt ohne Token: Factory-Releases sind öffentlich, am Server liegt
// kein GitHub-Zugang (ADR-017).
func (u *Updater) do(ctx context.Context, url string, api bool) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "styrixa-factory-update")
	if api {
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	}
	resp, err := u.client().Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	return resp, nil
}

// ---- Installation ----

// install lädt das Paket, prüft die SHA-256, entpackt es in einen neuen
// Release-Ordner und prüft, dass das Programm startet und die erwartete
// Version meldet. Bei Fehler bleibt nichts zurück.
func (u *Updater) install(ctx context.Context, base string, rel *ghRelease, file, want, version string) (string, error) {
	url, err := rel.assetURL(file)
	if err != nil {
		return "", err
	}
	rels := filepath.Join(base, "releases")
	tmp, err := os.CreateTemp(rels, ".download-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	resp, err := u.do(ctx, url, false)
	if err != nil {
		tmp.Close()
		return "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, maxPackage+1))
	resp.Body.Close()
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", fmt.Errorf("Download %s: %w", file, err)
	}
	if n > maxPackage {
		return "", fmt.Errorf("%s: größer als %d Bytes", file, maxPackage)
	}
	if hex.EncodeToString(h.Sum(nil)) != want {
		return "", fmt.Errorf("%s: %w", file, ErrTampered)
	}
	u.logf("Paket %s geladen, Signatur und Prüfsumme gültig (%d Bytes)", file, n)

	dir := filepath.Join(rels, deploy.ReleaseID(u.now()))
	if err := os.Mkdir(dir, 0o755); err != nil {
		return "", fmt.Errorf("Release-Ordner: %w", err)
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(dir)
		}
	}()
	bin := filepath.Join(dir, BinaryName)
	if err := catalog.ExtractBinary(tmp.Name(), BinaryName, bin); err != nil {
		return "", fmt.Errorf("%s: %w", file, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "VERSION"), []byte(version+"\n"), 0o644); err != nil {
		return "", err
	}
	// Startprüfung vor dem Umschalten: falsche Plattform oder kaputtes
	// Programm fallen hier auf, ohne dass der Dienst unterbrochen wird.
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, bin, "version").Output()
	if err != nil {
		return "", fmt.Errorf("neues Programm startet nicht (%s version): %w", BinaryName, err)
	}
	if got := strings.TrimSpace(string(out)); got != version {
		return "", fmt.Errorf("neues Programm meldet Version %q statt %q", got, version)
	}
	ok = true
	return dir, nil
}

// switchCurrent stellt current atomar auf target um (Symlink daneben anlegen,
// dann per rename ersetzen – wie ln -sfn + mv -T beim SSH-Deploy).
func switchCurrent(base, target string) error {
	tmp := filepath.Join(base, "current.tmp")
	os.Remove(tmp)
	if err := os.Symlink(target, tmp); err != nil {
		return fmt.Errorf("Symlink umschalten: %w", err)
	}
	if err := os.Rename(tmp, filepath.Join(base, "current")); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("Symlink umschalten: %w", err)
	}
	return nil
}

// cleanup behält die neuesten deploy.KeepReleases Release-Ordner und immer den aktiven.
func (u *Updater) cleanup(base string) {
	rels := filepath.Join(base, "releases")
	entries, err := os.ReadDir(rels)
	if err != nil {
		return
	}
	active, _ := os.Readlink(filepath.Join(base, "current"))
	var names []string
	for _, e := range entries {
		if e.IsDir() && deploy.IsReleaseID(e.Name()) {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	slices.Reverse(names)
	for i, n := range names {
		if i < deploy.KeepReleases || filepath.Base(active) == n {
			continue
		}
		if os.RemoveAll(filepath.Join(rels, n)) == nil {
			u.logf("Altes Release %s entfernt", n)
		}
	}
}

// ---- Neustart und Health-Check ----

func (u *Updater) restartAndWait(ctx context.Context, version string) error {
	restart := u.Restart
	if restart == nil {
		svc := u.service()
		restart = func(ctx context.Context) error {
			out, err := exec.CommandContext(ctx, "systemctl", "--user", "restart", svc).CombinedOutput()
			if err != nil {
				return fmt.Errorf("systemctl --user restart %s: %w: %s", svc, err, strings.TrimSpace(string(out)))
			}
			return nil
		}
	}
	if err := restart(ctx); err != nil {
		return err
	}
	return u.waitHealthy(ctx, version)
}

// waitHealthy wartet, bis /healthz mit 200 antwortet und – falls want nicht
// leer ist – die erwartete Version meldet. So zählt eine noch laufende alte
// Instanz nicht als gesund.
func (u *Updater) waitHealthy(ctx context.Context, want string) error {
	url := u.HealthURL
	if url == "" {
		url = "http://127.0.0.1:8090/healthz"
	}
	attempts, pause := u.HealthAttempts, u.HealthPause
	if attempts <= 0 {
		attempts = 30
	}
	if pause <= 0 {
		pause = time.Second
	}
	hc := &http.Client{Timeout: 5 * time.Second}
	var last error
	for i := 0; i < attempts; i++ {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		resp, err := hc.Do(req)
		if err == nil {
			got := resp.Header.Get(VersionHeader)
			io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
			resp.Body.Close()
			switch {
			case resp.StatusCode != http.StatusOK:
				last = fmt.Errorf("HTTP %d", resp.StatusCode)
			case want != "" && got != want:
				last = fmt.Errorf("läuft noch Version %q", got)
			default:
				return nil
			}
		} else {
			last = err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pause):
		}
	}
	return fmt.Errorf("Health-Check %s: %w", url, last)
}

// ---- Sperre ----

// lock verhindert, dass Timer und Hand-Update gleichzeitig laufen. Eine
// Sperre, die älter als 30 Minuten ist, gilt als verwaist.
func lock(base string, now time.Time) (func(), error) {
	p := filepath.Join(base, "update.lock")
	for range 2 {
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			fmt.Fprintf(f, "%d %s\n", os.Getpid(), now.UTC().Format(time.RFC3339))
			f.Close()
			return func() { os.Remove(p) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		st, serr := os.Stat(p)
		if serr != nil || now.Sub(st.ModTime()) < staleLock {
			return nil, ErrBusy
		}
		os.Remove(p)
	}
	return nil, ErrBusy
}
