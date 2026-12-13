package main

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"

	"github.com/julianirmler/styrixa-factory-platform/factory-api/internal/api"
	"github.com/julianirmler/styrixa-factory-platform/factory-api/internal/auth"
	"github.com/julianirmler/styrixa-factory-platform/factory-api/internal/catalog"
	"github.com/julianirmler/styrixa-factory-platform/factory-api/internal/news"
	"github.com/julianirmler/styrixa-factory-platform/factory-api/internal/selfupdate"
	"github.com/julianirmler/styrixa-factory-platform/factory-api/internal/ui"
)

// config: alles, was newServer braucht (Flags + Umgebung).
type config struct {
	env, addr, repo, cache, data, uiDir string
	githubToken, buildToken             string
	version                             string // eingebaute Version (ldflags), für /healthz und Neuigkeiten
	changelog                           []byte // CHANGELOG.md (eingebettet oder --changelog)
	uiFS                                fs.FS  // eingebettetes UI (Paket-Build), wenn --ui leer ist

	store api.ArtifactStore // nur Tests; sonst der Katalog
}

// server: fertiger Handler plus Katalog (main lädt ihn beim Start).
type server struct {
	handler http.Handler
	catalog *catalog.Catalog
	auth    *auth.Service
}

// newServer prüft die Betriebsart und baut die Handler-Kette:
// Sicherheits-Header → CrossOriginProtection → Anmeldung (test/prod) → Routen.
func newServer(cfg config) (*server, error) {
	switch cfg.env {
	case auth.EnvLocal, auth.EnvTest, auth.EnvProd:
	default:
		return nil, fmt.Errorf("--env %q: erlaubt sind local, test, prod", cfg.env)
	}
	online := cfg.env != auth.EnvLocal
	if online {
		// ADR-017: der Prozess lauscht nur auf 127.0.0.1, öffentlich nur über nginx.
		host, _, err := net.SplitHostPort(cfg.addr)
		if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
			return nil, fmt.Errorf("--addr %q: mit --env %s nur 127.0.0.1 bzw. ::1 (öffentlich über den Proxy)", cfg.addr, cfg.env)
		}
	}
	if cfg.env == auth.EnvTest && cfg.buildToken != "" {
		return nil, errors.New("--env test: STYRIXA_BUILD_TOKEN darf nicht gesetzt sein – das Testsystem baut keine Pakete (ADR-017)")
	}

	var acct *auth.Account
	if online {
		var err error
		if acct, err = auth.LoadAccount(cfg.data); err != nil {
			return nil, fmt.Errorf("--env %s: %w", cfg.env, err)
		}
	}
	svc := auth.New(cfg.env, cfg.data, acct)

	if err := os.MkdirAll(cfg.cache, 0o700); err != nil {
		return nil, err
	}
	cat := &catalog.Catalog{Repo: cfg.repo, CacheDir: cfg.cache, Token: cfg.githubToken}
	if b := catalog.NewBuilder(cfg.repo, cfg.buildToken); b != nil {
		cat.Builder = b
	}
	store := cfg.store
	if store == nil {
		store = cat
	}

	mux := http.NewServeMux()
	svc.Routes(mux)
	cat.Routes(mux)
	mux.Handle("POST /api/packages/{id}/deploy", &api.DeployHandler{Store: store})
	mux.Handle("GET /api/news", news.Handler(cfg.env, cfg.version, cfg.changelog))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		// Die Version sieht nur das Selbst-Update direkt am Server (Loopback,
		// ohne Proxy-Header), nicht wer über nginx kommt.
		if cfg.version != "" && auth.IsDirect(r) {
			w.Header().Set(selfupdate.VersionHeader, cfg.version)
		}
		w.Write([]byte("ok"))
	})
	if online {
		mux.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Write([]byte("User-agent: *\nDisallow: /\n"))
		})
	}
	if cfg.uiDir != "" {
		if _, err := os.Stat(cfg.uiDir + "/index.html"); err != nil {
			return nil, fmt.Errorf("--ui: %w", err)
		}
		mux.Handle("/", ui.Handler(cfg.uiDir))
	} else if cfg.uiFS != nil {
		mux.Handle("/", ui.HandlerFS(cfg.uiFS))
	}

	var h http.Handler = svc.Require(mux)
	// CSRF für alle POST-Anfragen: Sec-Fetch-Site bzw. Origin muss zum Host passen.
	h = http.NewCrossOriginProtection().Handler(h)
	h = securityHeaders(online, h)

	if cfg.env == auth.EnvProd && cat.Builder == nil {
		slog.Warn("no STYRIXA_BUILD_TOKEN: only prebuilt packages")
	}
	return &server{handler: h, catalog: cat, auth: svc}, nil
}

// APICSP: API-Antworten laden nichts und dürfen nicht eingebettet werden. Das
// UI setzt seine eigene, ebenso strenge ui.CSP (nur eigene Quellen).
const APICSP = "default-src 'none'; frame-ancestors 'none'"

func securityHeaders(online bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", APICSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		if online {
			h.Set("Strict-Transport-Security", "max-age=31536000")
			h.Set("X-Robots-Tag", "noindex, nofollow")
		}
		next.ServeHTTP(w, r)
	})
}
