# Phase E – Erweiterungen für Websites (Sessions E.1–E.11)

Diese Datei wird über `CLAUDE.md` geladen – seit 09.12.2026 auf Entscheidung des Nutzers schon vor dem Release `v0.5.0` (das nach den manuellen Stripe-Testbestellungen folgt). Sie ergänzt die Projektregeln, ersetzt sie nicht. Reihenfolge der Phasen: **5 → E → K → 6 → 7**.

**Ziel:** Das CMS deckt die häufigsten Wünsche für Firmen-, Vereins- und Dienstleister-Websites ab: **Formulare, Mehrsprachigkeit, Mitgliederbereich, Veranstaltungen, Termine/Buchungen, Newsletter-Anmeldung**. Alles ohne Code-Plugins (Entscheidung 08.12.2026, ADR-016). Damit weitere Module die Factory nicht sprengen, werden Pakete künftig **bei Bedarf gebaut** (ADR-015).
**Umfang:** 11 Sessions plus 1 Session „Deploy-Schlüssel“ (D.3), 1 Session „Inhalte importieren“, 3 Sessions „Factory online“ und 3 Sessions interaktive Hilfe „Lotse“ in der Reihenfolge **E.1 ✓ → F.1 ✓ → F.2 ✓ → D.3 ✓ → T.1 ✓ → L.1 → L.2 → L.3 → F.3 → E.2 → … → E.11** (L.1–L.3 am 16.12.2026 vor F.3 gezogen), jede einzeln mit `/clear` dazwischen. **Modell:** Sonnet; **Opus für E.1 (Build bei Bedarf, Signatur), F.1 (Anmeldung) und E.4 (Mehrsprachigkeit im Kern)** 🟣.

## Ausgangslage (nach Phase 5)

Vorhanden – benutzen, nicht neu bauen:
- **Kern:** Settings, `SMTPMailer` **mit Anhängen** (5.6), Lazy-Jobs und Cron-Endpunkt, „after“-Hook für Versand nach der Antwort, Rollen inkl. `customer`, 2FA, CSRF (`.CSRF` auf öffentlichen Seiten ab 5.5), öffentliche CSP, `PublicHead`/`PublicFoot`, `stx:head`/`stx:foot`, `TaskSource` („Zu erledigen“, D.1), `PublicRenderer`, `UserMessager`, `StructuredData`.
- **Content:** Seiten mit Revisionen und Hierarchie, Editor.js mit Sanitizer, Pflichtseiten-Register (5.1).
- **Users:** Kundenkonto unter `/konto` (5.9).
- **Shop:** Dienstleistungsprodukte, signierte Links (HMAC, 5.6), PDF-Schreiber (5.6).
- **Factory:** `release.yml` baut alle Kombinationen vor (ADR-004), Katalog in der factory-api, Design aus D.2.

## Phasenweite Regeln (zusätzlich zu CLAUDE.md)

- **Keine Code-Plugins** (kein Go-`plugin`, kein WebAssembly). Neue Funktionen sind Kern-Funktionen oder Module mit Build-Tag (ADR-016).
- **Kern bleibt klein:** In den Kern kommen nur Formulare und Mehrsprachigkeit, weil andere Module darauf aufbauen. Alles andere ist Modul oder Erweiterung eines bestehenden Moduls.
- **Formulare sind die einzige Eingabestelle für Besucher.** Anmeldung zu Veranstaltungen, Buchung, Registrierung und Newsletter nutzen den Formular-Kern über eine Kern-Schnittstelle – keine eigenen Formular-Handler mit eigener Spam- und Datenschutzlogik.
- **Spamschutz ohne Fremddienst:** verstecktes Feld, signierter Zeitstempel (HMAC, Mindestdauer), Rate-Limit je IP-Hash. Kein reCAPTCHA, kein hCaptcha, keine externe Anfrage.
- **Personenbezogene Daten** nie loggen; jede Einsendungsart hat eine Löschfrist und taucht in Auskunft/Anonymisierung aus 5.9 auf.
- **CGI-tauglich:** Erinnerungen und Sync über Lazy-Jobs/Cron-Endpunkt, nie Goroutinen über die Anfrage hinaus.
- **Zeit:** Termine in UTC speichern, in `Europe/Vienna` (bzw. Site-Zeitzone) anzeigen; Sommerzeit-Wechsel in Tests.
- **Themes:** neue Theme-Daten nur **additiv** (Theme-Spezifikation v1.1); bestehende v1-Themes laufen unverändert, für neue Seitentypen gibt es Kern-Rückfall-Templates.
- **Mobile First** und WCAG AA für alle neuen öffentlichen Templates und Admin-Seiten (Bausteine aus D.1).
- **Hilfe gehört zur Funktion (ab L.1):** Jede Session, die Admin-Seiten oder Factory-Schritte anlegt oder ändert, liefert die Lotse-Artikel, Feldhinweise und Tour-Schritte im selben Commit mit. Die Abdeckungstests aus L.1–L.3 schlagen sonst fehl.

---

## Session E.1 – Factory: Build bei Bedarf 🟣 Opus

