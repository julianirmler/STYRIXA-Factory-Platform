package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---- Fake-GitHub mit Factory-Releases ----

type fakeRelease struct {
	tag        string
	prerelease bool
	files      map[string][]byte
}

type fakeGH struct {
	srv  *httptest.Server
	mu   sync.Mutex
	rels []*fakeRelease
}

func newFakeGH(t *testing.T) *fakeGH {
	f := &fakeGH{}
	assets := func(r *fakeRelease) map[string]any {
		var as []map[string]any
		for n := range r.files {
			as = append(as, map[string]any{"name": n, "browser_download_url": f.srv.URL + "/dl/" + r.tag + "/" + n})
		}
		return map[string]any{"tag_name": r.tag, "prerelease": r.prerelease, "assets": as}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/o/r/releases/tags/{tag}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("Update darf kein Token senden")
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, rel := range f.rels {
			if rel.tag == r.PathValue("tag") {
				json.NewEncoder(w).Encode(assets(rel))
				return
			}
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("GET /repos/o/r/releases", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var out []any
		for _, rel := range f.rels {
			out = append(out, assets(rel))
		}
		json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("GET /dl/{tag}/{name}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, rel := range f.rels {
			if rel.tag == r.PathValue("tag") {
				if b, ok := rel.files[r.PathValue("name")]; ok {
					w.Write(b)
					return
				}
			}
		}
		http.NotFound(w, r)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// put ersetzt das Release tag (wie factory-release.yml beim Kanal edge).
func (f *fakeGH) put(r *fakeRelease) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, x := range f.rels {
		if x.tag == r.tag {
			f.rels[i] = r
			return
		}
	}
	f.rels = append(f.rels, r)
}

// ---- Test-Programme und Pakete ----

var (
	buildMu sync.Mutex
	builtBy = map[string][]byte{}
)

// fakeBinary baut testdata/fakefactory mit Version (und ggf. kaputt).
func fakeBinary(t *testing.T, version string, broken bool) []byte {
	t.Helper()
	key := fmt.Sprintf("%s/%v", version, broken)
	buildMu.Lock()
	defer buildMu.Unlock()
	if b, ok := builtBy[key]; ok {
		return b
	}
	out := filepath.Join(t.TempDir(), "fake")
	ld := "-X main.version=" + version
	if broken {
		ld += " -X main.broken=1"
	}
	cmd := exec.Command("go", "build", "-o", out, "-ldflags", ld, "./testdata/fakefactory")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fakefactory bauen: %v\n%s", err, b)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	builtBy[key] = b
	return b
}

func tgz(t *testing.T, name string, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Size: int64(len(body)), Mode: 0o755}); err != nil {
		t.Fatal(err)
	}
	tw.Write(body)
	tw.Close()
	zw.Close()
	return buf.Bytes()
}

type pkgOpts struct {
	broken       bool   // Programm startet, wird aber nie gesund
	tamper       bool   // Paket nach dem Signieren verändert
	tamperSums   bool   // Prüfsummen nach dem Signieren verändert
	signWith     []byte // anderer privater Schlüssel
	fileVersion  string // Version im Dateinamen abweichend
	binVersion   string // Version, die das Programm meldet, abweichend
	otherOSOnly  bool   // nur ein Paket für eine fremde Plattform
	noSignature  bool
	extraInSums  bool // zweites Paket für dieselbe Plattform
	wrongArchive bool // Archiv mit falschem Dateinamen
}

func release(t *testing.T, priv ed25519.PrivateKey, tag, version string, o pkgOpts) *fakeRelease {
	t.Helper()
	fv, bv := version, version
	if o.fileVersion != "" {
		fv = o.fileVersion
	}
	if o.binVersion != "" {
		bv = o.binVersion
	}
	goos, goarch := runtime.GOOS, runtime.GOARCH
	if o.otherOSOnly {
		goos, goarch = "plan9", "mips"
	}
	inner := BinaryName
	if o.wrongArchive {
		inner = "styrixa"
	}
	pkg := tgz(t, inner, fakeBinary(t, bv, o.broken))
	name := PackageName(fv, goos, goarch)
	files := map[string][]byte{name: pkg}
	h := sha256.Sum256(pkg)
	sums := fmt.Sprintf("%s  %s\n", hex.EncodeToString(h[:]), name)
	if o.extraInSums {
		other := PackageName(fv+"0", goos, goarch)
		files[other] = pkg
		sums += fmt.Sprintf("%s  %s\n", hex.EncodeToString(h[:]), other)
	}
	key := priv
	if o.signWith != nil {
		key = o.signWith
	}
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(key, []byte(sums))) + "\n"
	if o.tamperSums {
		sums = strings.Replace(sums, sums[:4], "0000", 1)
	}
	if o.tamper {
		files[name] = append(append([]byte{}, pkg...), 0)
	}
	files["SHA256SUMS"] = []byte(sums)
	if !o.noSignature {
		files["SHA256SUMS.sig"] = []byte(sig)
	}
	return &fakeRelease{tag: tag, prerelease: tag == EdgeTag, files: files}
}

