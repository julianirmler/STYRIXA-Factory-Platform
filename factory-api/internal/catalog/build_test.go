package catalog

// Build bei Bedarf (ADR-015) gegen ein Test-Double der GitHub-Actions-API.
// Echte Läufe von build.yml lassen sich lokal nicht prüfen; das Double bildet
// Dispatch, Läufe, Jobs und das Anhängen signierter Pakete ans Release nach.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const testToken = "github_pat_TESTTOKEN_never_in_logs_0123456789"

type fakeActions struct {
	srv  *httptest.Server
	mu   sync.Mutex
	runs []ghRun
	jobs map[int64]int // erledigte Jobs je Lauf
	// Aufzeichnung
	dispatches []map[string]any
	auth       []string
	// echo: jede Anfrage scheitert und spiegelt Authorization in Body und Header
	echo bool
}

func newFakeActions(t *testing.T) *fakeActions {
	a := &fakeActions{jobs: map[int64]int{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.auth = append(a.auth, r.Header.Get("Authorization"))
		if a.echo {
			w.Header().Set("X-Echo", r.Header.Get("Authorization"))
			http.Error(w, `{"message":"Bad credentials: `+r.Header.Get("Authorization")+`"}`, http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == "POST" && r.URL.Path == "/repos/o/r/actions/workflows/build.yml/dispatches":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			a.dispatches = append(a.dispatches, body)
			in := body["inputs"].(map[string]any)
			a.runs = append(a.runs, ghRun{
				ID:           int64(100 + len(a.runs)),
				DisplayTitle: runName(in["version"].(string), in["modules"].(string)),
				Status:       "queued",
				CreatedAt:    time.Now().UTC(),
			})
			w.WriteHeader(http.StatusNoContent)
		case r.Method == "GET" && r.URL.Path == "/repos/o/r/actions/workflows/build.yml/runs":
			if r.URL.Query().Get("event") != "workflow_dispatch" {
				http.Error(w, "event fehlt", 400)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"workflow_runs": a.runs})
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/repos/o/r/actions/runs/"):
			rest := strings.TrimPrefix(r.URL.Path, "/repos/o/r/actions/runs/")
			idStr, jobs := strings.CutSuffix(rest, "/jobs")
			id, _ := strconv.ParseInt(idStr, 10, 64)
			for _, run := range a.runs {
				if run.ID != id {
					continue
				}
				if jobs {
					var js []map[string]string
					for i := 0; i < buildJobs; i++ {
						st := "queued"
						if i < a.jobs[id] {
							st = "completed"
						}
						js = append(js, map[string]string{"status": st})
					}
					json.NewEncoder(w).Encode(map[string]any{"jobs": js})
				} else {
					json.NewEncoder(w).Encode(run)
				}
				return
			}
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	})
	a.srv = httptest.NewServer(mux)
	t.Cleanup(a.srv.Close)
	return a
}

func (a *fakeActions) set(id int64, status, conclusion string, jobsDone int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.runs {
		if a.runs[i].ID == id {
			a.runs[i].Status, a.runs[i].Conclusion = status, conclusion
		}
	}
	a.jobs[id] = jobsDone
}

func (a *fakeActions) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.dispatches)
}

// publishBuild bildet den publish-Job von build.yml nach: Pakete + eigene,
// signierte SHA256SUMS-<key> ans Release hängen. listKey ist der Key, unter
// dem die Prüfsummendatei liegt (gleich key, außer für Fälschungstests).
func publishBuild(t *testing.T, f *fakeGitHub, priv ed25519.PrivateKey, listKey, key string) {
	t.Helper()
	var sums strings.Builder
	for _, plat := range []string{"linux_amd64", "windows_amd64"} {
		name := "styrixa"
		if plat == "windows_amd64" {
			name += ".exe"
		}
		id := key + "_" + plat
		b := tgz(t, tarEntry{name: name, body: binary(id)})
		file := "styrixa_" + id + ".tar.gz"
		f.set(file, b)
		h := sha256.Sum256(b)
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(h[:]), file)
	}
	s := []byte(sums.String())
	f.set("SHA256SUMS-"+listKey, s)
	f.set("SHA256SUMS-"+listKey+".sig", []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, s))+"\n"))
}