**Abnahme:** unbekannte, gültige Kombination wird bestellt → CI baut → Signatur gültig → Factory liefert aus; zweiter Build derselben Kombination ergibt dieselbe SHA-256 (reproduzierbar); ungültige Kombination (fehlende Abhängigkeit, unbekanntes Modul) wird vor dem Start abgelehnt; GitHub-Token erscheint in keinem Log.
- **ADR-015 umsetzen:** `release.yml` baut nur noch die **Vorlagen-Kombinationen** (Website, Website mit eigenem Design, Online-Shop, Komplett) plus alle Kombinationen aus `builds/bestellt.json` vor.
- Neuer Workflow `build.yml` (`workflow_dispatch`, Eingaben: Version, sortierte Modul-IDs). Prüft die Kombination gegen `modules.json` (gleicher Code wie `tools/matrix`), baut alle 4 Plattformen mit `-trimpath -buildvcs=false -ldflags "-buildid="`, signiert mit demselben ed25519-Schlüssel, lädt die Pakete als Assets an das Release der Version und ergänzt `builds/bestellt.json` per Commit.
- **factory-api:** Katalog unterscheidet „sofort verfügbar“ und „wird gebaut (ca. 3–5 Min.)“; startet `build.yml` über die GitHub-API (fein abgestuftes Token nur mit `actions:write` auf dieses Repo, nur aus Umgebungsvariable, nie in Datei/Log/Antwort); fragt den Status ab; doppelte Bestellungen derselben Kombination starten keinen zweiten Lauf.
- **factory-ui:** Wartezustand mit Fortschritt im D.2-Design; bei Fehler verständliche Meldung, kein technischer Text.
- **Selbst-Update (Vorgriff auf 6.3):** Da jede je bestellte Kombination in `builds/bestellt.json` steht, baut jedes neue Release sie mit – Update-Pakete fehlen nie.
- `CLAUDE.md` („Was das ist“) und Phase-0-/Phase-2-Doku auf ADR-015 anpassen.

## Session T.1 – Inhalte importieren (Content-ZIP)

**Entscheidungen 13.12.2026:** Inhalte kommen als **eigenes Content-ZIP**; Themes bleiben reines Layout (kein `content/` im Theme). Importierte Seiten sind **immer Entwürfe**. Grenze **50 MB** je Paket. Die Session wird **vorgezogen** und kommt als nächste (nach D.3, vor F.3).

**Abnahme:**
- Auf der Admin-Seite *Themes → Content-Import* (`/admin/themes/import`, nur `admin`) lädt man ein Content-ZIP hoch. **Nur mit `mod_themes`** (Entscheidung 13.12.2026): ohne Themes-Modul gibt es keinen Import. Die Import-Logik liegt im Themes-Paket und legt Seiten über eine Kern-Schnittstelle `PageImporter` (Content) an – kein Modulimport. Eine **Vorschau** zeigt, welche Seiten (Titel, Adresse, Elternseite) und Bilder entstehen und was übersprungen wird. Erst „Import starten“ legt etwas an.
- Alle Seiten entstehen als **Entwurf**. Die Revision trägt den Vermerk „Importiert aus ‹Paketname› ‹Version›“, in der Seitenliste steht die Markierung „Import“.
- **Nichts wird überschrieben.** Belegte Adressen bekommen eine Nummer angehängt (`kontakt-2`). Reservierte Slugs und Pflichtseiten (`impressum`, `agb`, `datenschutz…`, `widerruf…` u. a.) lehnt die Prüfung mit Hinweis auf *Rechtliches* ab.
- **„Import rückgängig machen“** löscht alle Seiten und Bilder dieses Imports, die seitdem **nicht bearbeitet** wurden, und nennt die übrigen.
- Die Negativ-Suite aus 4.6 gilt sinngemäß:
  - Zip-Slip, Symlinks, Größe, Dateianzahl, Zip-Bombe
  - Raw-HTML, `<script>`, `on…=`, `javascript:`
  - externe Bild-Adressen
  - Bilder mit falschen Magic Bytes
  - mehr als 50 Seiten bzw. 60 Bilder
  - unbekannte Felder im Manifest
  Jede Ablehnung kommt mit deutscher Meldung und Dateiname.
- Ohne `mod_media` werden Bilder übersprungen, mit Hinweis. Ohne `mod_themes` ist der Import nicht im Binary. Isolationstests prüfen beides.
- Ein Test importiert ein Beispielpaket mit Markdown und mit Editor.js-JSON. Danach sind die Seiten als Entwurf vorhanden, und nach dem Veröffentlichen erscheint das Menü in der richtigen Reihenfolge.
- **Paketformat „STYRIXA Content-Paket v1“** (Doku für Kunden und Designer in `docs/kunden/INHALTSPAKET.md`, mit Beispiel-ZIP unter `docs/kunden/beispiele/`):
  - `content.json`: Name, Version, Sprache, Seitenliste mit Titel, Slug, Elternseite, Reihenfolge, Startseite ja/nein, optional SEO-Titel und -Beschreibung sowie Kurzantwort. Unbekannte Felder werden abgelehnt.
  - Seiten wahlweise als `pages/<slug>.json` im Editor.js-Format des CMS (Blöcke aus 3.2 außer `raw`) **oder** als `pages/<slug>.md`.
  - Markdown nur in einer **festen Teilmenge**: `#`/`##`/`###`, Absätze, `-`/`1.`-Listen, `**fett**`, `*kursiv*`, `[Text](Adresse)`, `> Zitat`, `---`, `![Alt-Text](media/datei.jpg)`.
    - Ein eigener kleiner Umwandler erzeugt daraus Editor.js-Blöcke. Kein Markdown-Parser als Abhängigkeit.
    - Nicht unterstütztes (HTML, Tabellen, Code-Blöcke) wird gemeldet, nicht still verworfen.
  - `media/`: JPEG, PNG oder WebP, Alt-Texte und Ordner in `media/media.json`. Fehlende Alt-Texte gibt es als Warnung.
  - **Nie im Paket:** Pflichtseiten, Betreiberangaben, Benutzer, Design-Einstellungen, Shop-Daten.
