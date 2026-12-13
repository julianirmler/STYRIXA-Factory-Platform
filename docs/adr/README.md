# Architekturentscheidungen (ADRs)

Leitlinie für alle Entscheidungen: **die günstigste Lösung, die das Risiko vollständig beseitigt** – wenig Code, keine Server-Kosten, keine neuen Abhängigkeiten ohne Not.

| ADR | Thema | Status |
|---|---|---|
| 001 | Bilder ohne CGO | ✅ entschieden |
| 002 | Admin-Oberfläche | ✅ entschieden |
| 003 | Block-Editor | ✅ entschieden |
| 004 | Builds: vorgebaut statt Build-Server | ✅ umgesetzt (`release.yml`); ab Phase E teilweise ersetzt durch ADR-015 |
| 005 | Hintergrundaufgaben | ✅ entschieden |
| 006 | Updates der Kunden-CMS | ✅ entschieden |
| 007 | Zahlungen und Rechtliches im Shop | ✅ entschieden (ergänzt 25.11.2026: AT/EU, Produktarten, Widerrufsbutton, Labels), Stripe umgesetzt |
| 008 | Shared-Hoster ohne CGI | ✅ entschieden, umgesetzt (Hoster-Check); ergänzt durch ADR-012 |
| 009 | Nur reine Go-Abhängigkeiten | ✅ entschieden, umgesetzt (`make cgo`, CI) |
| 010 | Tests | ✅ entschieden |
| 011 | Factory-Konten und Abrechnung | ⚠️ Geschäftsmodell offen (einzige offene Entscheidung) |
| 012 | PHP-Brücke für Webspaces ohne CGI (z. B. easyname) | ✅ entschieden 26.11.2026, Umsetzung Session 2.4 – vorbehaltlich Hoster-Probe |
| 015 | Builds bei Bedarf statt aller Kombinationen | ✅ entschieden 08.12.2026, umgesetzt in E.1 (09.12.2026) |
| 016 | Erweiterungen ohne Code-Plugins | ✅ entschieden 08.12.2026, Umsetzung Phase E |
| 017 | Factory online: Test- und Produktivsystem | ✅ entschieden 11.12.2026, Umsetzung F.1–F.3 |

---

## 001 – Bilder ohne CGO

**Entscheidung:** Bilder werden **im Browser** beim Upload verkleinert und umgewandelt (Canvas `toBlob`), der Server speichert nur Dateien. Kein AVIF, keine serverseitige Bildverarbeitung, keine Bibliothek.

- Drei Breiten: 480, 960, 1920 px (größere Originale werden nicht gespeichert).
- Format: WebP (Qualität 0,82). Browser, die Canvas-WebP nicht erzeugen können (Safari), liefern stattdessen PNG – das wird erkannt (`blob.type`), dann wird JPEG (0,85) erzeugt, das alle Browser können.
- `<picture>`/`srcset` im Template, `loading="lazy"`, Breite/Höhe gesetzt (kein Layout-Springen).

**Warum:** Null Abhängigkeiten, ca. 100 Zeilen JS, funktioniert im CGI-Modus ohne CPU-Last am Webspace. AVIF bringt gegenüber WebP wenig und ist ohne CGO bzw. in Safari nicht sinnvoll erzeugbar.
**Folgen:** Redakteure mit Safari bekommen JPEG statt WebP (immer noch verkleinert). Prototyp-Session 0.3 entfällt.

## 002 – Admin-Oberfläche

**Entscheidung:** Server-gerendert mit Go `html/template` + **htmx** (eine vendorte JS-Datei, Lizenz 0BSD). Kein React, kein Node-Build im CMS.

- Jedes Modul bettet seine Templates und ggf. JS per `embed` im eigenen Paket ein → Build-Tag-Isolierung gilt automatisch auch fürs Frontend.
- Gemeinsames CSS: eine handgeschriebene, kleine Datei im Kern (CSS-Variablen aus dem Design-Modul, falls aktiv).
- `factory-ui` bleibt React (existiert bereits, ist kein Teil des Kunden-Binarys).

**Warum:** Spart die komplette Frontend-Build-Pipeline pro Modul (größter versteckter Zeitfresser), funktioniert ohne JS-Framework im CGI-Modus, kleineres Binary.

## 003 – Block-Editor

