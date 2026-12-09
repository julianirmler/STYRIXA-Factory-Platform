# STYRIXA Factory Platform

Custom-CMS-Generator von **STYRIXA Digital Technology Studio**. Nutzer wählen Module, die Factory kompiliert daraus ein CGO-freies Go-Single-Binary mit eingebetteter SQLite (`modernc.org/sqlite`) und liefert es als `.tar.gz` aus.

## Struktur

| Ordner | Inhalt | Stand |
|---|---|---|
| `factory-ui/` | React + Vite + Tailwind Configurator (Modulauswahl, Ziel-OS, Build) | UI-Mockup (`src/StyrixaFactoryConfigurator.jsx`), Build simuliert |
| `factory-api/` | Go-Backend: Release-Katalog und Deploy-Dienst (SSH / FTPS) | Deploy fertig + getestet, Katalog geplant |
| `cms-template/` | STYRIXA-CMS-Quellcode, Module per `//go:build mod_<name>` | Kern-Registry, Shop-Modul (Gerüst), Media-Platzhalter |

## Module

| Nr | Modul | Build-Tag | |
|---|---|---|---|
| 01 | Dashboard | `mod_dashboard` | Pflicht |
| 02 | Content Management | `mod_content` | Pflicht |
| 03 | Media Management | `mod_media` | optional |
| 04 | SEO & GEO Management | `mod_seo` | optional |
| 05 | User Management | `mod_users` | optional |
| 06 | Design Management | `mod_design` | optional |
| 07 | Theme Management | `mod_themes` | optional, benötigt `mod_design` |
| 08 | Shop Management | `mod_shop` | optional, benötigt `mod_media` |

## Builds

Builds bei Bedarf (ADR-015): Bei jedem Release-Tag `v*` baut GitHub Actions die **Vorlagen** (`builds/vorlagen.json`) und jede schon einmal bestellte Kombination (`builds/bestellt.json`) für 4 Plattformen, signiert die Prüfsummen mit ed25519 und hängt alles ans Release (`.github/workflows/release.yml`). Jede andere gültige Kombination baut `.github/workflows/build.yml` bei der ersten Bestellung nach – gestartet von der factory-api, reproduzierbar (`-trimpath -buildvcs=false`, leere Build-ID, deterministisches tar.gz, gleiche Go-Version laut Release-Asset `GOVERSION`), mit eigener signierter `SHA256SUMS-<key>` – und trägt sie in `builds/bestellt.json` ein. Lokal: `make check` (inkl. `make repro`: zweimal bauen → gleiche SHA-256).

Für den Build bei Bedarf braucht die factory-api die Umgebungsvariable `STYRIXA_BUILD_TOKEN`: ein fein abgestuftes Token **nur für dieses Repository** mit **nur „Actions: Read and write“**. Es wird nie geloggt, gespeichert oder ausgegeben; ohne Token liefert die Factory nur vorgebaute Pakete.

## Build-Regeln

- Immer `CGO_ENABLED=0`.
- Ein Modul wird ausschließlich über `cms-template/cmd/styrixa/mod_<name>.go` (mit `//go:build mod_<name>`) importiert und meldet sich in `init()` per `core.Register()` an.
- Fehlende Abhängigkeiten scheitern bereits beim Kompilieren (Guard-Dateien wie `guard_shop.go`) und zusätzlich zur Laufzeit in `core.Modules()`.

```bash
cd cms-template
go test ./...
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -buildvcs=false -ldflags "-s -w -buildid=" \
  -tags "mod_media mod_shop" -o dist/styrixa ./cmd/styrixa
```

## Auslieferung / Deployment

Nach dem Build wählt der Kunde in Schritt 4:

| Weg | Für | Ablauf |
|---|---|---|
| **Download** | Selbst-Installation | `.tar.gz` herunterladen |
| **SSH** | VPS, Managed Server, Hosting mit SSH | Plattform-Check (`uname`) → `releases/<zeitstempel>/` → atomarer Wechsel von `current` → systemd-User-Service (Fallback nohup) → Health-Check per SSH-Tunnel → bei Fehler automatischer Rollback; 3 Releases bleiben erhalten |
| **FTP(S)** | Shared-Webspace mit Apache | Binary als `styrixa.cgi` + `.htaccess` (CGI-Routing), geschützter Datenordner `styrixa-data/`, bestehende `.htaccess` wird gesichert, `styrixa.db` nie überschrieben → Health-Check über die Website-URL → bei Fehler vorherige `styrixa.cgi` zurück |

Sicherheit:
- Server-Identität wird immer geprüft: SSH-Host-Key bzw. FTPS-Zertifikat per SHA-256-Fingerprint, den der Kunde im UI bestätigt (danach gepinnt; Abweichung = Abbruch).
- Zugangsdaten nur für die Dauer des Deployments im Speicher, nie geloggt oder gespeichert.
- SSRF-Schutz: Die Factory verbindet sich nur mit öffentlichen IP-Adressen (kein localhost, keine privaten Netze, keine Cloud-Metadaten).
- Unverschlüsseltes FTP nur mit ausdrücklicher Freigabe.

API: `POST /api/builds/{id}/deploy` streamt das Deploy-Log als Server-Sent Events (`log`, `identity`, `result`, `error`).

Das CMS erkennt den CGI-Modus automatisch (`GATEWAY_INTERFACE`) und bietet `/healthz`.

Erstinstallation: `/install` (Seitentitel, Region, GISA-Zahl, Admin-Konto) verlangt einen **Einmal-Code**. Beim SSH-/FTP-Deploy legt die Factory ihn als `install-code` im Datenordner ab und zeigt ihn an; bei der Download-Variante erzeugt das CMS die Datei selbst (Server-Modus meldet den Pfad beim Start). Nach der Installation wird die Datei gelöscht und `/install` antwortet mit 404.

Umgebungsvariablen des CMS: nur `STYRIXA_DATA` (Datenordner) und `STYRIXA_ADDR` (Listen-Adresse). Stripe-Schlüssel stehen seit Session 1.2 in den Settings (`core_settings`, Schlüssel `shop.stripe.*`); `STYRIXA_STRIPE_SECRET_KEY`, `STYRIXA_STRIPE_WEBHOOK_SECRET` und `STYRIXA_STRIPE_API_VERSION` gibt es nicht mehr. Eingabe im Admin folgt mit den Shop-Einstellungen (Phase 5). Der SMTP-Zugang für den Passwort-Reset steht ebenfalls in den Settings (`mail.smtp.host`, `mail.smtp.port`, `mail.smtp.user`, `mail.smtp.password`, `mail.from`; nur mit STARTTLS); die Basis-URL für Links in Mails (`site.url`) setzt `/install`.

```bash
cd factory-api
go mod tidy          # erzeugt go.sum (Checksummen werden gegen sum.golang.org geprüft)
go get -u golang.org/x/crypto && go mod tidy   # aktuelle Sicherheitsfixes
go test ./...        # FTP-Tests brauchen: pip install pyftpdlib pyopenssl
```

## Hinweis Shop

Steuersätze (AT/DE/CH, inkl. AT 4,9 % ab 1.7.2026) liegen mit Gültigkeitsdatum in `shop_tax_rates`. Die Startwerte sind vom Betreiber zu prüfen und ersetzen keine Steuerberatung.