// ---- Dienst-Double: startet current/factory-api wie systemd ----

type service struct {
	t    *testing.T
	base string
	addr string
	mu   sync.Mutex
	cmd  *exec.Cmd
	done chan struct{}
	n    int
}

func newService(t *testing.T, base string) *service {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	s := &service{t: t, base: base, addr: addr}
	t.Cleanup(s.stop)
	return s
}

func (s *service) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cmd != nil {
		s.cmd.Process.Kill()
		<-s.done
	}
	s.cmd = nil
}

func (s *service) restart(context.Context) error {
	s.stop()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	cmd := exec.Command(filepath.Join(s.base, "current", BinaryName), "--addr", s.addr)
	if err := cmd.Start(); err != nil {
		return err
	}
	s.cmd, s.done = cmd, make(chan struct{})
	go func(done chan struct{}) { _ = cmd.Wait(); close(done) }(s.done) // auch den Exit eines kaputten Programms abholen
	return nil
}

func newKey(t *testing.T) (string, ed25519.PrivateKey) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(pub), priv
}

type env struct {
	gh   *fakeGH
	priv ed25519.PrivateKey
	svc  *service
	u    *Updater
	base string
	logs *strings.Builder
}

func setup(t *testing.T) *env {
	t.Helper()
	pub, priv := newKey(t)
	gh := newFakeGH(t)
	base := t.TempDir()
	svc := newService(t, base)
	clock := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	var logs strings.Builder
	u := &Updater{
		Repo: "o/r", APIBase: gh.srv.URL, HTTP: gh.srv.Client(), PublicKey: pub, Base: base,
		Restart:   svc.restart,
		HealthURL: "http://" + svc.addr + "/healthz", HealthAttempts: 40, HealthPause: 50 * time.Millisecond,
		Now: func() time.Time { clock = clock.Add(time.Minute); return clock },
		Log: func(f string, a ...any) { fmt.Fprintf(&logs, f+"\n", a...) },
	}
	return &env{gh: gh, priv: priv, svc: svc, u: u, base: base, logs: &logs}
}

func edgeVersion(n int) string {
	return fmt.Sprintf("edge-202612%02dT100000Z-abc%04d", n, n)
}