- **Ablauf:**
  - Die Prüfung läuft serverseitig vollständig im Speicher vor jedem Schreiben.
  - Der Import selbst läuft schrittweise per htmx mit Fortschrittsanzeige (CGI-tauglich, jeder Schritt eine Anfrage).
  - Bilder laufen über dieselbe **Verkleinerung im Browser** wie normale Uploads (ADR-001).
  - Seiten gehen durch den Sanitizer aus 3.1.
  - Bilder im Text werden auf die neuen Medien-Adressen umgeschrieben.
  - Kern-Schnittstellen `PageImporter` (Content) und `MediaImporter` (Media), damit Themes weder Content noch Media importiert.
- **Lotse** bekommt den Artikel „Inhalte importieren“ (falls L.1 schon umgesetzt ist), außerdem gibt es einen Changelog-Eintrag.
- Erweiterungen später: Formular-Block (nach E.2), mehrsprachige Pakete (nach E.4), Produkte (offen).

## Session F.1 – Factory: vorläufige Anmeldung und Betriebsarten 🟣 Opus

**Abnahme:**
- Mit `--env test|prod` antworten alle `/api/*`-Routen ohne gültige Sitzung mit 401. Ausgenommen sind nur Anmeldung, Abmeldung und `/healthz`.
- Der Start mit `--env test|prod` ohne angelegtes Admin-Konto wird verweigert.
- Nach 5 Fehlversuchen ist das Konto 15 Minuten gesperrt (Test). Danach gilt ein Rate-Limit je IP.
- `--env test` startet nicht, wenn ein Build-Token gesetzt ist.
- Passwörter, TOTP-Geheimnisse, Sitzungs-IDs und Deploy-Zugangsdaten erscheinen in keinem Log (Test durchsucht die Log-Ausgabe).
- `--env local` (Standard) verhält sich wie bisher.

- **ADR-017 umsetzen.** Die factory-api lauscht weiter nur auf `127.0.0.1`. Öffentlich erreichbar ist sie nur über den nginx-Proxy von Plesk.
- **Ein Admin-Konto.**
  - Angelegt wird es am Server mit `factory-api admin create`. Das Passwort wird verdeckt abgefragt und steht nie als Argument oder in einer Umgebungsvariable.
  - Gespeichert wird der Hash mit argon2id (`golang.org/x/crypto`, bereits erlaubt) in `<data>/admin.json` (0600).
  - 2FA per TOTP ist Pflicht. Beim Anlegen erscheint der QR-Code im Terminal (Text-QR) oder der Schlüssel als Text.
  - Der TOTP-Code wird bewusst **kopiert, nicht importiert**: Die Logik stammt aus `cms-template/internal/modules/users/totp.go`, liegt aber in einem anderen Go-Modul.
- **Sitzung.**
  - Cookie mit `Secure`, `HttpOnly` und `SameSite=Strict`, Laufzeit 12 Stunden, nur serverseitig gespeichert.
  - CSRF-Schutz für alle POST-Anfragen per `http.CrossOriginProtection`.
  - Abmelden löscht die Sitzung.
- **Betriebsarten.** `--env` steuert:
  - **local:** wie bisher, ohne Anmeldung, nur 127.0.0.1.
  - **test:** Anmeldung Pflicht, oranges Banner „Testsystem“ in der UI, **Build bei Bedarf aus**, also nur vorgebaute Pakete. `noindex` gilt in beiden Online-Betriebsarten.
  - **prod:** Anmeldung Pflicht, Build bei Bedarf mit Token aus der Umgebungsvariable.
- **Proxy.** `X-Forwarded-For` und `X-Forwarded-Proto` werden nur ausgewertet, wenn die Anfrage von 127.0.0.1 kommt. Ausgewertet werden sie für das Rate-Limit und das Cookie-Flag `Secure`.
- **Sicherheits-Header.** Strenge CSP ohne externe Quellen, `frame-ancestors 'none'`, HSTS nur in test und prod.
- **UI.** Anmeldeseite im D.2-Design: Code als **ein** Feld mit `autocomplete="one-time-code"`, Abmelden-Button in der Kopfzeile. Hilfetext dazu im Sinne des Lotsen.
- **Ersetzt wird die vorläufige Anmeldung durch 6.1** (Kundenkonten per Magic-Link). Das Admin-Konto bleibt dann als Betreiber-Zugang bestehen.

## Session F.2 – Factory als signiertes Paket, Server holt Updates selbst

**Abnahme:**
- Bei jedem Push auf `main` baut CI das Paket `factory-edge`, bei jedem Tag `factory-v*` ein Release.
- Das Paket enthält **ein** Programm: factory-api mit eingebettetem UI (`go:embed` des `dist`-Ordners), für linux/amd64 und linux/arm64. Es ist reproduzierbar und signiert.
- `factory-api update` lehnt ein manipuliertes Paket oder eine falsche Signatur ab (Test).
- Wird das neue Programm nicht gesund (`/healthz`), wird automatisch die vorherige Version wieder aktiv (Test mit absichtlich kaputtem Paket).
- **CI** (neuer Workflow `factory-release.yml`):
  - `main` überschreibt das Vorab-Release `factory-edge`, ein Tag erzeugt `factory-vX.Y.Z`.
  - Signatur mit demselben ed25519-Schlüssel wie die CMS-Pakete. Der öffentliche Schlüssel ist ins Programm eingebaut.
  - CMS-Releases und Factory-Releases bleiben getrennt (eigene Tag-Präfixe). Der Release-Katalog der Factory ignoriert `factory-*`.