func setupBuild(t *testing.T) (*Catalog, *fakeGitHub, *fakeActions, ed25519.PrivateKey, *http.ServeMux) {
	t.Helper()
	c, f, priv := setup(t)
	a := newFakeActions(t)
	b := NewBuilder("o/r", testToken)
	b.APIBase, b.HTTP, b.PollTTL = a.srv.URL, a.srv.Client(), time.Nanosecond
	c.Builder = b
	mux := http.NewServeMux()
	c.Routes(mux)
	return c, f, a, priv, mux
}

func do(mux *http.ServeMux, method, url, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	mux.ServeHTTP(rec, httptest.NewRequest(method, url, rd))
	return rec
}

func decodeStatus(t *testing.T, rec *httptest.ResponseRecorder) BuildStatus {
	t.Helper()
	var s BuildStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatalf("%d %s: %v", rec.Code, rec.Body, err)
	}
	return s
}

// Abnahme E.1: unbekannte, gültige Kombination wird bestellt → CI baut →
// Signatur gültig → Factory liefert aus.
func TestBuildOnDemand(t *testing.T) {
	c, f, a, priv, mux := setupBuild(t)

	// Katalog meldet „wird gebaut“
	rec := do(mux, "GET", "/api/packages/select?modules=seo,media&target=linux/amd64", "")
	var sel map[string]any
	json.Unmarshal(rec.Body.Bytes(), &sel)
	if rec.Code != 200 || sel["status"] != "missing" || sel["combination"] != "media-seo" || sel["buildable"] != true {
		t.Fatalf("select: %d %s", rec.Code, rec.Body)
	}
	rec = do(mux, "GET", "/api/catalog", "")
	var cat struct {
		Available []string
		Buildable bool
	}
	json.Unmarshal(rec.Body.Bytes(), &cat)
	if !cat.Buildable || len(cat.Available) != len(testPackages) {
		t.Fatalf("catalog: %s", rec.Body)
	}

	// Bestellen
	rec = do(mux, "POST", "/api/builds", `{"modules":["seo","media"],"target":"linux/amd64"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	if s := decodeStatus(t, rec); s.ID != "media-seo" || s.Status != BuildQueued || s.Message == "" {
		t.Fatalf("start: %+v", s)
	}
	if a.count() != 1 {
		t.Fatalf("%d Dispatches", a.count())
	}
	d := a.dispatches[0]
	in := d["inputs"].(map[string]any)
	if d["ref"] != "main" || in["version"] != "v9.9.9" || in["modules"] != "media,seo" {
		t.Fatalf("Dispatch: %v", d)
	}
	if a.auth[len(a.auth)-1] != "Bearer "+testToken {
		t.Fatal("Token nicht im Authorization-Header")
	}

	// Läuft: Fortschritt aus den Jobs
	a.set(100, "in_progress", "", 3)
	s := decodeStatus(t, do(mux, "GET", "/api/builds/media-seo", ""))
	if s.Status != BuildBuilding || s.Progress <= 10 || s.Progress >= 100 {
		t.Fatalf("building: %+v", s)
	}

	// Fertig: Pakete + signierte Prüfsummen am Release → Katalog lädt neu
	publishBuild(t, f, priv, "media-seo", "media-seo")
	a.set(100, "completed", "success", buildJobs)
	s = decodeStatus(t, do(mux, "GET", "/api/builds/media-seo", ""))
	if s.Status != BuildReady || s.Progress != 100 {
		t.Fatalf("ready: %+v", s)
	}

	// Ausliefern: Auswahl, Download und Deploy-Artefakt mit geprüfter Prüfsumme
	p, err := c.Select(context.Background(), []string{"media", "seo"}, "linux/amd64")
	if err != nil || p.ID != "media-seo_linux_amd64" {
		t.Fatalf("select nach Bau: %+v %v", p, err)
	}
	rec = do(mux, "GET", "/api/packages/media-seo_linux_amd64/download", "")
	if rec.Code != 200 {
		t.Fatalf("download: %d", rec.Code)
	}
	art, err := c.Artifact(context.Background(), "media-seo_windows_amd64")
	if err != nil || art.GOOS != "windows" {
		t.Fatalf("artifact: %+v %v", art, err)
	}
	// Erneute Bestellung: sofort verfügbar, kein neuer Lauf
	rec = do(mux, "POST", "/api/builds", `{"modules":["media","seo"],"target":"windows/amd64"}`)
	if rec.Code != 200 || decodeStatus(t, rec).Status != BuildReady || a.count() != 1 {
		t.Fatalf("nach Bau: %d %s, %d Dispatches", rec.Code, rec.Body, a.count())
	}
}

// Doppelte Bestellungen derselben Kombination starten keinen zweiten Lauf –
// auch parallel und nach einem Neustart der factory-api.
func TestBuildNoDuplicateRuns(t *testing.T) {
	c, _, a, _, mux := setupBuild(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := do(mux, "POST", "/api/builds", `{"modules":["seo"],"target":"linux/amd64"}`)
			if rec.Code != http.StatusAccepted {
				t.Errorf("%d %s", rec.Code, rec.Body)
			}
		}()
	}
	wg.Wait()
	if a.count() != 1 {
		t.Fatalf("%d Dispatches, erwartet 1", a.count())
	}
	// andere Plattform, gleiche Kombination → derselbe Lauf (baut alle Plattformen)
	do(mux, "POST", "/api/builds", `{"modules":["seo"],"target":"windows/amd64"}`)
	if a.count() != 1 {
		t.Fatalf("%d Dispatches nach zweiter Plattform", a.count())
	}

	// Neustart: neuer Builder ohne Gedächtnis findet den laufenden Lauf
	b2 := NewBuilder("o/r", testToken)
	b2.APIBase, b2.HTTP, b2.PollTTL = a.srv.URL, a.srv.Client(), time.Nanosecond
	c.Builder = b2
	a.set(100, "in_progress", "", 1)
	if s := decodeStatus(t, do(mux, "GET", "/api/builds/seo", "")); s.Status != BuildBuilding {
		t.Fatalf("Status nach Neustart: %+v", s)
	}
	b3 := NewBuilder("o/r", testToken)
	b3.APIBase, b3.HTTP = a.srv.URL, a.srv.Client()
	c.Builder = b3
	if rec := do(mux, "POST", "/api/builds", `{"modules":["seo"],"target":"linux/amd64"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if a.count() != 1 {
		t.Fatalf("%d Dispatches nach Neustart, erwartet 1", a.count())
	}
}

// Ungültige Kombinationen werden vor dem Start abgelehnt.
func TestBuildRejectsInvalid(t *testing.T) {
	_, _, a, _, mux := setupBuild(t)
	tests := []struct {
		body string
		code int
		want string
	}{
		{`{"modules":["shop"],"target":"linux/amd64"}`, 422, "benötigt „Media Management“"},
		{`{"modules":["themes","seo"],"target":"linux/amd64"}`, 422, "benötigt „Design Management“"},
		{`{"modules":["kaffee"],"target":"linux/amd64"}`, 422, "Unbekanntes Modul"},
		{`{"modules":["seo"],"target":"linux/mips"}`, 422, "wird nicht angeboten"},
		{`{"modules":["seo"]}`, 422, "wird nicht angeboten"},
		{`kein json`, 400, "Ungültige Anfrage"},
		{`{"modules":["media","shop"],"target":"linux/amd64"}`, 200, ""}, // vorgebaut
	}
	for _, tt := range tests {
		rec := do(mux, "POST", "/api/builds", tt.body)
		if rec.Code != tt.code || !strings.Contains(rec.Body.String(), tt.want) {
			t.Errorf("%s: %d %s", tt.body, rec.Code, rec.Body)
		}
	}
	for _, id := range []string{"kaffee", "shop", "..%2Fx", "SEO", "seo-media"} {
		if rec := do(mux, "GET", "/api/builds/"+id, ""); rec.Code != 404 {
			t.Errorf("status %s: %d %s", id, rec.Code, rec.Body)
		}
	}
	if a.count() != 0 {
		t.Fatalf("%d Dispatches für ungültige Kombinationen", a.count())
	}
}

// Fehlgeschlagener Lauf: verständliche Meldung, neuer Versuch erst nach der Sperrzeit.
func TestBuildFailed(t *testing.T) {
	c, _, a, _, mux := setupBuild(t)
	do(mux, "POST", "/api/builds", `{"modules":["seo"],"target":"linux/amd64"}`)
	a.set(100, "completed", "failure", 2)
	s := decodeStatus(t, do(mux, "GET", "/api/builds/seo", ""))
	if s.Status != BuildFailed || s.Message != msgFailed {
		t.Fatalf("failed: %+v", s)
	}
	for _, bad := range []string{"failure", "HTTP", "run", "GitHub", "workflow"} {
		if strings.Contains(s.Message, bad) {
			t.Errorf("Kundenmeldung enthält Technik %q: %s", bad, s.Message)
		}
	}
	// innerhalb der Sperrzeit: kein neuer Lauf
	rec := do(mux, "POST", "/api/builds", `{"modules":["seo"],"target":"linux/amd64"}`)
	if decodeStatus(t, rec).Status != BuildFailed || a.count() != 1 {
		t.Fatalf("Wiederholung in Sperrzeit: %s, %d Dispatches", rec.Body, a.count())
	}
	// nach der Sperrzeit: neuer Versuch
	c.Builder.Retry = time.Millisecond
	time.Sleep(5 * time.Millisecond)
	do(mux, "POST", "/api/builds", `{"modules":["seo"],"target":"linux/amd64"}`)
	if a.count() != 2 {
		t.Fatalf("%d Dispatches nach Sperrzeit, erwartet 2", a.count())
	}
}

// Prüfsummendateien nachgebauter Kombinationen werden nur mit gültiger
// Signatur und nur für die eigene Kombination übernommen.
func TestExtraSumsVerified(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		publish func(t *testing.T, f *fakeGitHub, priv ed25519.PrivateKey)
	}{
		{"fremder Schlüssel", func(t *testing.T, f *fakeGitHub, _ ed25519.PrivateKey) {
			_, other := newKey(t)
			publishBuild(t, f, other, "media-seo", "media-seo")
		}},
		{"Signatur fehlt", func(t *testing.T, f *fakeGitHub, priv ed25519.PrivateKey) {
			publishBuild(t, f, priv, "media-seo", "media-seo")
			f.set("SHA256SUMS-media-seo.sig", nil)
		}},
		{"Datei beglaubigt fremde Kombination", func(t *testing.T, f *fakeGitHub, priv ed25519.PrivateKey) {
			publishBuild(t, f, priv, "seo", "media-seo")
		}},
		{"Paket verändert", func(t *testing.T, f *fakeGitHub, priv ed25519.PrivateKey) {
			publishBuild(t, f, priv, "media-seo", "media-seo")
			f.set("styrixa_media-seo_linux_amd64.tar.gz", tgz(t, tarEntry{name: "styrixa", body: []byte("böse")}))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, f, priv := setup(t)
			tt.publish(t, f, priv)
			if err := c.Load(ctx); err != nil {
				t.Fatalf("Release muss trotz fehlerhafter Zusatzdatei gültig bleiben: %v", err)
			}
			p, err := c.Select(ctx, []string{"media", "seo"}, "linux/amd64")
			if err == nil {
				// nur „Paket verändert“ kommt bis hier: Prüfsumme stimmt nicht
				if _, err := c.Open(ctx, p); err == nil {
					t.Fatal("verändertes Paket ausgeliefert")
				}
				return
			}
			var nb *NotBuiltError
			if !errors.As(err, &nb) {
				t.Fatalf("erwartet nicht gebaut, bekommen %v", err)
			}
			// die vorgebauten Pakete bleiben unberührt
			if _, err := c.Select(ctx, []string{"media", "shop"}, "linux/amd64"); err != nil {
				t.Fatal(err)
			}
		})
	}

	// Widerspruch zur Haupt-SHA256SUMS: Datei wird verworfen
	c, f, priv := setup(t)
	evil := []byte("0000000000000000000000000000000000000000000000000000000000000000  styrixa_media-shop_linux_amd64.tar.gz\n")
	f.set("SHA256SUMS-media-shop", evil)
	f.set("SHA256SUMS-media-shop.sig", []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, evil))))
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Artifact(ctx, "media-shop_linux_amd64"); err != nil {
		t.Fatalf("vorgebautes Paket nach widersprüchlicher Zusatzdatei: %v", err)
	}
}