func releasesIn(t *testing.T, base string) []string {
	t.Helper()
	es, err := os.ReadDir(filepath.Join(base, "releases"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

func health(t *testing.T, e *env) string {
	t.Helper()
	resp, err := http.Get(e.u.HealthURL)
	if err != nil {
		t.Fatalf("Health: %v", err)
	}
	resp.Body.Close()
	return resp.Header.Get(VersionHeader)
}

// ---- Tests ----

func TestUpdateInstallsAndSkipsSameVersion(t *testing.T) {
	e := setup(t)
	v1 := edgeVersion(1)
	e.gh.put(release(t, e.priv, EdgeTag, v1, pkgOpts{}))

	res, err := e.u.Run(context.Background(), ChannelEdge)
	if err != nil {
		t.Fatalf("%v\n%s", err, e.logs)
	}
	if !res.Updated || res.Previous != "" || res.Version != v1 || Installed(e.base) != v1 || health(t, e) != v1 {
		t.Fatalf("Erstinstallation: %+v, installiert %q", res, Installed(e.base))
	}
	target, _ := os.Readlink(filepath.Join(e.base, "current"))
	if filepath.IsAbs(target) || !strings.HasPrefix(target, "releases"+string(filepath.Separator)) {
		t.Errorf("current soll relativ auf releases/… zeigen: %q", target)
	}

	// gleiche Version → nichts tun, kein Neustart
	n := e.svc.n
	res, err = e.u.Run(context.Background(), ChannelEdge)
	if err != nil || res.Updated || e.svc.n != n || len(releasesIn(t, e.base)) != 1 {
		t.Fatalf("gleiche Version: %+v %v, Neustarts %d→%d", res, err, n, e.svc.n)
	}

	// neue Version → umgeschaltet, gesund
	v2 := edgeVersion(2)
	e.gh.put(release(t, e.priv, EdgeTag, v2, pkgOpts{}))
	res, err = e.u.Run(context.Background(), ChannelEdge)
	if err != nil || !res.Updated || res.Previous != v1 || health(t, e) != v2 {
		t.Fatalf("Update: %+v %v\n%s", res, err, e.logs)
	}
	if _, err := os.Stat(filepath.Join(e.base, "update.lock")); !os.IsNotExist(err) {
		t.Error("update.lock nach dem Update noch vorhanden")
	}
}

// Abnahme: manipuliertes Paket oder falsche Signatur wird abgelehnt – vor dem
// Umschalten, der laufende Dienst bleibt unberührt.
func TestUpdateRejectsTampered(t *testing.T) {
	_, otherKey := newKey(t)
	v1, v2 := edgeVersion(1), edgeVersion(2)
	tests := []struct {
		name    string
		channel string
		rel     func(e *env) *fakeRelease
		wantErr string
	}{
		{"Paket verändert", ChannelEdge, func(e *env) *fakeRelease { return release(t, e.priv, EdgeTag, v2, pkgOpts{tamper: true}) }, "signierten Prüfsumme"},
		{"falscher Schlüssel", ChannelEdge, func(e *env) *fakeRelease { return release(t, e.priv, EdgeTag, v2, pkgOpts{signWith: otherKey}) }, "Signatur ungültig"},
		{"Prüfsummen verändert", ChannelEdge, func(e *env) *fakeRelease { return release(t, e.priv, EdgeTag, v2, pkgOpts{tamperSums: true}) }, "Signatur ungültig"},
		{"ohne Signatur", ChannelEdge, func(e *env) *fakeRelease { return release(t, e.priv, EdgeTag, v2, pkgOpts{noSignature: true}) }, "SHA256SUMS.sig fehlt"},
		{"falsche Plattform", ChannelEdge, func(e *env) *fakeRelease { return release(t, e.priv, EdgeTag, v2, pkgOpts{otherOSOnly: true}) }, "kein Paket für"},
		{"zwei Pakete", ChannelEdge, func(e *env) *fakeRelease { return release(t, e.priv, EdgeTag, v2, pkgOpts{extraInSums: true}) }, "mehrere Pakete"},
		{"falscher Archivinhalt", ChannelEdge, func(e *env) *fakeRelease { return release(t, e.priv, EdgeTag, v2, pkgOpts{wrongArchive: true}) }, "unerwarteter Archiveintrag"},
		{"Programm meldet andere Version", ChannelEdge, func(e *env) *fakeRelease {
			return release(t, e.priv, EdgeTag, v2, pkgOpts{binVersion: edgeVersion(9)})
		}, "meldet Version"},
		{"stable-Paket im edge-Kanal", ChannelEdge, func(e *env) *fakeRelease { return release(t, e.priv, EdgeTag, "1.0.0", pkgOpts{}) }, "gehört nicht zum Kanal edge"},
		{"edge-Paket als stable", ChannelStable, func(e *env) *fakeRelease { return release(t, e.priv, "factory-v1.0.0", v2, pkgOpts{}) }, "gehört nicht zum Kanal stable"},
		{"alte Version unter neuem Tag", ChannelStable, func(e *env) *fakeRelease {
			return release(t, e.priv, "factory-v2.0.0", "1.0.0", pkgOpts{})
		}, "passt nicht zum Tag"},
		{"älter als installiert", ChannelEdge, func(e *env) *fakeRelease { return release(t, e.priv, EdgeTag, edgeVersion(0), pkgOpts{}) }, "älter als die installierte"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := setup(t)
			e.gh.put(release(t, e.priv, EdgeTag, v1, pkgOpts{}))
			if _, err := e.u.Run(context.Background(), ChannelEdge); err != nil {
				t.Fatal(err)
			}
			before, _ := os.Readlink(filepath.Join(e.base, "current"))
			n := e.svc.n
			e.gh.put(tt.rel(e))
			// für stable: das Release muss als veröffentlicht gelten
			if tt.channel == ChannelStable {
				e.gh.mu.Lock()
				for _, r := range e.gh.rels {
					if r.tag != EdgeTag {
						r.prerelease = false
					}
				}
				e.gh.mu.Unlock()
			}
			res, err := e.u.Run(context.Background(), tt.channel)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Fehler mit %q erwartet, bekommen %v (%+v)", tt.wantErr, err, res)
			}
			after, _ := os.Readlink(filepath.Join(e.base, "current"))
			if after != before || e.svc.n != n || Installed(e.base) != v1 || health(t, e) != v1 {
				t.Errorf("Dienst berührt: current %q→%q, Neustarts %d→%d", before, after, n, e.svc.n)
			}
			if rs := releasesIn(t, e.base); len(rs) != 1 {
				t.Errorf("Reste im Release-Ordner: %v", rs)
			}
		})
	}
}

// Abnahme: Wird das neue Programm nicht gesund, ist automatisch die vorherige
// Version wieder aktiv.
func TestUpdateRollsBackBrokenPackage(t *testing.T) {
	e := setup(t)
	v1, v2 := edgeVersion(1), edgeVersion(2)
	e.gh.put(release(t, e.priv, EdgeTag, v1, pkgOpts{}))
	if _, err := e.u.Run(context.Background(), ChannelEdge); err != nil {
		t.Fatal(err)
	}
	good, _ := os.Readlink(filepath.Join(e.base, "current"))

	e.gh.put(release(t, e.priv, EdgeTag, v2, pkgOpts{broken: true}))
	e.u.HealthAttempts = 10
	res, err := e.u.Run(context.Background(), ChannelEdge)
	if err == nil || !strings.Contains(err.Error(), "vorherige Version wieder aktiv") {
		t.Fatalf("Fehler erwartet, bekommen %v\n%s", err, e.logs)
	}
	if res == nil || !res.RolledBack || res.Updated {
		t.Fatalf("Ergebnis %+v", res)
	}
	now, _ := os.Readlink(filepath.Join(e.base, "current"))
	if now != good || Installed(e.base) != v1 || health(t, e) != v1 {
		t.Errorf("nach Rollback: current %q (erwartet %q), Version %q", now, good, Installed(e.base))
	}
	if rs := releasesIn(t, e.base); len(rs) != 1 {
		t.Errorf("kaputtes Release nicht entfernt: %v", rs)
	}
	if !strings.Contains(e.logs.String(), "Rollback auf") {
		t.Errorf("Log ohne Rollback:\n%s", e.logs)
	}

	// Danach gelingt ein reguläres Update wieder.
	e.gh.put(release(t, e.priv, EdgeTag, edgeVersion(3), pkgOpts{}))
	if _, err := e.u.Run(context.Background(), ChannelEdge); err != nil || health(t, e) != edgeVersion(3) {
		t.Fatalf("Update nach Rollback: %v", err)
	}
}

func TestUpdateKeepsThreeReleases(t *testing.T) {
	e := setup(t)
	for i := 1; i <= 5; i++ {
		e.gh.put(release(t, e.priv, EdgeTag, edgeVersion(i), pkgOpts{}))
		if _, err := e.u.Run(context.Background(), ChannelEdge); err != nil {
			t.Fatal(err)
		}
	}
	rs := releasesIn(t, e.base)
	if len(rs) != 3 || Installed(e.base) != edgeVersion(5) {
		t.Errorf("Releases %v, installiert %q", rs, Installed(e.base))
	}
}

func TestStablePicksHighestRelease(t *testing.T) {
	e := setup(t)
	for _, v := range []string{"1.2.0", "1.10.0", "1.9.3"} {
		r := release(t, e.priv, StableTagPrefix+v, v, pkgOpts{})
		e.gh.put(r)
	}
	e.gh.put(release(t, e.priv, EdgeTag, edgeVersion(1), pkgOpts{})) // Vorab-Release zählt nicht
	pre := release(t, e.priv, "factory-v2.0.0", "2.0.0", pkgOpts{})
	pre.prerelease = true // Entwurf/Vorab zählt nicht
	e.gh.put(pre)
	res, err := e.u.Run(context.Background(), ChannelStable)
	if err != nil || res.Version != "1.10.0" || health(t, e) != "1.10.0" {
		t.Fatalf("%+v %v\n%s", res, err, e.logs)
	}
}

func TestUpdateFirstInstallWithoutRestart(t *testing.T) {
	e := setup(t)
	e.u.NoRestart = true
	e.gh.put(release(t, e.priv, EdgeTag, edgeVersion(1), pkgOpts{}))
	res, err := e.u.Run(context.Background(), ChannelEdge)
	if err != nil || !res.Updated || e.svc.n != 0 || Installed(e.base) != edgeVersion(1) {
		t.Fatalf("%+v %v, Neustarts %d", res, err, e.svc.n)
	}
}

func TestUpdateLock(t *testing.T) {
	e := setup(t)
	e.gh.put(release(t, e.priv, EdgeTag, edgeVersion(1), pkgOpts{}))
	os.MkdirAll(e.base, 0o755)
	lockFile := filepath.Join(e.base, "update.lock")
	os.WriteFile(lockFile, []byte("1"), 0o600)
	e.u.Now = time.Now
	if _, err := e.u.Run(context.Background(), ChannelEdge); !errors.Is(err, ErrBusy) {
		t.Fatalf("ErrBusy erwartet, bekommen %v", err)
	}
	// verwaiste Sperre (älter als 30 Min.) wird übernommen
	old := time.Now().Add(-time.Hour)
	os.Chtimes(lockFile, old, old)
	if _, err := e.u.Run(context.Background(), ChannelEdge); err != nil {
		t.Fatalf("verwaiste Sperre: %v", err)
	}
}

func TestVersionRules(t *testing.T) {
	for _, tt := range []struct {
		ch, v string
		ok    bool
	}{
		{ChannelEdge, "edge-20261213T101500Z-abc1234", true},
		{ChannelEdge, "edge-20261213T101500Z-ABC1234", false},
		{ChannelEdge, "edge-x", false},
		{ChannelStable, "1.0.0", true},
		{ChannelStable, "01.0.0", false},
		{ChannelStable, "1.0", false},
		{ChannelStable, "1.0.0-rc1", false},
		{ChannelStable, "../1.0.0", false},
		{"nightly", "1.0.0", false},
	} {
		if got := ValidVersion(tt.ch, tt.v); got != tt.ok {
			t.Errorf("ValidVersion(%s, %q) = %v", tt.ch, tt.v, got)
		}
	}
	for _, tt := range []struct {
		a, b string
		want bool
	}{
		{"1.9.0", "1.10.0", true},
		{"1.10.0", "1.9.0", false},
		{"1.0.0", "1.0.0", false},
		{"edge-20261201T000000Z-aaaaaaa", "edge-20261202T000000Z-bbbbbbb", true},
		{"1.0.0", "edge-20261202T000000Z-bbbbbbb", false}, // Kanalwechsel ist kein Downgrade
	} {
		if got := older(tt.a, tt.b); got != tt.want {
			t.Errorf("older(%q, %q) = %v", tt.a, tt.b, got)
		}
	}
}