- **`factory-api update --channel edge|stable`:**
  1. lädt das Paket von GitHub (ohne Token, öffentliche Releases) und prüft Signatur und SHA-256,
  2. legt es unter `releases/<zeit>/` ab und stellt `current` um,
  3. startet den eigenen systemd-Dienst neu und wartet auf den Health-Check,
  4. behält 3 Versionen und schaltet bei Fehler zurück.

  Gleiche Version wie installiert → nichts tun. Die Muster aus `internal/deploy/ssh.go` (Release-Ordner, Rollback) wiederverwenden.
- **Test** aktualisiert sich automatisch über einen `systemd --user`-Timer alle 15 Minuten (Kanal `edge`). **Produktiv** nur per Befehl (Kanal `stable`). Vorlagen für Unit und Timer liegen unter `deploy/factory/`.
- Keine Server-Zugangsdaten bei GitHub. Der Server holt die Pakete, GitHub liefert nur aus.
- **Changelog „Neuigkeiten“** (Wunsch 11.12.2026): `CHANGELOG.md` im Repo-Wurzelordner wird ins Programm eingebettet und unter „Neuigkeiten“ in der Factory angezeigt (Link in der Kopfzeile, Bausteine aus D.2, mobil lesbar).
  - Eigener kleiner Leser für genau dieses Format: Überschriften `## [Version] – Datum`, Gruppen `### Neu/Geändert/Behoben/Sicherheit`, Aufzählungen, Bereich `[CMS]`/`[Shop]`/`[Factory]`/`[Betrieb]` als Badge. Kein Markdown-Parser, keine Abhängigkeit; Ausgabe über `html/template` (escaped).
  - **Testsystem** zeigt zusätzlich den Abschnitt „Unveröffentlicht“, **Produktivsystem** nur veröffentlichte Releases. Filter nach Bereich.
  - **CI-Prüfung:** Ein Tag `vX.Y.Z` oder `factory-vX.Y.Z` schlägt fehl, wenn `CHANGELOG.md` keinen Abschnitt mit genau dieser Version enthält; der Abschnitt wird als Text des GitHub-Releases übernommen.
  - *Abnahme zusätzlich:* Leser-Test mit der echten `CHANGELOG.md`; Test- und Produktiv-Ansicht unterscheiden sich nur im Abschnitt „Unveröffentlicht“; Tag ohne Changelog-Abschnitt lässt `release.yml` fehlschlagen.

## Session L.1 – Lotse im CMS I: Grundlage, Kontexthilfe, Hilfe-Center

**Abnahme:** Jede registrierte Admin-Route hat einen Hilfe-Artikel (Test zählt die Routen gegen die Artikel, fehlend = Fehler). Der „?“-Button öffnet die Hilfe zur aktuellen Seite ohne Seitenwechsel (htmx) und funktioniert ohne JavaScript als Link ins Hilfe-Center. Die Suche findet Artikel auch mit Umlauten bzw. ae/oe/ue. Nicht gebaute Module bringen keine Hilfe ins Binary (Isolationstest). Admin-CSP unverändert.
- **Name:** „Lotse“ (Kopfzeile: Button „?“ mit Beschriftung „Hilfe“, Hilfe-Center „Lotse – Hilfe & Anleitungen“).
- **Kern-Schnittstelle `HelpSource`:** Module liefern Artikel und Touren per `embed` aus `internal/modules/<id>/help/`, der Kern liefert seine eigenen (Übersicht, Anmeldung/2FA, Einstellungen, Rechtliches). Kein Modul kennt die Hilfe eines anderen.
- **Artikel-Format:** HTML-Fragment mit Kopfzeilen (ID, Titel, Routen-Muster, Stichwörter, Mindestrolle). Kein Markdown-Parser, keine Abhängigkeit. Ein Test schickt jeden Artikel durch den Sanitizer aus 3.1 (nur erlaubte Tags, keine externen Adressen).
- **Oberfläche (Bausteine aus D.1):** Hilfe-Seitenleiste rechts, mobil als Vollbild-Dialog mit Schließen-Button und Escape. Hilfe-Center `/admin/hilfe` mit Kategorien je Modul, Suche serverseitig über Titel, Stichwörter und Text, Artikel nach Rolle gefiltert (ein Autor sieht keine Admin-Themen).
- **Feldhilfe:** neuer Baustein „Hinweis zum Feld“ (`aria-describedby`, längere Erklärung aufklappbar per `<details>`). Pflicht für erklärungsbedürftige Felder: Kurzantwort, Alt-Text, SEO-Felder, UID, Firmenbuchnummer, AStG, Kleinunternehmer, OSS, Steuerklasse, Lieferzeit, Widerrufsausschluss, Garantie, Download-Zustimmung.
- **Inhalte:** alle bestehenden Admin-Seiten (Kern, Content, Media, SEO, Users, Design, Themes, Shop). Kurze Sätze, Anrede wie im übrigen Admin, jede Anleitung als nummerierte Schritte, bei Rechts- und Steuerthemen der Hinweis aus R-SYS-3.

## Session L.2 – Lotse im CMS II: Touren und Erste Schritte

