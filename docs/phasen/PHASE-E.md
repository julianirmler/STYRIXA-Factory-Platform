# Phase E – Erweiterungen für Websites (Sessions E.1–E.11)

Diese Datei wird über `CLAUDE.md` geladen – seit 09.12.2026 auf Entscheidung des Nutzers schon vor dem Release `v0.5.0` (das nach den manuellen Stripe-Testbestellungen folgt). Sie ergänzt die Projektregeln, ersetzt sie nicht. Reihenfolge der Phasen: **5 → E → K → 6 → 7**.

**Ziel:** Das CMS deckt die häufigsten Wünsche für Firmen-, Vereins- und Dienstleister-Websites ab: **Formulare, Mehrsprachigkeit, Mitgliederbereich, Veranstaltungen, Termine/Buchungen, Newsletter-Anmeldung**. Alles ohne Code-Plugins (Entscheidung 08.12.2026, ADR-016). Damit weitere Module die Factory nicht sprengen, werden Pakete künftig **bei Bedarf gebaut** (ADR-015).
**Umfang:** 11 Sessions in der Reihenfolge E.1 → E.11, jede einzeln mit `/clear` dazwischen. **Modell:** Sonnet; **Opus für E.1 (Build bei Bedarf, Signatur) und E.4 (Mehrsprachigkeit im Kern)** 🟣.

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

---

## Session E.1 – Factory: Build bei Bedarf 🟣 Opus

**Abnahme:** unbekannte, gültige Kombination wird bestellt → CI baut → Signatur gültig → Factory liefert aus; zweiter Build derselben Kombination ergibt dieselbe SHA-256 (reproduzierbar); ungültige Kombination (fehlende Abhängigkeit, unbekanntes Modul) wird vor dem Start abgelehnt; GitHub-Token erscheint in keinem Log.
- **ADR-015 umsetzen:** `release.yml` baut nur noch die **Vorlagen-Kombinationen** (Website, Website mit eigenem Design, Online-Shop, Komplett) plus alle Kombinationen aus `builds/bestellt.json` vor.
- Neuer Workflow `build.yml` (`workflow_dispatch`, Eingaben: Version, sortierte Modul-IDs). Prüft die Kombination gegen `modules.json` (gleicher Code wie `tools/matrix`), baut alle 4 Plattformen mit `-trimpath -buildvcs=false -ldflags "-buildid="`, signiert mit demselben ed25519-Schlüssel, lädt die Pakete als Assets an das Release der Version und ergänzt `builds/bestellt.json` per Commit.
- **factory-api:** Katalog unterscheidet „sofort verfügbar“ und „wird gebaut (ca. 3–5 Min.)“; startet `build.yml` über die GitHub-API (fein abgestuftes Token nur mit `actions:write` auf dieses Repo, nur aus Umgebungsvariable, nie in Datei/Log/Antwort); fragt den Status ab; doppelte Bestellungen derselben Kombination starten keinen zweiten Lauf.
- **factory-ui:** Wartezustand mit Fortschritt im D.2-Design; bei Fehler verständliche Meldung, kein technischer Text.
- **Selbst-Update (Vorgriff auf 6.3):** Da jede je bestellte Kombination in `builds/bestellt.json` steht, baut jedes neue Release sie mit – Update-Pakete fehlen nie.
- `CLAUDE.md` („Was das ist“) und Phase-0-/Phase-2-Doku auf ADR-015 anpassen.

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

- [x] E.1 Build bei Bedarf, reproduzierbar und signiert, Token sicher (echte GitHub-Actions-Läufe noch nicht geprüft, siehe Plan)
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
