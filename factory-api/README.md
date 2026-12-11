# factory-api

Go-Dienst der STYRIXA Factory. Baut ausschließlich mit `CGO_ENABLED=0`. Die Factory baut nicht selbst: Sie liefert die vorgebauten, signierten Pakete des neuesten GitHub-Releases aus (ADR-004).

- `internal/catalog`: Release-Katalog. Er liest `releases/latest`, prüft `SHA256SUMS` mit der ed25519-Signatur `SHA256SUMS.sig` (`ReleasePublicKey`, identisch zum CMS) und akzeptiert `modules.json` und jedes Paket nur mit passendem signiertem Hash. Pakete werden beim ersten Abruf geladen und geprüft und liegen dann unter `--cache/<sha256>.tar.gz`. Auch bei jedem Cache-Treffer wird erneut geprüft.
- `internal/deploy`: Deployment per **SSH** (Release-Ordner, systemd, Rollback) oder **FTP(S)** (CGI-Modus für Shared-Webspace). Eigener schlanker FTPS-Client (wegen `SITE CHMOD`), einzige Abhängigkeit: `golang.org/x/crypto/ssh`.
- `internal/api`: Deploy-Endpunkt, Log-Stream per Server-Sent Events.
- `internal/ui`: liefert mit `--ui <ordner>` das gebaute `factory-ui` aus demselben Ursprung aus (CSP, `nosniff`, `no-referrer`; `index.html` `no-cache`, `/assets/` ein Jahr `immutable`). Dadurch braucht die API keine CORS-Header.
- `internal/auth`: vorläufige Anmeldung (Session F.1, ADR-017): ein Admin-Konto mit argon2id-Passwort (RFC 9106: 64 MiB, t=3, p=4) und Pflicht-2FA per TOTP in `<data>/admin.json` (0600). TOTP- und QR-Code sind aus `cms-template/internal/modules/users` **kopiert** (anderes Go-Modul). Sitzungen: Cookie `factory_session` (`HttpOnly`, `SameSite=Strict`, online `Secure`, 12 h), serverseitig im Speicher und als SHA-256 der ID in `<data>/sessions.json` (übersteht Neustarts). Sperre nach 5 Fehlversuchen für 15 Min., zusätzlich höchstens 10 Fehlversuche je IP in 15 Min. `X-Forwarded-For/-Proto` gelten nur von 127.0.0.1/::1.
- `cmd/factory-api`: Server (`--env`, `--addr`, `--repo`, `--cache`, `--data`, `--ui`; optional `GITHUB_TOKEN` für ein höheres API-Limit, `STYRIXA_BUILD_TOKEN` für Build bei Bedarf).

## Betriebsarten (`--env`)

| | `local` (Standard) | `test` | `prod` |
|---|---|---|---|
| Anmeldung | keine | Pflicht | Pflicht |
| Start ohne Admin-Konto | ja | verweigert | verweigert |
| Build bei Bedarf | mit Token | **aus** – Start verweigert, wenn `STYRIXA_BUILD_TOKEN` gesetzt ist | mit Token |
| Listen-Adresse | beliebig | nur Loopback | nur Loopback |
| HSTS, `X-Robots-Tag: noindex`, `/robots.txt` | – | ja | ja |
| UI | – | oranges Banner „Testsystem“ | – |

Ohne gültige Sitzung antworten in test/prod alle `/api/*`-Routen mit 401 (`{"error","env"}`), ausgenommen Anmelden und Abmelden; `/healthz` und das UI bleiben erreichbar. POST-Anfragen prüft `http.CrossOriginProtection` (CSRF). Alle Antworten tragen `X-Content-Type-Options`, `X-Frame-Options: DENY`, `Referrer-Policy` und eine CSP (API: `default-src 'none'`).

Admin-Konto anlegen oder zurücksetzen (am Server, Passwort wird verdeckt abgefragt, nie als Argument):

```bash
factory-api admin create --data ~/factory/data --issuer "STYRIXA Factory Test"
factory-api admin create --data ~/factory/data --replace   # Passwort und 2FA neu, alle Sitzungen enden nach Neustart
```

## Endpunkte

| Methode + Pfad | Ergebnis |
|---|---|
| `GET /api/catalog` | `{release, modules, targets}` aus der signierten `modules.json` |
| `GET /api/packages/select?modules=media,shop&target=linux/amd64` | passendes Paket (`id`, `sha256`, `size`, `modules`, `downloadUrl`). Pflichtmodule werden ergänzt; ungültige Auswahl → 422 |
| `GET /api/packages/{id}/download` | geprüftes tar.gz; Prüfsumme falsch → 502 |
| `POST /api/packages/{id}/deploy` | Deploy per SSH/FTPS (SSE), siehe `internal/api/deploy.go` |
| `POST /api/auth/login` | `{name, password, code}` → `{env, user}` + Sitzungs-Cookie; 401 falsch, 429 gesperrt |
| `POST /api/auth/logout` | 204, Sitzung gelöscht |
| `GET /api/session` | `{env, user}`; ohne Sitzung 401 mit `{env}` (für Banner und Anmeldeseite) |
| `GET /robots.txt` | nur test/prod: `Disallow: /` |
| `GET /` | gebautes UI, nur mit `--ui` |

Kunden-Konten (Magic-Link) folgen mit 6.1; das Admin-Konto bleibt dann als Betreiber-Zugang.