**Abnahme:** Die Willkommens-Tour startet beim ersten Login eines Benutzers einmal, ist überspringbar und im Hilfe-Center jederzeit neu startbar. Touren sind vollständig tastaturbedienbar (Tab, Pfeile, Escape), halten den Fokus im Hinweis, sagen Schritte per `aria-live` an und funktionieren bei 360 px. Test: jedes Tour-Ziel (`data-lotse="…"`) kommt im gerenderten Template vor (fehlendes Ziel = Fehler). Fortschritt je Benutzer in der DB, CGI-tauglich.
- **Tour-Skript:** eigenes eingebettetes JavaScript (ca. 200 Zeilen, keine Bibliothek, keine Inline-Skripte). Ziele über stabile `data-lotse`-Attribute statt CSS-Klassen. Ein Schritt erklärt ein Element, optional mit „Probieren Sie es aus“ (wartet auf den Klick). Ohne JavaScript erscheint die Tour als Artikel mit nummerierten Schritten.
- **Touren:**
  - Willkommen: Navigation, Übersicht, „Zu erledigen“, Hilfe
  - erste Seite anlegen und veröffentlichen
  - Editor-Blöcke und Kurzantwort
  - Medien und Alt-Text
  - Logo und Farben
  - SEO-Felder
  - **Shop einrichten:** folgt der Bereitschaftsprüfung aus 5.1 Punkt für Punkt
  - Bestellung bearbeiten
  - Benutzer anlegen und 2FA
- **„Erste Schritte“ auf der Übersicht:** Liste aus dem echten Zustand (Logo gesetzt, Betreiberangaben vollständig, erste Seite veröffentlicht, 2FA aktiv, mit Shop: Bereitschaft grün). Sie verschwindet, wenn alles erledigt ist oder der Benutzer sie ausblendet.
- **Leere Zustände** (keine Seiten, Medien, Produkte, Bestellungen): Erklärung, Haupt-Button und Link zur passenden Tour.
- Migration `core_help_progress` (Benutzer, Tour, Status, Zeitstempel); die Daten erscheinen im Auskunfts-Export aus 5.9.

## Session L.3 – Lotse in der Factory

**Abnahme:**
- Beim ersten Besuch erscheint eine Tour durch Zusammenstellen → Ausliefern → Installieren. Der Fortschritt steht im `localStorage` mit `try/catch`; ohne Speicher erscheint sie einfach erneut.
- Jedes Modul, jede Auslieferungsart und jedes Eingabefeld hat Kontexthilfe.
- `node --test` prüft zwei Dinge: jede Modul-ID aus `modules.json` hat einen Hilfetext, und jedes Tour-Ziel existiert.
- Keine externen Anfragen. Bedienbar bei 360 px und per Tastatur.
- **Hilfetexte** in `factory-ui/src/help/` (JSON, nach Modul-ID bzw. Feld), dargestellt mit den Bausteinen aus D.2. Gleiches Tour-Prinzip wie L.2 (`data-lotse`), als React-Komponente ohne neue Abhängigkeit.
- **Entscheidungshilfe „Wo soll mein CMS laufen?“:** wenige Fragen (eigener Server? Webspace mit CGI? nur ausprobieren?) → Empfehlung SSH, FTPS oder Download, verknüpft mit dem Hoster-Check.
- **Glossar:** SSH, SFTP/FTPS, Fingerprint und Schlüsseltypen, CGI, Port, Proxy, Let's Encrypt, Einrichtungs-Code, Paket/Kombination, Build bei Bedarf.
- **Fehlerhilfe:** bekannte Deploy-Fehler mit konkreter Abhilfe. Dazu gehören die Erfahrungen aus 2.3 (falsche Plattform, Fingerprint passt nicht – ECDSA statt ED25519, `systemctl --user` ohne `libpam-systemd`, Plesk-Proxy, alte DNS-/IPv6-Einträge) und Verbindung abgelehnt bzw. keine Schreibrechte. Der Fehlercode der factory-api wählt den passenden Hilfetext.
- Links auf die Kunden-Doku (`docs/kunden/`) statt doppelter Texte.

## Session F.3 – Einrichtung auf dem VPS (gemeinsam, am Server)

**Abnahme:**
- https://test-factory.styrixa.at und https://factory.styrixa.at sind mit gültigem Zertifikat erreichbar, ohne Anmeldung nur die Login-Seite.
- Die Anmeldung mit 2FA funktioniert. Das Testsystem zeigt das Banner und bietet keine neuen Builds an.
- Aus der Produktiv-Factory gelingt ein Update des CMS auf styrixa.at.
- Der Timer im Testsystem holt einen neuen `main`-Stand ohne Eingriff.

Der Nutzer führt die Befehle selbst aus. Zugangsdaten und Passwörter gibt nur er ein, nie im Chat.
- **Plesk:** zwei Abonnements mit eigenem Systembenutzer (`test-factory.styrixa.at`, `factory.styrixa.at`).
  - DNS: nur A-Record auf die VPS-IP, **kein AAAA** (Erfahrung aus 2.3).
  - Let's Encrypt für beide.
  - nginx-Proxy auf `127.0.0.1:8091` (Test) bzw. `127.0.0.1:8090` (Produktiv), mit `proxy_set_header X-Forwarded-For/-Proto`.
- **Je Benutzer:**
  - `loginctl enable-linger`, Ordner `~/factory/{releases,data,cache}`
  - Umgebungsdatei `~/factory/factory.env` (0600), **nur Produktiv** mit `STYRIXA_BUILD_TOKEN` (fein abgestuft, `actions:write`)
  - systemd-Unit; Test zusätzlich mit Timer
