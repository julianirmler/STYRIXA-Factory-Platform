# Changelog

Alle Änderungen an **STYRIXA CMS** und **STYRIXA Factory**, neueste zuerst. Die Factory zeigt diese Datei unter „Neuigkeiten“ an: das Testsystem mit dem Abschnitt „Unveröffentlicht“, das Produktivsystem nur veröffentlichte Releases.

**Regeln:**
- Jede Session trägt ihre Änderungen unter „Unveröffentlicht“ ein. Ein Release benennt den Abschnitt in `## [vX.Y.Z] – JJJJ-MM-TT` um, bei Factory-Releases `## [factory-vX.Y.Z] – JJJJ-MM-TT`.
- Gruppen: **Neu**, **Geändert**, **Behoben**, **Sicherheit**. Jeder Punkt beginnt mit dem Bereich in eckigen Klammern: `[CMS]`, `[Shop]`, `[Factory]` oder `[Betrieb]`.
- Kurz und für Kunden verständlich: was sich für sie ändert, nicht wie es gebaut ist.

## [Unveröffentlicht]

### Neu
- [CMS] Lotse – Hilfe im Admin: „Hilfe“ öffnet die Anleitung zur aktuellen Seite gleich daneben, ohne die Seite zu verlassen; das Hilfe-Center unter „Hilfe-Center“ ordnet alle Anleitungen nach Bereichen und findet sie auch mit ae/oe/ue statt Umlauten
- [CMS] Erklärungen direkt an schwierigen Feldern (z. B. UID, Firmenbuchnummer, Kleinunternehmer, OSS, Steuerklasse, Lieferzeit, Garantie, Widerrufsausschluss, Alt-Text, SEO-Felder, Kurzantwort): ein kurzer Hinweis und „Mehr dazu“ zum Aufklappen

### Geändert
- [CMS] Der Admin-Bereich spricht Sie einheitlich mit „Sie“ an, auch auf der Anmeldeseite, bei der Einrichtung und in Einladungs- und Passwort-Mails

## [v0.5.1] – 2026-12-14

### Neu
- [CMS] Content-Import unter Themes: fertige Seiten und Bilder als Inhaltspaket (ZIP, Markdown oder Editor-Format) übernehmen – mit Vorschau, immer als Entwurf, ohne etwas zu überschreiben, und mit „Import rückgängig machen“
- [Factory] Auslieferung per SSH ohne eigenes Schlüssel-Programm: „Schlüssel für mich erzeugen“ legt im Browser einen neuen Schlüssel an, zeigt die Zeile für den Server mit Plesk-Anleitung und bietet den privaten Schlüssel zum Sichern an – die Factory speichert ihn nicht
- [Factory] „Neuigkeiten“ in der Kopfzeile: alle Änderungen an CMS und Factory, filterbar nach Bereich; das Testsystem zeigt zusätzlich, was noch nicht veröffentlicht ist
- [Betrieb] Die Factory ist ein einziges signiertes Programm mit eingebauter Oberfläche und aktualisiert sich selbst (`factory-api update --channel edge|stable`): Signatur prüfen, umschalten, bei Fehler automatisch zurück auf die vorige Version
- [Betrieb] Vorlagen für die Dienste am Server; das Testsystem holt neue Stände alle 15 Minuten selbst, das Produktivsystem nur per Befehl

### Geändert
- [Betrieb] Der Text jedes Releases kommt aus diesem Changelog; ein Release ohne Changelog-Abschnitt wird nicht veröffentlicht

## [v0.5.0] – 2026-12-13

### Neu
- [Shop] Rechtsrahmen nach österreichischem und EU-Recht:
  - Betreiberangaben und automatisch erzeugtes Impressum
  - Pflichtseiten mit vorbefüllter Widerrufsbelehrung und Muster-Formular
  - Bereitschaftsprüfung: Die Kasse bleibt gesperrt, solange etwas fehlt
- [Shop] Produkte und Kategorien:
  - Varianten, Lager, Preisverlauf, Grundpreis, Lieferzeit
  - Altersgrenze, Herstellergarantie, Speditionsware
  - private Download-Dateien bis 300 MB
- [Shop] Katalog- und Produktseiten mit Preisangaben, 30-Tage-Tiefstpreis, EU-Gewährleistungshinweis und Garantielabel
- [Shop] Steuern für alle EU-Länder mit OSS, einheitlichen Bruttopreisen, Kleinunternehmerregelung und OSS-Export als CSV
- [Shop] Warenkorb und Kasse nach § 8 FAGG:
  - Button „zahlungspflichtig bestellen“
  - Zustimmungen mit Zeitstempel
  - Zahlung per Stripe oder Vorkasse
