package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// M1: Binary mit allen Modulen, Startseite und Admin je 100× abrufen, RSS < 20 MB.
// Nur unter Linux (Ziel-Plattform der VPS, /proc): Die RSS unter macOS enthält
// gemeinsam genutzte Systembibliotheken und ist nicht vergleichbar. Läuft in der CI.
//
// Mit STYRIXA_RSS_VARIANTS=1 misst der Test zusätzlich Varianten (ohne ein
// Modul, andere GC-Einstellungen) und schlüsselt die RSS nach Bereichen auf
// (/proc/<pid>/smaps) – nur zur Anzeige, geprüft wird allein der Standardfall.
func TestServerRSSBelow20MB(t *testing.T) {
	if runtime.GOOS != "linux" && os.Getenv("STYRIXA_RSS_ANY_OS") == "" {
		t.Skip("RSS-Messung nur unter Linux (/proc)")
	}
	if testing.Short() {
		t.Skip("baut ein Binary")
	}
	matrix := exec.Command("go", "run", "./tools/matrix")
	matrix.Dir = "../.." // liest modules.json aus cms-template/
	out, err := matrix.Output()
	if err != nil {
		t.Fatalf("tools/matrix: %v", err)
	}
	var tags string // längste Kombination = alle Module
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if f := strings.Fields(line); len(f) == 2 && len(f[1]) > len(tags) {
			tags = f[1]
		}
	}
	all := strings.Split(tags, ",")
	kb := measureRSS(t, all, nil)
	t.Logf("RSS nach 200 Anfragen (%s): %d KB", tags, kb)
	if runtime.GOOS == "linux" && (kb == 0 || kb >= 20*1024) {
		t.Errorf("RSS %d KB, Grenze 20480 KB", kb)
	}

	if os.Getenv("STYRIXA_RSS_VARIANTS") == "" {
		return
	}
	for _, v := range []struct {
		name string
		tags []string
		env  []string
	}{
		{"GOMEMLIMIT=6MiB", all, []string{"GOMEMLIMIT=6MiB"}},
		{"GOMEMLIMIT=8MiB", all, []string{"GOMEMLIMIT=8MiB"}},
		{"GOGC=10", all, []string{"GOGC=10"}},
		{"GOMAXPROCS=1", all, []string{"GOMAXPROCS=1"}},
		{"nur Pflichtmodule", []string{"mod_content", "mod_dashboard"}, nil},
	} {
		t.Logf("Variante %s: %d KB", v.name, measureRSS(t, v.tags, v.env))
	}
	for _, drop := range all {
		var rest []string
		for _, tg := range all {
			if tg != drop && !(drop == "mod_design" && tg == "mod_themes") && !(drop == "mod_media" && tg == "mod_shop") {
				rest = append(rest, tg)
			}
		}
		if len(rest) == len(all)-1 || drop == "mod_design" || drop == "mod_media" {
			t.Logf("Variante ohne %s: %d KB", drop, measureRSS(t, rest, nil))
		}
	}
}

// measureRSS baut das Binary mit tags, startet es mit env, ruft Startseite und
// Admin je 100× ab und liefert die RSS in KB (außer Linux: 0).
func measureRSS(t *testing.T, tags, env []string) int {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "styrixa")
	build := exec.Command("go", "build", "-trimpath", "-tags", strings.Join(tags, " "), "-o", bin, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	dataDir := t.TempDir()
	db, err := core.OpenDB(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := core.Migrate(context.Background(), db, nil); err != nil {
		t.Fatal(err)
	}
	if err := (core.SettingsStore{DB: db}).Set(context.Background(), core.KeyInstalledAt, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	db.Close()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	cmd := exec.Command(bin, "--addr", addr)
	cmd.Env = append(append(os.Environ(), "STYRIXA_DATA="+dataDir), env...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()

	base := "http://" + addr
	for i := 0; ; i++ { // warten, bis der Server lauscht
		if res, err := http.Get(base + "/healthz"); err == nil {
			res.Body.Close()
			break
		}
		if i > 50 {
			t.Fatal("Server startet nicht")
		}
		time.Sleep(100 * time.Millisecond)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for i := 0; i < 100; i++ {
		for _, p := range []string{"/", "/admin"} {
			res, err := client.Get(base + p)
			if err != nil {
				t.Fatal(err)
			}
			io.Copy(io.Discard, res.Body)
			res.Body.Close()
		}
	}
	if runtime.GOOS != "linux" {
		return 0 // nur Ablauf geprüft (STYRIXA_RSS_ANY_OS)
	}
	pid := strconv.Itoa(cmd.Process.Pid)
	status, err := os.ReadFile("/proc/" + pid + "/status")
	if err != nil {
		t.Fatal(err)
	}
	var kb int
	for _, line := range strings.Split(string(status), "\n") {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "VmRSS:" {
			kb, _ = strconv.Atoi(f[1])
		}
	}
	if os.Getenv("STYRIXA_RSS_VARIANTS") != "" {
		t.Logf("  Aufschlüsselung (%s %s): %s", strings.Join(tags, ","), strings.Join(env, " "), smapsSummary(pid, bin))
	}
	return kb
}

// smapsSummary summiert die RSS je Bereich: Binary nach Rechten (Code r-x,
// nur lesbar r--, Daten rw-), anonymer Speicher (Go-Heap, Stacks, SQLite),
// sonstige Dateien.
func smapsSummary(pid, bin string) string {
	f, err := os.Open("/proc/" + pid + "/smaps")
	if err != nil {
		return err.Error()
	}
	defer f.Close()
	sums := map[string]int{}
	var cur string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 0 {
			continue
		}
		if strings.Contains(fields[0], "-") && len(fields) >= 5 { // Kopfzeile einer Abbildung
			name := ""
			if len(fields) >= 6 {
				name = fields[5]
			}
			perm := fields[1][:3]
			switch {
			case name == bin:
				cur = "binary " + perm
			case name == "":
				cur = "anonym " + perm
			case strings.HasPrefix(name, "["):
				cur = name
			default:
				cur = "datei " + filepath.Base(name)
			}
			continue
		}
		if fields[0] == "Rss:" && len(fields) >= 2 {
			n, _ := strconv.Atoi(fields[1])
			sums[cur] += n
		}
	}
	keys := make([]string, 0, len(sums))
	for k := range sums {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return sums[keys[i]] > sums[keys[j]] })
	var b strings.Builder
	for _, k := range keys {
		if sums[k] > 0 {
			fmt.Fprintf(&b, "%s=%d KB; ", k, sums[k])
		}
	}
	return b.String()
}