**Entscheidung:** **Editor.js** (Apache-2.0, vendort, kein Build-Schritt) statt eigenem Drag-and-Drop-Editor. Speichert Blöcke bereits als JSON – passt 1:1 zum Datenmodell. Gerendert wird serverseitig in Go.

- Grundblöcke: Absatz, Überschrift, Liste, Bild (Upload über ADR-001), Zitat, Trenner, Raw-HTML, plus eigene einfache Blöcke: FAQ, Answer-First, CTA.
- „HTML Studio“ = Raw-HTML-Block + seitenweiter HTML-Modus als `<textarea>` mit Monospace. Kein CodeMirror (später optional).
- Auto-Save: alle 5 s per htmx/fetch als Entwurf, Revisionen in der DB.

**Warum:** Ein eigener Editor ist der größte Zeitfresser des Projekts; Editor.js liefert Drag-and-Drop, Tastatursteuerung und Block-Toolbar fertig.

## 004 – Builds: vorgebaut statt Build-Server

**Entscheidung:** Bei jedem Release baut GitHub Actions **alle gültigen Modul-Kombinationen** für alle Plattformen (derzeit 36 × 4 = 144 Pakete), signiert `SHA256SUMS` mit ed25519 und hängt alles an das GitHub-Release. Die Factory wählt nur das passende Paket aus.

- Quelle der Wahrheit für Module und Abhängigkeiten: `cms-template/modules.json` → `tools/matrix`.
- Kein Build-Worker, keine Sandbox, keine Warteschlange, kein Build-Cache, keine Build-Server-Kosten. „Build“ dauert für den Kunden < 1 s.
- Schwelle zum Umdenken: Jedes neue unabhängige optionale Modul verdoppelt die Pakete. Ab ca. 300 Kombinationen pro Plattform auf Build-on-Demand umstellen (der Code aus `release.yml` ist dafür die Basis).
- **Nachtrag 08.12.2026:** Mit `mod_ai`, `mod_events` und `mod_newsletter` wären es ca. 288 Kombinationen (> 1.100 Pakete) – ersetzt durch **ADR-015**.

**Warum:** Eliminiert Phase-2-Sessions 2.1/2.2 fast vollständig und jede Sicherheitsfrage rund um Code-Ausführung auf dem Server.

## 005 – Hintergrundaufgaben

**Entscheidung:** Keine Daemons. Lazy-Jobs bei Anfragen (z. B. Sitemap neu erzeugen, wenn älter als X und sich Inhalte geändert haben) + optionaler Cron-Endpunkt `/cron`. CGI-tauglich.

**Ergänzung (Session 1.6, Nutzerentscheidung):** Der Cron-Token kommt **nur im Header** `X-Styrixa-Cron-Token` (`curl -fsS -H 'X-Styrixa-Cron-Token: …' https://…/cron`), nie in der URL – sonst landet er in den Access-Logs von Hoster und Proxy. In den Settings steht nur sein SHA-256 (`core.cron.token_sha256`); ohne Token ist `/cron` 404.

**Ergänzung (Abnahme 5.10, 12.12.2026, Nutzerentscheidung):** Im **Server-Modus** bekommt die Arbeit nach einer Antwort 30 s (`core.ServerAfterBudget`), weil eine Bestellbestätigung mit PDF beim Hochladen zum Mailserver mehr als 2,5 s braucht; die Verbindung wird dann mit `Connection: close` beendet. Im **CGI-Modus** bleibt es bei 2,5 s (Apache beendet den Prozess). Dort ist der Cron-Aufruf für Shops faktisch nötig: Der Schlüssel wird im Admin unter „Website“ erzeugt, und der Shop meldet unter „Zu erledigen“, wenn Mails am Zeitlimit scheitern.

## 006 – Updates der Kunden-CMS

**Entscheidung:** Das CMS liest das Manifest des neuesten GitHub-Releases, zeigt im Admin „Update verfügbar“ und tauscht sich per Klick selbst aus: Paket für die eigene Modul-Kombination laden → Signatur prüfen (öffentlicher Schlüssel im Binary) → Binary ersetzen. Server-Modus: neues Binary daneben, umbenennen, Neustart über systemd. CGI-Modus: Datei ersetzen, fertig.

**Warum:** Kein Update-Server nötig; nutzt die vorgebauten Releases aus ADR-004.

## 007 – Zahlungen und Rechtliches im Shop

