# Factory am Server – Vorlagen (F.2)

Vorlagen für die systemd-User-Dienste der Online-Factory (ADR-017). Die vollständige
Einrichtung am VPS (Plesk, DNS, Zertifikate, Admin-Konten) folgt in Session F.3 und
wird in `docs/betrieb/FACTORY-SERVER.md` beschrieben.

| Datei | Wohin | Zweck |
|---|---|---|
| `test/styrixa-factory.service` | `~/.config/systemd/user/` (Test-Benutzer) | Testsystem auf `127.0.0.1:8091`, `--env test` |
| `test/styrixa-factory-update.service` + `.timer` | ebenda | holt alle 15 Minuten den neuesten Stand von `main` (Kanal `edge`) |
| `prod/styrixa-factory.service` | `~/.config/systemd/user/` (Produktiv-Benutzer) | Produktivsystem auf `127.0.0.1:8090`, `--env prod` |
| `prod/factory.env.example` | `~/factory/factory.env` (0600) | Build-Token nur am Produktivsystem |

## Aufbau je Systembenutzer

```
~/factory/
  releases/20261213T101500Z/factory-api   (+ VERSION)   höchstens 3 Versionen
  current -> releases/…                                 aktive Version
  data/    Admin-Konto, Sitzungen
  cache/   geprüfte CMS-Pakete
  factory.env
```

## Pakete und Updates

- Jeder Push auf `main` ersetzt das Vorab-Release `factory-edge`, jeder Tag `factory-vX.Y.Z`
  erzeugt ein Release (Workflow `factory-release.yml`). Ein Paket ist **ein** Programm
  (`factory-api` mit eingebautem UI und Changelog) für linux/amd64 bzw. linux/arm64,
  reproduzierbar und mit demselben ed25519-Schlüssel signiert wie die CMS-Pakete.
- `factory-api update --channel edge|stable` lädt ohne Token von GitHub, prüft Signatur
  und SHA-256, entpackt nach `releases/<zeit>/`, prüft `factory-api version`, stellt
  `current` um, startet den Dienst neu und wartet auf `/healthz` (mit Versionsprüfung).
  Wird die neue Version nicht gesund, ist sofort wieder die vorherige aktiv
  (Exit-Code 1). Gleiche Version → nichts zu tun; ältere Version → Abbruch.
- **Test:** automatisch über den Timer (Kanal `edge`). **Produktiv:** nur per Befehl:

  ```bash
  ~/factory/current/factory-api update --channel stable
  ```

## Erstinstallation (Kurzfassung, Details in F.3)

1. Paket und `SHA256SUMS` vom Release holen und prüfen:
   `sha256sum -c --ignore-missing SHA256SUMS`. Die Signatur lässt sich vorab am eigenen
   Rechner prüfen: `cd cms-template && go run ./tools/sign -verify -pub <ReleasePublicKey> SHA256SUMS`.
2. Entpacken und damit die signierte Version installieren lassen (der Dienst existiert noch nicht):
   `./factory-api update --channel edge --no-restart` (Produktiv: `--channel stable`).
3. Unit (und am Testsystem den Timer) nach `~/.config/systemd/user/` kopieren, dann
   `systemctl --user daemon-reload && systemctl --user enable --now styrixa-factory`
   (Test zusätzlich: `systemctl --user enable --now styrixa-factory-update.timer`).

Rollback von Hand: `ln -sfn releases/<ältere> ~/factory/current.tmp && mv -Tf ~/factory/current.tmp ~/factory/current && systemctl --user restart styrixa-factory`.