- Erste Installation per `factory-api update`, danach `factory-api admin create` für beide Systeme (getrennte Passwörter, getrennte 2FA-Einträge).
- Betriebs-Doku `docs/betrieb/FACTORY-SERVER.md`: Aufbau, Update Test/Produktiv, Rollback von Hand, Admin-Passwort zurücksetzen, Token erneuern, Logs ansehen.

## Session E.2 – Formulare I: Kern und öffentliche Ausgabe

**Abnahme:** Formular anlegen, als Block auf einer Seite einbinden, absenden → Einsendung gespeichert, Mail an Betreiber nach der Antwort; Spam-Tests (verstecktes Feld, zu schnell, Rate-Limit) tabellengetrieben; funktioniert im CGI-Modus.
- Migration im Kern: `core_forms` (Name, Felder als geprüftes JSON, Empfänger, Bestätigungstext, Löschfrist), `core_form_submissions` (Formular, Daten-JSON, Zeitstempel, Status).
- Feldtypen v1: Text, E-Mail, Telefon, mehrzeilig, Auswahl, Mehrfachauswahl, Checkbox, Datum, Zahl. Pflichtfelder, Längengrenzen, serverseitige Prüfung, Fehlermeldungen mit `aria-describedby`. **Kein Datei-Upload in v1.**
- Pflicht-Checkbox „Datenschutzerklärung gelesen“ mit Link auf die Pflichtseite (5.1), nie vorausgewählt; Zeitstempel wird gespeichert.
- Editor.js-Block „Formular“ (Auswahl eines Formulars), öffentliche Ausgabe über Kern-Template `forms/form.html` (theme-überschreibbar), CSRF, PRG-Muster mit Danke-Meldung.
- Kern-Schnittstelle `FormHandler`: Module registrieren Formular-Arten (z. B. „Veranstaltungs-Anmeldung“), bekommen die geprüfte Einsendung und können ablehnen (z. B. „ausgebucht“).

## Session E.3 – Formulare II: Admin, Export, Löschfristen

**Abnahme:** Formular-Baukasten im Admin (Felder hinzufügen, sortieren ohne Ziehen – Pfeil-Buttons –, Vorschau); Einsendungen Liste/Detail/CSV (UTF-8 mit BOM, Semikolon, de-AT); Löschfrist per Lazy-Job; Einsendungen erscheinen im Auskunfts-Export und werden bei Anonymisierung (5.9) mit erfasst.
- Admin unter `/admin/formulare`; Rollen: Formulare bauen ab `editor`, Einsendungen ansehen ab `editor`, löschen/Export nur `admin`.
- Neue Einsendungen als Badge in der Seitenleiste und Eintrag in „Zu erledigen“.
- Optionale Bestätigungsmail an den Absender (Text aus dem Formular, keine Kopie der Daten außer Zusammenfassung).
- Textbaustein für die Datenschutzerklärung („Kontaktformular“).

## Session E.4 – Mehrsprachigkeit I: Kern und Inhalte 🟣 Opus

**Abnahme:** zweite Sprache aktivieren, Seite übersetzen, `/en/…` liefert die Übersetzung mit `<html lang="en">`; Standardsprache ohne Präfix unverändert (bestehende Adressen bleiben); Sprachumschalter verlinkt nur vorhandene Übersetzungen; ohne aktivierte zweite Sprache ist das Verhalten byte-gleich zu vorher (Test).
- Settings: Standardsprache (`de-AT`), weitere Sprachen aus fester Liste (BCP 47), Reihenfolge.
- Content: Übersetzungsgruppe je Seite (neue Migration, z. B. `content_translations`), eigene Slugs je Sprache, eigener Revisionsverlauf je Übersetzung, Status „fehlt / veraltet (Original nach der Übersetzung geändert)“.
- Routing: Präfix `/{lang}/` für Nicht-Standardsprachen; reservierte Slugs gelten je Sprache.
- Menü je Sprache aus der Hierarchie der Übersetzungen.
- Theme-Daten v1.1 (additiv): `.Lang`, `.Languages`, `.Translations` (Links auf dieselbe Seite in anderen Sprachen); Sprachumschalter zusätzlich im Pflicht-Hook `stx:foot`, damit v1-Themes ihn ohne Änderung zeigen.
- **Feste Gesetzestexte bleiben Konstanten** (Deutsch); siehe offene Frage zum Shop.

## Session E.5 – Mehrsprachigkeit II: SEO, Kerntexte, Admin

**Abnahme:** `hreflang` inkl. `x-default` auf allen übersetzten Seiten, Sitemap mit Alternativen, JSON-LD `inLanguage`; Kern-Rückfall-Templates und Formular-Texte in de/en; Admin-Übersicht „Übersetzungen“ mit Filter fehlt/veraltet.
- Kern-Textkatalog (Go-Map je Sprache, keine Abhängigkeit) für öffentliche Kern-Texte (Formular-Meldungen, Fehlerseiten, Sprachumschalter); Admin bleibt Deutsch.
- SEO-Modul: Meta-Titel und -Beschreibung je Übersetzung; Kurzantwort-Prüfung je Sprache.
- Formulare: Feldbeschriftungen je Sprache.
- Medien: Alt-Text je Sprache (optional, Rückfall auf Standardsprache).

## Session E.6 – Mitgliederbereich (Erweiterung `mod_users`)