**Entscheidung:**
- **Nur Stripe Checkout.** Karten, EPS, Klarna, Apple/Google Pay **und PayPal** laufen darüber (PayPal ist bei Stripe für Unternehmen in AT/DE/CH verfügbar, Freischaltung im Stripe-Dashboard). Keine eigene PayPal-Integration.
- Kartendaten berühren nie den Server (gehostete Bezahlseite) → minimaler PCI-Aufwand für Kunden.
- Vorkasse bleibt als zweite Zahlart (null Code beim Anbieter).
- **Rechtstexte** (AGB, Widerrufsbelehrung, Datenschutz, Impressum, Versand & Zahlung, ggf. Barrierefreiheit) sind normale Seiten im Content-Modul mit Versionierung. **Widerrufsbelehrung und Muster-Widerrufsformular** werden aus dem gesetzlichen Muster (FAGG Anhang I) **vorbefüllt**; AGB und Datenschutz liefert der Betreiber. Das Impressum wird aus den Betreiberangaben erzeugt.
- **Rahmen (ergänzt 25.11.2026):** Verkauf an Verbraucher in **Österreich und der EU**; Produktarten **Waren, Downloads und Dienstleistungen**; **altersbeschränkte Waren** (16+/18+) möglich. Anforderungen mit Quellen: `docs/shop/RECHTSRAHMEN-AT.md`.
- **Shop-Bereitschaftsprüfung:** Der Checkout bleibt gesperrt, bis alle Pflichtangaben und -seiten vorhanden sind – das CMS macht einen unvollständigen Shop technisch unmöglich, statt nur zu warnen.
- **Widerrufsbutton (§ 13a FAGG)** und **EU-Gewährleistungs-/Garantielabel** sind Pflicht-Bestandteile, keine Theme-Optionen: Themes müssen den Hook ausgeben.
- **EU-Steuern:** bei aktivem OSS Steuersatz des Lieferlands; **einheitliche Bruttopreise** in allen Ländern (die USt wird je Zielland herausgerechnet) – einfachste Preisdarstellung, kein Preis-Umrechnen nach Adresseingabe. Kleinunternehmerregelung als Schalter.
- Steuersätze und 30-Tage-Tiefstpreis: konfigurierbar bzw. automatisch aus dem Preisverlauf (vorhanden).
- Rechnung: festes Layout mit den Pflichtangaben einer Rechnung nach UStG. PDF-Erzeugung mit einem **eigenen minimalen PDF-Schreiber** (ca. 150 Zeilen, Standardschrift Helvetica mit WinAnsi-Kodierung – deckt ä ö ü ß € ab). Grund: Die verbreiteten Go-Bibliotheken der fpdf-Linie sind archiviert; eine Rechnung braucht nur Text und eine Tabelle.
- Im Admin ein deutlicher Hinweis: Steuer- und Rechtswerte sind vom Betreiber zu prüfen; STYRIXA leistet keine Rechts- oder Steuerberatung.

**Warum:** Eine Zahlungsintegration statt drei, keine Rechtstext-Engine. Das rechtliche Restrisiko liegt – wie bei jedem Shop-System – beim Betreiber und wird klar kommuniziert.

## 008 – Shared-Hoster ohne CGI

**Entscheidung (umgesetzt):** Das FTP-Deployment macht **zuerst einen Hoster-Check** in einem Prüfordner (`_styrixa-check-…`): CGI direkt, dann über mod_rewrite. Erst wenn beides funktioniert, wird die Website angefasst. Bei Fehlschlag bleibt der Webspace unverändert, der Kunde erhält eine konkrete Diagnose („kein CGI“ bzw. „mod_rewrite fehlt“) und die Empfehlung SSH. Das geprüfte Programm wird übernommen, kein zweiter Upload.

**Warum:** Ersetzt die manuell gepflegte Hoster-Kompatibilitätsliste durch eine automatische Prüfung bei jedem Kunden.

**Ergänzung 26.11.2026:** Fehlt CGI, prüft der Hoster-Check als Nächstes die PHP-Brücke (ADR-012) und wählt sie automatisch. Erst wenn auch sie nicht geht, kommt die Diagnose mit Empfehlung SSH/vServer.

## 009 – Nur reine Go-Abhängigkeiten

