package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/julianirmler/styrixa-factory-platform/factory-api/internal/selfupdate"
)

// updateCommand: „factory-api update --channel edge|stable“ (F.2, ADR-017).
// Lädt das signierte Paket vom GitHub-Release (ohne Token), prüft Signatur und
// SHA-256, legt es unter <base>/releases/<zeit>/ ab, stellt current um, startet
// den systemd-User-Dienst neu und wartet auf /healthz. Wird die neue Version
// nicht gesund, ist die vorherige sofort wieder aktiv. Behält 3 Versionen.
//
// Exit-Code: 0 aktualisiert oder schon aktuell, 1 Fehler (bei Rollback läuft
// die vorherige Version), 2 Aufruffehler.
func updateCommand(args []string) int {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	channel := fs.String("channel", "", "Kanal: edge (jeder Stand von main, Testsystem) oder stable (Releases factory-v*, Produktivsystem)")
	base := fs.String("base", defaultBase(), "Installationsordner mit releases/ und current")
	repo := fs.String("repo", "julianirmler/STYRIXA-Factory-Platform", "GitHub-Repository mit den Factory-Releases")
	service := fs.String("service", "styrixa-factory", "systemd-User-Dienst, der neu gestartet wird")
	health := fs.String("health", "http://127.0.0.1:8090/healthz", "Health-Check der Factory (Test: Port 8091)")
	noRestart := fs.Bool("no-restart", false, "nur installieren und umschalten, nicht neu starten (Erstinstallation)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *channel != selfupdate.ChannelEdge && *channel != selfupdate.ChannelStable {
		fmt.Fprintln(os.Stderr, "Aufruf: factory-api update --channel edge|stable [--base ~/factory] [--service styrixa-factory] [--health http://127.0.0.1:8090/healthz] [--no-restart]")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()

	u := &selfupdate.Updater{
		Repo: *repo, Base: *base, Service: *service, HealthURL: *health, NoRestart: *noRestart,
		Log: func(f string, a ...any) { fmt.Printf(time.Now().Format("15:04:05")+" "+f+"\n", a...) },
	}
	res, err := u.Run(ctx, *channel)
	if err != nil {
		if errors.Is(err, selfupdate.ErrBusy) {
			fmt.Fprintln(os.Stderr, "Übersprungen:", err)
			return 0 // Timer und Hand-Update gleichzeitig: kein Fehlerfall
		}
		fmt.Fprintln(os.Stderr, "Fehler:", err)
		return 1
	}
	if res.Updated {
		fmt.Printf("Aktualisiert: %s → %s\n", orDash(res.Previous), res.Version)
	} else {
		fmt.Printf("Aktuell: %s\n", res.Version)
	}
	return 0
}

func orDash(s string) string {
	if s == "" {
		return "–"
	}
	return s
}

// defaultBase: ~/factory (Aufbau aus F.3).
func defaultBase() string {
	if h, err := os.UserHomeDir(); err == nil {
		return filepath.Join(h, "factory")
	}
	return "factory"
}