**Abnahme:** Seite auf „nur Mitglieder“ stellen → Gast bekommt Login-Seite (Status 403 mit Login-Hinweis, kein 404-Verstecken im Admin), Mitglied sieht sie; geschützte Seiten nicht in Sitemap, Suche, JSON-LD und Gast-Menü, `noindex`; Registrierung über den Formular-Kern mit Freischaltung durch den Admin; ohne `mod_users` gibt es die Option nicht (Isolationstest).
- Sichtbarkeit je Seite: öffentlich / Mitglieder / bestimmte Gruppen (Kern-Schnittstelle `AccessPolicy`, Content fragt sie ab, kein Modulimport).
- Rolle bzw. Gruppen siehe offene Frage; Login unter `/konto` (gemeinsam mit 5.9), Passwort-Reset, optional 2FA.
- Registrierung: Formular-Art „Mitglied werden“, Status „wartet auf Freischaltung“ in „Zu erledigen“, Mail bei Freischaltung; alternativ Einladung per Link (HMAC, ablaufend).
- **Dateien für Mitglieder:** nicht über die öffentliche Medienablage, sondern private Ablage wie die Shop-Downloads (5.2) mit Auslieferung nur nach Login.
- Hinweis im Admin: Mitgliederbereich ersetzt keine Vereinsverwaltung (Beiträge, Mitgliedsnummern) – nicht Teil von v1.

## Session E.7 – Veranstaltungen (`mod_events` I)

**Abnahme:** neues Modul in `modules.json` (keine Pflicht-Abhängigkeit), `mod_events.go` + Isolationstest, Build bei Bedarf (E.1) für eine Kombination mit `mod_events` erfolgreich; Veranstaltung anlegen → öffentliche Liste und Detailseite, JSON-LD `Event`, ICS-Download; mobil ohne waagrechtes Scrollen.
- Migration `events_…`: Titel, Text (Editor.js), Beginn/Ende, ganztägig, Ort oder Online-Link, Bild (Bildwähler), Plätze (leer = unbegrenzt), Anmeldeschluss, Status, Übersetzungen (E.4).
- Öffentlich: `/veranstaltungen`, `/veranstaltungen/{slug}`; Filter kommend/vergangen; Theme-Templates `events/list.html`, `events/event.html` optional (v1.1), sonst Kern-Rückfall.
- ICS-Export je Veranstaltung und als Abo-Feed (`.ics`), eigener ICS-Schreiber (RFC 5545, Standardbibliothek).
- Admin: Liste, Kalenderansicht als Monatsraster (mobil Liste), Duplizieren für Serien.

## Session E.8 – Anmeldungen zu Veranstaltungen (`mod_events` II)

**Abnahme:** gleichzeitige Anmeldungen überbuchen nie (Test mit parallelen Transaktionen); Warteliste rückt bei Storno nach; Bestätigungsmail mit ICS-Anhang; Storno-Link (HMAC, bis Anmeldeschluss); Teilnehmerliste mit CSV; Anmeldedaten in Auskunft/Anonymisierung (5.9).
- Formular-Art „Veranstaltungs-Anmeldung“ über `FormHandler` (E.2), Anzahl Personen, Zusatzfelder je Veranstaltung.
- Platzvergabe in einer Transaktion; Warteliste optional je Veranstaltung.
- Erinnerung vor Beginn (optional, Lazy-Job/Cron).
- **Bezahlte Veranstaltungen:** siehe offene Frage; ohne Entscheidung nur kostenlose Anmeldung.

## Session E.9 – Termine/Buchungen (`mod_events` III)

**Abnahme:** freie Zeitfenster werden aus Öffnungszeiten, Dauer, Puffer und Ausnahmen korrekt berechnet (tabellengetrieben, inkl. Sommerzeit-Wechsel); Doppelbuchung unmöglich; Buchung → Bestätigung (sofort oder nach Freigabe durch den Admin) mit ICS; Storno bis Frist; Erinnerung per Lazy-Job.
- Leistungen (Name, Dauer, Puffer, Vorlaufzeit, maximale Vorausbuchung), Öffnungszeiten je Wochentag, Ausnahmen (Urlaub, Feiertage – Feiertage Österreich als Vorschlag, nicht automatisch).
- Öffentlich: `/termine` – Leistung wählen → Tag → freie Zeit → Formular (Formular-Kern) → Bestätigung; ohne JavaScript bedienbar, htmx nur zur Verbesserung.
- v1 mit **einer Ressource** (eine Person/ein Raum); mehrere Mitarbeiter siehe offene Frage.
- Admin: Tagesliste, Buchungen bestätigen/absagen mit Mitteilung, „Zu erledigen“ für offene Freigaben.

## Session E.10 – Newsletter-Anmeldung mit externem Dienst (`mod_newsletter`)

**Abnahme:** Anmeldung über den Formular-Kern → **Double-Opt-in-Mail vom CMS** → erst nach Bestätigung Übergabe an den Dienst (Test mit Fake-Server per `httptest`); Einwilligung mit Zeitstempel und Text-Version gespeichert; Abmeldung beim Dienst wird per Abgleich (Cron/Lazy-Job) übernommen; API-Schlüssel nie im Log; ohne `mod_newsletter` keine Spur im Binary.
- Neues Modul in `modules.json`; Versanddienst per Adapter-Schnittstelle, v1 mit den Diensten laut offener Frage (Brevo und/oder rapidmail), HTTPS mit Standardbibliothek, Zeitlimits, Wiederholung über Lazy-Job.
- Anmelde-Block für den Editor und Checkbox „Newsletter“ in anderen Formularen (nie vorausgewählt, eigene Einwilligung).
- Kein Versand und keine Kampagnen-Verwaltung im CMS – das macht der Dienst (ADR-016).
- Textbaustein für die Datenschutzerklärung (Auftragsverarbeiter), Hinweis im Admin auf den AV-Vertrag als Betreiberpflicht.