**Entscheidung (umgesetzt):** `scripts/check-cgo.sh` (`make cgo`) bricht ab, sobald eine Nicht-Standard-Abhängigkeit C-Code enthält; die CI baut zusätzlich alle Kombinationen mit `CGO_ENABLED=0` für alle Plattformen und prüft, dass Kombinationen mit fehlender Abhängigkeit scheitern. Neue Abhängigkeiten nur mit Eintrag hier.

Erlaubte Abhängigkeiten: `modernc.org/sqlite`, `golang.org/x/crypto`. Sonst nur Standardbibliothek. Vendort (JS, ohne Build-Schritt): htmx, Editor.js.

## 010 – Tests

**Entscheidung:** Go-Handler-Tests (`httptest`) für alle Abläufe + Integrationstests gegen echte Protokolle (FTP/SSH/SQLite) + **ein** Smoke-Test, der ein gebautes Binary startet, `/install` durchläuft und eine Seite speichert. Keine Playwright-Suite (Browser-Tests sind teuer in Pflege und CI-Zeit).

## 011 – Factory-Konten und Abrechnung

**Entscheidung:** Login per **Magic-Link** (E-Mail mit Einmal-Link, keine Passwörter, kein Passwort-Reset). Abrechnung über **Stripe Checkout** – der Code aus dem Shop wird wiederverwendet.

**Offen (deine Entscheidung):** Geschäftsmodell – kostenlos für STYRIXA-Kunden, Einmalpreis pro CMS oder Abo (inkl. Updates). Günstigste Variante zum Start: **nur für STYRIXA-Kunden, Freischaltung von Hand** – dann entfällt Session 6.4 vorerst ganz.

## 012 – PHP-Brücke für Webspaces ohne CGI (z. B. easyname)

**Status:** zurückgestellt (26.11.2026). Die Hoster-Probe zeigt, dass easyname-Webhosting keine eigenen Binaries ausführt (vermutlich `noexec`); die Brücke wäre dort wirkungslos. Entscheidung bleibt gültig für Hoster, die PHP, aber kein CGI anbieten und Binaries ausführen lassen.

**Anlass:** Test 26.11.2026 auf easyname-Webhosting: `.htaccess` mit `Options +ExecCGI` liefert HTTP 500 – der Tarif führt kein CGI aus. Viele österreichische Shared-Hoster bieten nur PHP.

**Entscheidung:** Ist CGI nicht verfügbar, wird das CMS über eine **PHP-Brücke** betrieben: eine kleine `index.php` (ca. 80 Zeilen, keine Anwendungslogik) startet das unveränderte Go-Binary pro Anfrage per `proc_open` und spricht mit ihm genau das CGI-Protokoll, das das CMS schon kann (`GATEWAY_INTERFACE`).

- Die Brücke startet **nur das eine, beim Deploy festgelegte Binary** (absoluter Pfad, `proc_open` mit Array → keine Shell, keine Eingaben im Befehl). Anfrage-Kopfzeilen werden als `HTTP_*` übergeben, der Body per stdin, die Antwort (Status, Header, Body) zurückgegeben.
- Binary und Datenordner liegen **außerhalb des Document-Roots**, wenn der FTP-Zugang das erlaubt; sonst im per `.htaccess` gesperrten `styrixa-data/`.
- `.htaccess` leitet alle Anfragen, die keine Datei sind, an `index.php` (mod_rewrite, sonst `FallbackResource`).
- Der Hoster-Check wählt automatisch: **CGI → PHP-Brücke → Diagnose**. Die Brücke wird wie CGI vorher im Prüfordner getestet; die Website bleibt bis dahin unberührt.
- Alle Regeln aus CLAUDE.md Nr. 4 (CGI-tauglich) gelten unverändert; es entsteht **kein PHP-Code mit Logik**, keine zweite Codebasis.

**Voraussetzung (vor der Umsetzung prüfen):** `tools/hoster-probe/styrixa-probe.php` meldet auf dem Webspace `proc_open: ja`, `exec_own_binary: ja` und SQLite-WAL nicht `NEIN`. Schlägt die Probe fehl, ist dieser Tarif nicht geeignet → **easyname vServer** (SSH-Deployment, schon fertig) oder ein Webspace mit CGI.

**Warum:** Günstigste Lösung, die die verbreitetsten PHP-Webspaces abdeckt, ohne das CMS in PHP neu zu schreiben. Kosten: ein Prozessstart pro Anfrage über PHP (vergleichbar mit CGI).