// Abnahme E.1: das GitHub-Token erscheint in keinem Log, keiner Antwort und
// keinem Fehlertext – auch wenn GitHub es in Fehlerantworten zurückspiegelt.
func TestBuildTokenNeverLogged(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(prev)

	c, _, a, _, mux := setupBuild(t)
	a.echo = true
	var out strings.Builder
	for _, r := range []struct{ method, url, body string }{
		{"POST", "/api/builds", `{"modules":["seo"],"target":"linux/amd64"}`},
		{"GET", "/api/builds/seo", ""},
		{"GET", "/api/packages/select?modules=seo&target=linux/amd64", ""},
		{"GET", "/api/catalog", ""},
	} {
		rec := do(mux, r.method, r.url, r.body)
		fmt.Fprintf(&out, "%d %v %s\n", rec.Code, rec.Header(), rec.Body)
		if r.method == "POST" && rec.Code != http.StatusServiceUnavailable {
			t.Errorf("Start bei GitHub-Fehler: %d %s", rec.Code, rec.Body)
		}
	}
	// direkte Fehler des Builders
	_, err := c.Builder.start(context.Background(), "v9.9.9", "seo", "seo")
	fmt.Fprintln(&out, err)
	_, err = c.Builder.findRun(context.Background(), "v9.9.9", "seo", time.Time{}, false)
	fmt.Fprintln(&out, err)
	fmt.Fprintf(&out, "%+v %#v\n", c.Builder, c.Builder)

	if len(a.auth) == 0 || a.auth[0] != "Bearer "+testToken {
		t.Fatal("Test-Double hat das Token nicht bekommen – Test prüft nichts")
	}
	secret := strings.TrimPrefix(testToken, "github_pat_")
	for name, s := range map[string]string{"Log": logs.String(), "Antworten/Fehler": out.String()} {
		if strings.Contains(s, secret) {
			t.Errorf("Token in %s:\n%s", name, s)
		}
	}
	if !strings.Contains(logs.String(), "HTTP 401") {
		t.Errorf("Fehler sollte mit Status geloggt werden:\n%s", logs.String())
	}
}

// Ohne Token: kein Build bei Bedarf, verständliche Antwort.
func TestBuildWithoutToken(t *testing.T) {
	if NewBuilder("o/r", "") != nil {
		t.Fatal("Builder ohne Token")
	}
	c, _, _ := setup(t)
	mux := http.NewServeMux()
	c.Routes(mux)
	rec := do(mux, "GET", "/api/packages/select?modules=seo&target=linux/amd64", "")
	if !strings.Contains(rec.Body.String(), `"buildable":false`) {
		t.Errorf("select: %s", rec.Body)
	}
	rec = do(mux, "POST", "/api/builds", `{"modules":["seo"],"target":"linux/amd64"}`)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "Vorlage") {
		t.Errorf("start: %d %s", rec.Code, rec.Body)
	}
}