## Session E.11 – Theme-Spezifikation v1.1, Factory, Abnahme

**Abnahme:** Theme-Spezifikation v1.1 dokumentiert und von der Theme-Prüfung (4.6) unterstützt, v1-Themes weiterhin gültig; Skill `styrixa-theme` beschreibt v1.1; Factory zeigt die neuen Funktionen mit verständlichen Texten (Mitgliederbereich als Teil von „Benutzer“, Veranstaltungen & Termine, Newsletter); Smoke-Test um Formular, Sprachwechsel, Veranstaltungs-Anmeldung und Buchung erweitert; `make check` und CI grün.
- Theme-Daten v1.1: `.Lang`, `.Languages`, `.Translations`, `.Event`, `.Events`, Formular-Template; Beispiel-Theme ergänzen.
- Kunden-Doku: je Funktion eine Seite unter `docs/kunden/` (Einrichten, Datenschutz-Hinweise, Betreiberpflichten).
- Release `v0.6.0`.

---

## Abnahme Phase E (alles muss erfüllt sein)

- [x] E.1 Build bei Bedarf, reproduzierbar und signiert, Token sicher (echte GitHub-Läufe am 13.12.2026 geprüft; Reproduzierbarkeit zwischen Runnern und Dispatch per factory-api noch offen, siehe Plan)
- [x] F.1 Factory-Anmeldung mit 2FA, Betriebsarten local/test/prod (Abweichungen siehe Plan)
- [x] F.2 Factory als signiertes Paket, Selbst-Update mit Rollback, Changelog „Neuigkeiten“ (echte GitHub-Läufe und Update am VPS folgen mit F.3, siehe Plan)
- [x] D.3 Deploy-Schlüssel in der Factory erzeugen (13.12.2026 eingeschoben, Details im Plan)
- [x] T.1 Content-Import unter Themes (Abweichungen siehe Plan)
- [x] L.1 Lotse: Kontexthilfe, Hilfe-Center, Feldhinweise, Abdeckungstest (Abweichungen siehe Plan)
- [ ] L.2 Lotse: Touren, Erste Schritte, leere Zustände
- [ ] L.3 Lotse in der Factory: Tour, Entscheidungshilfe, Glossar, Fehlerhilfe
- [ ] F.3 test-factory.styrixa.at und factory.styrixa.at am VPS eingerichtet
- [ ] E.2 Formular-Kern mit Spamschutz, Block im Editor
- [ ] E.3 Formular-Admin, Export, Löschfristen, DSGVO-Anbindung
- [ ] E.4 Mehrsprachigkeit im Kern, bestehende Adressen unverändert
- [ ] E.5 hreflang, Sitemap, Kerntexte, Übersetzungsübersicht
- [ ] E.6 Mitgliederbereich mit Sichtbarkeit, Registrierung, privaten Dateien
- [ ] E.7 Veranstaltungen mit ICS und JSON-LD
- [ ] E.8 Anmeldungen ohne Überbuchung, Warteliste, Storno
- [ ] E.9 Terminbuchung mit korrekter Slot-Berechnung
- [ ] E.10 Newsletter mit Double-Opt-in und externem Dienst
- [ ] E.11 Theme-Spezifikation v1.1, Factory-Texte, Smoke-Test, `v0.6.0`

## Abschluss jeder Session

1. Session in `docs/UMSETZUNGSPLAN.md` abhaken, Abweichungen notieren.
2. Committen (eine Session = ein oder wenige Commits), pushen, CI grün.
3. Nach E.11: in `CLAUDE.md` „Aktuelle Phase“ auf die Datei für Phase K umstellen (`docs/phasen/PHASE-K.md`, existiert ggf. noch nicht – Nutzer informieren).

## Offene Fragen (vor der jeweiligen Session klären, nicht eigenmächtig entscheiden)

- ~~E.1: Vorlagen~~ **Entschieden 09.12.2026:** die drei Schnellstart-Vorlagen aus D.2 plus „Komplett“ (alle optionalen Module), festgehalten in `builds/vorlagen.json`.
- E.3: Standard-Löschfrist für Formular-Einsendungen (Vorschlag: 6 Monate, je Formular änderbar)?
- E.4: Welche Sprachen außer Deutsch in v1 (Vorschlag: Englisch, Italienisch, Slowenisch, Kroatisch, Ungarisch)? **Shop mehrsprachig in v1** (Produkttexte ja, Rechtstexte bleiben deutsch) oder Shop nur Deutsch?
- E.6: Eigene Rolle `member` neben `customer` oder Gruppen-Modell (z. B. „Vorstand“, „Mitglieder“)?
- E.8/E.9: Bezahlte Veranstaltungen und Termine über den Shop (nur mit `mod_shop`, als Dienstleistung mit Widerrufsregeln) in v1 oder später?
- E.9: Mehrere Mitarbeiter/Räume mit eigenen Kalendern in v1 oder später?
- E.10: Welche Newsletter-Dienste anbinden – Brevo, rapidmail oder beide? (Beide mit Sitz/Datenhaltung in der EU; vor der Session aktuelle API-Doku prüfen.)
- ~~T.1: Theme-Ordner oder eigenes Paket, Veröffentlichen, Größe~~ **Entschieden 13.12.2026:** eigenes Content-ZIP (Themes bleiben Layout), immer Entwurf, 50 MB, vorgezogen nach E.1. Produkte im Paket: später. **Ort (13.12.2026):** Admin-Seite *Themes → Content-Import*, nur mit `mod_themes`.