## 013 – Externe Analyse (Google Analytics) nur mit Einwilligung

**Anlass:** 27.11.2026 – Wunsch, Google Analytics 4 und die Google Search Console einzubinden. Das CMS ist bisher bewusst cookiefrei (3.4) und braucht keinen Banner.

**Entscheidung:**
- **Search Console** über den Bestätigungs-Meta-Tag im SEO-Modul (4.2). Kein Skript, keine Cookies → keine Einwilligung nötig.
- **Google Analytics 4** als **optionale** Funktion des SEO-Moduls (4.7), **standardmäßig aus**. Ist eine Mess-ID hinterlegt, gilt: Laden erst nach ausdrücklicher Einwilligung (Opt-in, § 165 TKG 2021 / Art. 6 Abs. 1 lit. a DSGVO), gleichwertiges „Ablehnen“, Widerruf jederzeit über „Cookie-Einstellungen“. Vor der Einwilligung keine Verbindung zu Google.
- Eigenes Einwilligungsbanner im CMS (Vanilla JS im Modul, kein externes Consent-Tool, keine neue Abhängigkeit). Google-Skripte werden zur Laufzeit von Google geladen, nicht vendort; das ist die einzige zugelassene externe Skriptquelle und nur nach Einwilligung.
- Betreiber-Hinweis im Admin: Mit aktivem GA ist die Website nicht mehr bannerfrei; Datenschutzerklärung ergänzen (Textbaustein), Auftragsverarbeitung mit Google in den GA-Einstellungen bestätigen.

**Warum:** Kunden fragen Google Analytics nach; die rechtssichere Variante in Österreich ist nur Opt-in. Standard „aus“ hält das Versprechen „ohne Cookie-Banner“ für alle, die es nicht brauchen.

## 014 – KI-Modul als Claude-Connector (`mod_ai`)

**Anlass:** 03.12.2026 – Wunsch, jede Seite mit KI zu bearbeiten und Prozesse zu unterstützen; nur in CMS-Paketen, bei denen die Funktion in der Factory gewählt wurde.

**Entscheidung:**
- **Eigenes optionales Modul `mod_ai`** (Build-Tag), in der Factory als „KI-Assistent“ (Erweiterung) wählbar, in keiner Vorlage vorausgewählt. Ohne Auswahl kein KI-Code im Binary.
- **Erste Version = Claude-Connector:** Das CMS ist ein Remote-MCP-Server (Streamable HTTP, JSON-RPC mit der Standardbibliothek). Bearbeitet wird aus Claude heraus; dem CMS entstehen keine KI-Kosten, es gibt keine neue Abhängigkeit.
- **Anmeldung per OAuth 2.1** (Authorization Code + PKCE, dynamische Client-Registrierung), weil Claude für authentifizierte Connectors keinen reinen Maschinen-Zugang unterstützt; der Benutzer meldet sich mit CMS-Konto und 2FA an und stimmt zu. Zugriff immer mit den Rechten dieses Benutzers, Tokens nur als Hash, widerrufbar.
- **Leitplanken:** standardmäßig nur Entwürfe; Veröffentlichen nur per eigener Freigabe; Pflichtseiten, Steuer-/Rechtswerte, Kundendaten und Raw-HTML sind für die KI gesperrt; jede Änderung ist eine Revision mit Herkunft und steht im Aktivitätsprotokoll.
- **Datenschutz:** Seiteninhalte werden an Anthropic übermittelt → Textbaustein für die Datenschutzerklärung; Kundendaten verlassen das CMS nie über den Connector.
- **Offen (vor K.1 bzw. K.4 klären):** ob die Freigabe „veröffentlichen“ überhaupt angeboten wird; ob zusätzlich ein Editor-Button über die Claude-API (Schlüssel des Betreibers) kommt (K.4).

**Warum:** Günstigste Lösung, die „jede Seite mit KI bearbeiten“ vollständig löst, ohne SDK und ohne laufende Kosten im CMS; die Build-Tag-Architektur hält das Modul aus allen anderen Paketen heraus.

## 015 – Builds bei Bedarf statt aller Kombinationen

**Anlass:** 08.12.2026 – neue optionale Module (KI, Veranstaltungen/Termine, Newsletter) würden die vorgebauten Pakete auf über 1.000 pro Release treiben.