- [Shop] Bestellbestätigung mit PDF „Vertragsunterlagen“ und Download-Links, die signiert sind und ablaufen
- [Shop] Widerrufsbutton nach § 13a FAGG mit sofortiger Eingangsbestätigung und Posteingang im Admin
- [Shop] Rechnungen und Gutschriften nach UStG, Erstattung per Klick
- [Shop] Kundenkonto, Auskunft und Anonymisierung nach DSGVO
- [CMS] Neue Admin-Oberfläche: Mobile First, Burger-Menü am Handy, „Zu erledigen“ auf der Übersicht
- [Factory] Neues Design in drei Schritten (Zusammenstellen, Ausliefern, Installieren) mit Schnellstart-Vorlagen
- [Factory] Build bei Bedarf: Seltene Modul-Kombinationen werden bei der ersten Bestellung gebaut und signiert
- [Factory] Anmeldung mit Passwort und Zwei-Faktor-Code für die Online-Factory; Testsystem mit Hinweis-Banner, ohne neue Builds
- [Betrieb] Betriebsarten `--env local|test|prod` und Admin-Konto per `factory-api admin create`
- [CMS] Cron-Aufruf im Admin einrichten (Website → Zeitgesteuerte Aufgaben): Schlüssel erzeugen, Befehl für den Hoster kopieren

### Geändert
- [Shop] Bestellbestätigungen mit PDF gehen im Server-Betrieb zuverlässig hinaus (mehr Zeit für den Versand); auf Webspace weist „Zu erledigen“ auf den Cron-Aufruf hin, wenn Mails am Zeitlimit scheitern
- [CMS] E-Mail-Versand auch über Port 465 (SSL/TLS), wie ihn viele Hoster nur anbieten – bisher nur Port 587 mit STARTTLS

### Sicherheit
- [Factory] Online nur mit Anmeldung erreichbar; Sperre nach 5 Fehlversuchen für 15 Minuten, Begrenzung je IP-Adresse
- [Factory] Strenge Sicherheits-Header (CSP, HSTS), Schutz vor fremden Formularen, nicht in Suchmaschinen

## [v0.4.0] – 2026-12-02

### Neu
- [CMS] Seiten mit Block-Editor, HTML-Modus, automatischem Speichern, Vorschau und Versionen
- [CMS] Übersicht mit cookiefreier Besucherzählung
- [CMS] Mediathek mit Ordnern, Alt-Texten und Verkleinerung im Browser
- [CMS] SEO: Meta-Felder, Sitemap, robots.txt, Weiterleitungen, Google Search Console
- [CMS] GEO: strukturierte Daten (JSON-LD), `llms.txt`, Hinweis auf eine Kurzantwort zu Beginn der Seite
- [CMS] Benutzer mit Rollen, Zwei-Faktor-Anmeldung und Aktivitätsprotokoll
- [CMS] Design mit Farben, lokalen Schriften und Logo
- [CMS] Eigene Themes als ZIP mit Sicherheitsprüfung, Aktivierung und Rückkehr zur vorigen Version
- [CMS] Google Analytics 4 nur mit Einwilligung (standardmäßig aus)

### Geändert
- [CMS] Geringerer Speicherbedarf im Server-Modus

### Sicherheit
- [CMS] Content-Security-Policy auf allen öffentlichen Seiten

## [v0.3.0] – 2026-11-26

### Neu
- [Factory] Oberfläche zum Zusammenstellen, Herunterladen und Ausliefern per SSH oder FTPS
- [Factory] Echte Auslieferung auf einen VPS, geprüft mit easyname Cloud Server und Plesk

### Behoben
- [Factory] FTPS-Auslieferung bei easyname
- [Factory] verständliche Meldung bei leeren Zugangsdaten
- [Factory] Hinweis auf fehlendes `libpam-systemd`

## [v0.2.0] – 2026-11-25

### Neu
- [Factory] Release-Katalog mit Signaturprüfung, Paketauswahl und Download

## [v0.1.0] – 2026-11-25

### Neu
- [CMS] Kern-CMS:
  - SQLite-Datenbank und Einrichtungsassistent mit Einmal-Code
  - Anmeldung mit Schutz vor zu vielen Versuchen und Passwort-Reset per Mail
  - Admin-Oberfläche und öffentliche Seiten
  - Hintergrundaufgaben und Statusprüfung

## [v0.0.1] – 2026-11-25

### Neu
- [Betrieb] Erstes signiertes Test-Release mit Signaturprüfung im CMS
