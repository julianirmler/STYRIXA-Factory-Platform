// factory-api – Release-Katalog und Deploy-Dienst der STYRIXA Factory.
// Liefert signierte CMS-Pakete aus dem neuesten GitHub-Release als Download
// oder per SSH/FTPS-Deploy aus. Fehlt das Paket einer gültigen Auswahl, startet
// sie den Workflow build.yml über die GitHub-API (Build bei Bedarf, ADR-015).
//
// Betriebsarten (--env, ADR-017):
//
//	local  Standard: ohne Anmeldung, nur am eigenen Rechner
//	test   Testsystem: Anmeldung Pflicht, Banner, kein Build bei Bedarf
//	       (Start verweigert, wenn STYRIXA_BUILD_TOKEN gesetzt ist)
//	prod   Produktivsystem: Anmeldung Pflicht
//
// In test und prod verweigert der Start ohne Admin-Konto. Anlegen bzw.
// zurücksetzen am Server: factory-api admin create [--data …] [--replace].
//
// Weitere Befehle (F.2):
//
//	factory-api version                         eingebaute Version
//	factory-api update --channel edge|stable    Selbst-Update mit Signaturprüfung,
//	                                            Health-Check und Rollback
//
// Umgebung:
//
//	GITHUB_TOKEN         optional, nur Lesezugriff (höheres Rate-Limit)
//	STYRIXA_BUILD_TOKEN  fein abgestuftes Token, nur „Actions: read and write“ auf
//	                     dieses Repository; ohne es gibt es nur vorgebaute Pakete.
//	                     Wird nie geloggt, gespeichert oder ausgegeben.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/julianirmler/styrixa-factory-platform/factory-api/internal/news"
	"github.com/julianirmler/styrixa-factory-platform/factory-api/internal/ui"
)

// version setzt der Paket-Build per -ldflags "-X main.version=…"
// (edge-<zeit>-<commit> bzw. X.Y.Z); lokal bleibt „dev“.
var version = "dev"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "admin":
			os.Exit(adminCommand(os.Args[2:]))
		case "update":
			os.Exit(updateCommand(os.Args[2:]))
		case "version":
			fmt.Println(version)
			return
		}
	}

	var cfg config
	flag.StringVar(&cfg.env, "env", "local", "Betriebsart: local, test oder prod")
	flag.StringVar(&cfg.addr, "addr", "127.0.0.1:8090", "Listen-Adresse")
	flag.StringVar(&cfg.repo, "repo", "julianirmler/STYRIXA-Factory-Platform", "GitHub-Repository mit den Releases")
	flag.StringVar(&cfg.cache, "cache", "./cache", "Ordner für geprüfte Pakete")
	flag.StringVar(&cfg.data, "data", "./data", "Ordner für Admin-Konto und Sitzungen")
	flag.StringVar(&cfg.uiDir, "ui", "", "Ordner mit dem gebauten factory-ui (leer = eingebautes UI bzw. keines)")
	changelog := flag.String("changelog", "../CHANGELOG.md", "CHANGELOG.md für „Neuigkeiten“, wenn keine eingebaut ist")
	flag.Parse()
	cfg.version = version
	cfg.uiFS = ui.Bundled()
	if cfg.changelog = news.Bundled(); cfg.changelog == nil {
		cfg.changelog, _ = os.ReadFile(*changelog) // fehlt sie, bleibt „Neuigkeiten“ leer
	}
	cfg.githubToken = os.Getenv("GITHUB_TOKEN")
	cfg.buildToken = os.Getenv("STYRIXA_BUILD_TOKEN")
	os.Unsetenv("STYRIXA_BUILD_TOKEN") // nicht an Kindprozesse vererben

	srv, err := newServer(cfg)
	cfg.buildToken = ""
	if err != nil {
		slog.Error("start refused", "err", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	if err := srv.catalog.Load(ctx); err != nil {
		slog.Warn("no valid release yet, retrying on demand", "err", err)
	}
	cancel()

	hs := &http.Server{Addr: cfg.addr, Handler: srv.handler, ReadHeaderTimeout: 10 * time.Second}
	slog.Info("factory-api listening", "addr", cfg.addr, "env", cfg.env, "repo", cfg.repo, "ui", cfg.uiDir, "bundledUI", cfg.uiFS != nil, "version", version, "buildOnDemand", srv.catalog.Builder != nil)
	if err := hs.ListenAndServe(); err != nil {
		slog.Error("server", "err", err)
		os.Exit(1)
	}
}

func usageAdmin() {
	fmt.Fprintln(os.Stderr, "Aufruf: factory-api admin create [--data ./data] [--name admin] [--issuer \"STYRIXA Factory\"] [--replace]")
}