**Entscheidung:**
- `release.yml` baut nur noch die **Vorlagen-Kombinationen** und jede Kombination, die schon einmal bestellt wurde (`builds/bestellt.json`). Alle anderen gültigen Kombinationen baut ein eigener Workflow **bei der ersten Bestellung** in GitHub Actions – nicht die Factory selbst. Danach liegt das Paket am Release und ist sofort verfügbar.
- Builds sind reproduzierbar (`-trimpath`, `-buildvcs=false`, leere Build-ID) und werden mit demselben ed25519-Schlüssel signiert; die Prüfung im CMS und im Selbst-Update (ADR-006) bleibt unverändert.
- Die factory-api startet den Workflow über die GitHub-API mit einem fein abgestuften Token (nur `actions:write` auf dieses Repo), das ausschließlich aus einer Umgebungsvariable kommt und nie geloggt wird. Gültigkeit der Kombination wird vor dem Start gegen `modules.json` geprüft.
- Wartezeit für den Kunden bei einer neuen Kombination: einige Minuten, mit Fortschrittsanzeige.

**Warum:** Günstigste Lösung, die die Zahl der Pakete begrenzt, ohne Build-Server und ohne Code-Ausführung auf Factory-Seite; die Sicherheitsargumente von ADR-004 (keine Builds auf eigener Infrastruktur, signierte Pakete) bleiben erhalten.

**Umsetzung (E.1, 09.12.2026):**
- Vorlagen = die drei Schnellstart-Vorlagen der Factory plus „Komplett“ (alle optionalen Module), festgehalten in `builds/vorlagen.json` (ein UI-Test prüft die Übereinstimmung).
- Prüfung einer Auswahl in CI mit demselben Code wie die Matrix (`tools/matrix -check`); Release-Liste über `tools/matrix -lists`.
- Reproduzierbar: `-trimpath -buildvcs=false -ldflags "-s -w -buildid= …"`, deterministisches tar.gz (`tools/pack`, ohne Zeitstempel/Benutzer), dieselbe Go-Version wie das Release (Release-Asset `GOVERSION`); `make repro` baut lokal zweimal und vergleicht die SHA-256.
- Nachgebaute Kombinationen bekommen eine **eigene** signierte Prüfsummendatei `SHA256SUMS-<key>` (+ `.sig`) statt die Release-`SHA256SUMS` zu ändern – kein Wettlauf paralleler Builds. Die factory-api übernimmt daraus nur Pakete `styrixa_<key>_*`; Widersprüche zur Release-`SHA256SUMS` verwerfen die Datei. **Das Selbst-Update (6.3) muss diese Dateien ebenso prüfen**, falls ein Paket nur so vorliegt.
- Keine doppelten Läufe: In-Memory-Sperre je Release + Kombination, Suche nach laufenden Läufen über den `run-name` (übersteht Neustarts der factory-api) und `concurrency` im Workflow; nach Fehlschlag neuer Versuch frühestens nach 10 Min.
- Token: Umgebungsvariable `STYRIXA_BUILD_TOKEN`, nur im `Authorization`-Header, Fehlertexte nur mit Status-Code; Test mit einem GitHub-Double, das das Token in Fehlerantworten zurückspiegelt.

## 016 – Erweiterungen ohne Code-Plugins

**Anlass:** 08.12.2026 – Wunsch nach Plugins für Mitgliederbereich, Mehrsprachigkeit, Formulare, Termine/Buchungen, Veranstaltungen und Newsletter.

**Entscheidung:**
- **Keine Code-Plugins.** Go-`plugin` braucht CGO und läuft nicht unter Windows (Regel 1); WebAssembly (z. B. wazero) wäre eine neue Abhängigkeit mit dauerhaft stabiler Schnittstelle und im CGI-Modus langsam. Wieder prüfen erst, wenn Kern-Funktionen und Module nachweislich nicht reichen.
- **Kern:** Formulare (Grundlage für alle Eingaben von Besuchern) und Mehrsprachigkeit (betrifft alle Seiten, Menüs, Themes und SEO).
- **Bestehende Module erweitern:** Mitgliederbereich in `mod_users`.
- **Neue Module mit Build-Tag:** `mod_events` (Veranstaltungen, Anmeldungen, Terminbuchung – dieselbe Logik aus Datum, Plätzen und Bestätigung) und `mod_newsletter`.
- **Newsletter über externen Dienst:** Das CMS sammelt Anmeldungen mit Double-Opt-in und übergibt bestätigte Kontakte per HTTPS an einen Versanddienst mit Sitz in der EU; Versand, Abmeldung und Statistik macht der Dienst. Eigener Massenversand über das SMTP des Hosters wird gedrosselt und landet oft im Spam.

**Warum:** Deckt alle gewünschten Funktionen mit vorhandenen Bausteinen ab, ohne neue Abhängigkeit und ohne Sicherheitsrisiko durch fremden Code; ADR-015 hält die Factory dabei handhabbar.

## 017 – Factory online: Test- und Produktivsystem

**Anlass:** 11.12.2026 – die Factory soll unter **factory.styrixa.at** (Produktiv) und **test-factory.styrixa.at** (Test) laufen, nicht mehr nur lokal am Mac.

**Entscheidung:**
- **Vorläufige Anmeldung bis 6.1.** Ein Admin-Konto mit argon2id-Passwort und Pflicht-2FA (TOTP), Sperre nach Fehlversuchen, Rate-Limit, sichere Sitzung. Ohne Anmeldung ist in test und prod nur die Login-Seite erreichbar. 6.1 (Magic-Link, ADR-011) ersetzt das für Kunden, das Admin-Konto bleibt als Betreiber-Zugang. Bisher galt: factory-api nur auf `127.0.0.1`, bis es Kunden-Logins gibt. Das gilt weiter für den Prozess selbst; öffentlich ist sie nur über den nginx-Proxy und nur mit Anmeldung.
- **Server holt Updates selbst.** CI baut die Factory als signiertes Einzelprogramm (UI eingebettet), Kanal `edge` von `main`, `stable` von Tags `factory-v*`. Der Server lädt, prüft die Signatur, schaltet um und rollt bei Fehler zurück. Das Testsystem aktualisiert sich automatisch, das Produktivsystem nur per Befehl. Bei GitHub liegen keine Server-Zugangsdaten.
- **Testsystem ohne Build bei Bedarf.** Nur vorgebaute Pakete. Kein Build-Token am Testsystem, damit Test-Bestellungen weder `builds/bestellt.json` noch echte Releases verändern.
- Beide Systeme auf dem bestehenden VPS, je als eigenes Plesk-Abonnement mit eigenem Systembenutzer.

**Umsetzung (F.2, 13.12.2026):**
- Paket `styrixa-factory_<version>_linux_{amd64,arm64}.tar.gz` mit genau einem Programm `factory-api` (Build-Tag `bundle`: UI per `go:embed`, `CHANGELOG.md` für „Neuigkeiten“), gebaut von `scripts/factory-package.sh`, reproduzierbar (`make factory`), signiert in `SHA256SUMS` mit demselben Schlüssel wie die CMS-Pakete. Version und Kanal stehen im **signierten** Dateinamen: `edge-<Commit-Zeit UTC>-<Commit>` bzw. `X.Y.Z`.
- Workflow `factory-release.yml`: `main` ersetzt das Vorab-Release `factory-edge`, Tags `factory-vX.Y.Z` erzeugen ein Release; beide nie „latest“. Der Katalog nimmt nur Tags `v<Zahl>…` und weicht auf die Release-Liste aus, falls doch ein `factory-*` „latest“ ist.
- `factory-api update --channel edge|stable`: lädt ohne Token, prüft Signatur, SHA-256, Kanal, (bei stable) Tag = Version und verweigert ältere Versionen; entpackt nach `releases/<zeit>/`, prüft `factory-api version`, stellt `current` atomar um, `systemctl --user restart`, wartet auf `/healthz` mit Versions-Header (nur direkt über Loopback sichtbar). Nicht gesund → vorherige Version wieder aktiv, kaputter Ordner gelöscht, Exit-Code 1. Behält 3 Versionen, Sperrdatei gegen parallele Läufe.
- Vorlagen `deploy/factory/` (Test mit Timer alle 15 Min., Produktiv ohne).

**Warum:** Günstigste Lösung, die die Factory sicher online bringt, ohne 6.1 vorzuziehen und ohne zusätzlichen Server. Die Trennung über Systembenutzer und das fehlende Token im Test verhindern, dass Tests das Produktivsystem berühren.
