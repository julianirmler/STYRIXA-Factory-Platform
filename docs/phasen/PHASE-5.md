# Phase 5 – Shop nach österreichischem und EU-Recht (Sessions 5.1–5.10)

Diese Datei wird über `CLAUDE.md` geladen, seit Phase 4 abgeschlossen ist (Release `v0.4.0`). Sie ergänzt die Projektregeln, ersetzt sie nicht.

**Ziel:** Ein Shop, der in Österreich und der EU an Verbraucher verkaufen darf: Waren, Downloads und Dienstleistungen, auch altersbeschränkte Waren. Das CMS macht einen unvollständigen Shop technisch unmöglich (Bereitschaftsprüfung), führt den Kunden gesetzeskonform durch Bestellung, Bestätigung, Widerruf und Rechnung und liefert dem Betreiber die OSS-Daten.
**Abnahmekriterien:** die `R-…`-IDs aus [`docs/shop/RECHTSRAHMEN-AT.md`](../shop/RECHTSRAHMEN-AT.md). Jede Session nennt ihre IDs; ein Prüftest je ID (5.10 sammelt sie).
**Umfang:** 10 Shop-Sessions plus 2 Design-Sessions in der Reihenfolge **5.1 ✓ → D.1 → D.2 → 5.2 → … → 5.10**, jede einzeln mit `/clear` dazwischen. **Modell:** Sonnet; **Opus für 5.4 (Steuern/OSS) und 5.5 (Checkout)** 🟣 – dort entscheidet ein Fehler über Geld bzw. Vertragsgültigkeit.

## Ausgangslage (nach Phase 4)

Vorhanden – benutzen, nicht neu bauen:
- **Shop-Gerüst** (`internal/modules/shop`, `mod_shop` → `mod_media`): Schema `001_shop.sql` (Produkte mit `product_type` physical/digital/service, Varianten mit Grundpreis-Feldern, Preisverlauf, Kategorien, Produktbilder, Steuersätze mit Gültigkeit, Versandarten, Gutscheine, Bestellungen mit Positions-Snapshot, Rechnungszähler, Rechnungen, Bestell-Ereignisse), `002_payments.sql` (`shop_payment_events`). Logik: `Calculate` (Warenkorb), `TaxRate`, `TaxFromGross`, `TaxCountry` (OSS-Land), Stripe Checkout per HTTPS mit signierten Webhooks, Idempotenz, `decide()`, `SQLPaymentStore`. Admin-Routen sind Platzhalter (`adminTodo`).
- **Kern:** Settings, Mail (`SMTPMailer.Send` – **nur Text, ohne Anhänge**), Lazy-Jobs, Rollen `admin`/`editor`/`author`/`customer`, 2FA, CSRF, öffentliche CSP auf allen Seiten, `PublicHead`/`PublicFoot`, `stx:head`/`stx:foot`, Theme-Datenvertrag v1 (`.Site.Legal` derzeit freie Links aus dem Design-Modul, `.CSRF` bis Phase 5 leer), `PageSource`, `MenuSource`, `StructuredData`.
- **Content:** versionierte Seiten mit Revisionen (geeignet für Rechtstexte), Hierarchie, Editor.js.
- **Media:** Produktbilder; **Themes:** ZIP-Themes nach Spezifikation v1 inkl. Shop-Templates (`shop/catalog.html`, `product.html`, `cart.html`).

## Phasenweite Regeln (zusätzlich zu CLAUDE.md)

- **Die `R-…`-IDs sind die Wahrheit.** Jede Anforderung bekommt einen Test, dessen Name die ID enthält (`TestR_BST_3_ButtonText`). Was Software nicht leisten kann, wird im Katalog als **Betreiberpflicht** markiert – nie still weggelassen.
- **Feste Gesetzestexte sind Konstanten**, keine Übersetzungs- oder Theme-Texte: „zahlungspflichtig bestellen“, „Vertrag widerrufen“, „Widerruf bestätigen“, „inkl. USt.“. Themes können sie nicht ändern; ein Test prüft den exakten Wortlaut im HTML.
- **Keine vorausgewählten Checkboxen**, keine Zusatzkosten ohne ausdrückliche Zustimmung, keine Zahlungsmittel-Aufschläge (R-BST-4, R-PRE-5).
- **Geld:** `Cents` (int64), Steuersätze in Basispunkten, Rundung **kaufmännisch pro Position**, Summen aus gerundeten Positionen. Bruttopreise sind in allen Ländern gleich; die USt wird je Zielland herausgerechnet (ADR-007).
- **Snapshots:** Jede Bestellung speichert, was zum Zeitpunkt galt – Positionen, Steuersätze, **Versions-IDs der Rechtstexte** (AGB, Widerrufsbelehrung, Datenschutz), abgegebene Zustimmungen mit Zeitstempel. Spätere Änderungen ändern alte Bestellungen nie (R-SYS-2).
- **Kommunikation zwischen Modulen** nur über `internal/core`: Pflichtseiten liegen im Content-Modul, der Shop kennt sie über eine Kern-Schnittstelle (z. B. `LegalPages`). Ohne `mod_shop` erscheinen keine Shop-Pflichtseiten, Widerrufsbutton oder Labels.
- **Rechtlicher Hinweis** im Shop-Admin auf jeder Steuer- und Rechtsseite: „Steuer- und Rechtswerte sind vom Betreiber zu prüfen; STYRIXA leistet keine Rechts- oder Steuerberatung.“ (R-SYS-3)
- **Keine OS-Plattform:** nirgends ein Link auf `ec.europa.eu/consumers/odr` (abgeschafft 20.07.2025) – Test durchsucht alle Templates und Textbausteine (R-IMP-4).
- **Mails CGI-tauglich:** Versand in der Anfrage nach der Antwort (`internal/core` „after“) oder über einen Lazy-Job mit Warteschlange in der DB; nie eine Goroutine, die die Anfrage überlebt.
- **Personenbezogene Daten** (Adressen, E-Mail) nie loggen; Bestell-JSON nur in der DB.
- Keine Arbeit an Phase 6 (Factory-Konten, Selbst-Update).

---

## Session 5.1 – Rechtsrahmen im Kern, Pflichtseiten, Bereitschaftsprüfung

**Abnahme:** R-IMP-1…5, R-INF-4, R-SYS-1…3; Test: kein OS-Plattform-Link irgendwo.
- **Betreiberangaben in den Settings** (`legal.*`, Admin „Rechtliches“, Rolle Admin): Name/Firma, Rechtsform, Anschrift, Telefon, E-Mail, Firmenbuchnummer + -gericht, UID, Kammer/Berufsrecht/Aufsichtsbehörde (GewO), Unternehmensgegenstand, Blattlinie/Offenlegung (MedienG), **AStG-Angabe** (Teilnahme ja/nein + Stelle), Schalter **Kleinunternehmer** und **Kleinstunternehmen** (BaFG). Felder mit Validierung; was fehlt, nennt die Bereitschaftsprüfung.
- **Impressum wird erzeugt** (Route `/impressum`, Kern-Template, Theme-überschreibbar) – keine Content-Seite.
- **Pflichtseiten-Register:** AGB, Widerrufsbelehrung, Muster-Widerrufsformular, Datenschutz, Versand & Zahlung, ggf. Barrierefreiheit. Es sind normale Content-Seiten, die einem Register-Eintrag zugeordnet werden. Widerrufsbelehrung und Muster-Formular werden beim ersten Aktivieren **aus dem gesetzlichen Muster (FAGG Anhang I) vorbefüllt** (Varianten Ware/Download/Dienstleistung; Platzhalter aus den Betreiberangaben).
- `.Site.Legal` kommt ab jetzt aus dem Register (Impressum immer, Shop-Seiten nur mit `mod_shop`); freie Links aus dem Design-Modul bleiben als Ergänzung.
- **Pflicht-Hooks:** `stx:foot` gibt Impressum-Link und (mit `mod_shop`) den Link „Vertrag widerrufen“ aus. Theme-Prüfung (4.6) lehnt Shop-Themes ohne `stx:foot` ohnehin ab.
- **Bereitschaftsprüfung** `ShopReadiness` (Kern-Schnittstelle): Liste fehlender Punkte mit Link zur Behebung (Dashboard-Kachel + Banner im Shop-Admin). Solange sie nicht grün ist: Warenkorb ja, **Kasse gesperrt** mit neutraler Kundenmeldung (R-SYS-1).
- **Versionierung:** Jede veröffentlichte Revision einer Pflichtseite hat eine ID; `LegalPages.Current(ctx, kind)` liefert ID + Text für Snapshots.

## Session D.1 – CMS-Admin im neuen Design (vor 5.2)

**Abnahme:** alle Admin-Seiten in der neuen Shell; bei 360, 768 und 1280 px kein waagrechtes Scrollen (außer Tabellen-Boxen); Kontraste WCAG AA; Klickflächen ≥ 44 px; Tastaturbedienung inkl. Burger-Menü; Admin-CSP unverändert streng; `make check` und Smoke-Test grün.
- **Quelle:** `docs/design/cms/*.dc.html` + `docs/design/README.md`. Die Dateien sind **Entwürfe aus einem Design-Werkzeug** – Farben, Abstände, Struktur und Texte übernehmen, **nicht** deren Syntax (`dc-import`, `sc-if`, `sc-for`, Inline-Stile). Zahlen und Namen darin sind Platzhalter; angezeigt werden nur echte Werte.
- **Grundlage (Kern):** ein Admin-Stylesheet mit CSS-Variablen (Farben laut README, Abstände, Radius) und Bausteinen Button, Karte, Badge, Tabelle (in Scroll-Box), Formularfeld, Reiter, Hinweis. **Mobile First:** Basis 360 px, `min-width` 768/1024 px, Raster mit `auto-fit`/`minmax`. Schriften Inter + Space Grotesk als `woff2` **lokal** eingebettet (OFL, Quelle + SHA-256 in `VENDOR.md`, keine externen Anfragen).
- **Shell:** ab 1024 px feste dunkle Seitenleiste aus `AdminNav()` (mit Badges, Benutzer unten, „Website ansehen“); darunter Kopfzeile mit **Burger-Menü**: Button mit `aria-expanded`/`aria-controls`, öffnet die komplette Navigation unter der Kopfzeile, schließt per Button und Escape, Fokus springt ins Menü; **ohne JavaScript** per `<details>` bedienbar. Skript als eingebettete Datei, keine Inline-Skripte (CSP).
- **Übersicht:** Kacheln aus vorhandenen Daten (Aufrufe 7 Tage aus der cookiefreien Zählung, Seiten/Entwürfe, offene Bestellungen nur mit Shop, Systemstatus), **„Zu erledigen“** über eine neue Kern-Schnittstelle (`core.TaskSource` o. ä.: Module melden Aufgaben – Shop-Bereitschaft aus 5.1, Seiten ohne Kurzantwort, wartende Entwürfe), „Zuletzt geändert“.
- **Seiten:** Baum mit Einrückung, Status „Veröffentlicht / Entwurf / Änderungen offen“, Filter-Reiter mit Anzahl, Suche, Markierung Startseite/Pflichtseite.
- **Editor im Fokusmodus:** ohne Seitenleiste; Kopfzeile mit Speicheranzeige, Blöcke/HTML (nur Admin), Vorschau, Veröffentlichen; rechts „Seite“, „Suchmaschinen“ (nur mit `mod_seo`) und „Versionen“; mobil Seitenbereich unter dem Inhalt, ohne Zieh-Griffe.
- **Medien:** Raster, Ordner als Reiter, Detailbereich mit Alt-Text-Erklärung, Größen, „Verwendet auf“ vor dem Löschen.
- **Anmeldung/2FA und `/install`:** zweigeteilte Anmeldeseite (mobil gestapelt), Code als **ein** Feld mit `autocomplete="one-time-code"` und `inputmode="numeric"` (optisch sechs Kästchen), Einrichtung mit nummerierten Abschnitten.
- Templates und Assets bleiben per `embed` in ihrem Modul (Build-Tag-Isolierung); der Kern liefert nur Shell und Bausteine. Öffentliche Seiten und Themes bleiben unberührt.
- Tests: Handler-Tests prüfen Shell/Burger-Markup (`aria-expanded`, `<details>`-Rückfall), kein `<script>` ohne `src`, `TaskSource` tabellengetrieben; Smoke-Test um eine Admin-Seite ergänzen.

## Session D.2 – Factory im neuen Design (vor 5.2)

**Abnahme:** alle drei Schritte wie im Entwurf; bei 360, 768 und 1280 px kein waagrechtes Scrollen; Tastaturbedienung durchgängig; keine externen Anfragen; `npm run build` und `node --test` grün.
- **Quelle:** `docs/design/factory/*.dc.html` (Main, Ausliefern, Prüfen, Fertig, jeweils mit `-Mobil`). Gleiche Regel wie D.1: Gestaltung übernehmen, nicht die Syntax; IP, Benutzer und Codes im Entwurf sind Platzhalter.
- **Nur Darstellung:** React + Tailwind bleiben; Logik in `factory-ui/src/lib/` unverändert, fehlende Tests dort ergänzen. Ablauf Zusammenstellen → Ausliefern → Installieren; Schnellstart-Vorlagen „Website“, „Website mit eigenem Design“, „Online-Shop“; Module mit verständlichen Texten und Abhängigkeits-Hinweis; Technik (Paket-ID, SHA-256, Ports) eingeklappt.
- **KI-Karte „KI-Assistent“ (Erweiterung):** wird aus dem Katalog gespeist und **nur angezeigt, wenn `mod_ai` im Katalog steht** (bis Phase K also ausgeblendet, Test dafür).
- Ausliefern: SSH-Schlüssel als Datei-Auswahl (Inhalt bleibt im Browser bzw. geht nur an die lokale factory-api, nie in Logs), Fingerprint-Dialog mit Schlüsseltyp (ED25519/ECDSA/RSA – Erfahrung aus 2.3) und optionalem automatischen Vergleich.
- Fertig-Seite mit Einrichtungs-Code und Erledigt-Liste.
- **Mobile First:** Basis 360 px, Schritt-Leiste mobil nur Nummern + aktueller Schritt, Zusammenfassung unter dem Inhalt, ab 1024 px daneben. Schriften als `woff2` in `factory-ui/public/fonts/` mit `VENDOR.md` (keine neue npm-Abhängigkeit, keine Google-Fonts-Verbindung).

## Session 5.2 – Produkt- und Kategorie-Admin

**Abnahme:** alle Felder mit Validierung; Download-Dateien nicht öffentlich abrufbar (Server- und CGI-Modus).
- Neue Migration (`003_…`): Lieferzeit in Tagen (1–30, R-LIE-1), Altersgrenze (0/16/18), Herstellergarantie (Monate, Marke, Modell; Label nur bei > 24 Monaten kostenlos, R-LBL-2), Speditionsware + Rücksendekosten-Hinweis (R-INF-5), Widerrufsausschluss-Grund (Liste nach § 18 FAGG, z. B. verderbliche Ware, entsiegelte Hygieneartikel), Download-Dateien (`shop_downloads`: Produkt/Variante, Zufalls-Key, Name, Größe, SHA-256).
- Admin: Produkte (Liste, Suche, Status), Varianten mit SKU/GTIN/Preis/Streichpreis/Lager/Gewicht/Inhalt+Einheit, Preisänderung schreibt `shop_price_history`, Kategorien (Baum), Bilder über den Bildwähler aus 4.1, Text mit Editor.js.
- **Private Downloads:** Upload wie Medien (CSRF-Header, `MaxBytesReader`, Zufallsname), Ablage `<data>/shop-downloads/` (0600), **keine öffentliche Route**; im CGI-Modus liegt das unter dem gesperrten `styrixa-data/`. Grenze **300 MB** pro Datei (Entscheidung 03.12.2026).
- Rollen: Produkte bearbeiten ab `editor`, Preise/Steuerklassen/Löschen nur `admin`.

## Session 5.3 – Katalog- und Produktseiten

**Abnahme:** R-PRE-1…4, R-LBL-1/2/4, R-INF-1/5/6.
- Öffentliche Routen `/shop`, `/shop/kategorie/{slug}`, `/shop/{slug}` über die Shop-Templates der Theme-Spezifikation (`.Product`, `.Products`; Kern-Rückfall-Templates, wenn das Theme keine liefert).
- Preis „inkl. USt., zzgl. Versand“ mit Link auf „Versand & Zahlung“; bei Kleinunternehmer stattdessen „Umsatzsteuerbefreit – Kleinunternehmer gemäß § 6 Abs. 1 Z 27 UStG.“ (entschieden 07.12.2026, feste Konstante). Grundpreis aus Inhalt/Einheit. **30-Tage-Tiefstpreis** nur bei Streichpreis/Aktion, berechnet aus `shop_price_history`.
- **EU-Gewährleistungslabel** zentral (Footer bzw. Produktseite, Vorgaben der DVO (EU) 2025/1960 zu Farbe, Größe, QR-Code), **Garantielabel** je Produkt nur mit Herstellergarantie > 2 Jahre; Downloads/Dienstleistungen nur Textbaustein ohne Label.
- Hinweise je Produkttyp: Lieferzeit, Altersgrenze, Widerrufsausschluss/-verlust, Speditionsware.
- JSON-LD `Product`/`Offer` über `StructuredData`/`PublicHead` (Preis, Währung, Verfügbarkeit, GTIN).

## Session 5.4 – Steuern EU/OSS 🟣 Opus

**Abnahme:** R-STE-1/2; tabellengetriebene Tests AT/DE/IT × Waren/Lebensmittel × OSS an/aus × Kleinunternehmer.
- Startwerte der Normal- und ermäßigten Sätze **aller 27 EU-Länder** mit `valid_from` als Migration; im Admin pflegbar (neue Zeile mit neuem Gültigkeitsdatum statt Überschreiben). Steuerklassen-Zuordnung je Land (`standard`, `reduced`, `food`, …).
- Ermittlung: OSS aus → österreichischer Satz für alle; OSS an → Satz des Lieferlands (Rechnungsland bei Downloads/Dienstleistungen nach den Regeln für elektronische Dienstleistungen – vor der Session mit dem Katalog abgleichen). Kleinunternehmer → 0 und kein Ausweis.
- **Einheitliche Bruttopreise**: Brutto bleibt, `TaxFromGross` je Position mit dem Satz des Ziellands.
- OSS-Schwelle 10.000 € als Anzeige (Umsatz EU-Ausland im laufenden Jahr) mit Hinweis, den Schalter zu setzen – keine automatische Umstellung.
- OSS-Export je Quartal als CSV (Land × Satz × Netto × USt), Werte in Cent als Dezimalzahl mit Komma (de-AT).

## Session 5.5 – Warenkorb und Checkout (FAGG § 8) 🟣 Opus

**Abnahme:** R-BST-1…9, R-INF-8; Test: keine vorausgewählte Checkbox, Button-Text exakt.
- Warenkorb im Cookie (technisch notwendig, nur Positionen) oder serverseitig mit Zufalls-ID – keine Einwilligung nötig (R-DSG-1). `.CSRF` wird ab hier befüllt.
- Kasse: **zu Beginn** Liefergebiete und Zahlungsarten (R-BST-1); Rechnungsadresse aus allen EU-Ländern (Geoblocking, R-BST-5), Lieferadresse nur in Liefergebiete; Versandarten mit Preis.
- **Zusammenfassung unmittelbar über dem Button** (Artikel, Merkmale, Gesamtpreis inkl. USt und Versand, Lieferzeit, Laufzeit bei Dienstleistungen) und Button exakt **„zahlungspflichtig bestellen“** (R-BST-2/3).
- Checkboxen nur wo nötig, nie vorausgewählt, jeweils mit Zeitstempel gespeichert: AGB (R-INF-8), Download-Zustimmung + Kenntnisnahme Verlust (R-BST-6), Dienstleistungs-Verlangen + Kenntnisnahme (R-BST-7), Altersbestätigung 16/18 (R-BST-8).
- Zahlung: Stripe Checkout (vorhanden) oder **Vorkasse** (Bankdaten aus den Settings). Danke-Seite „Zahlung wird geprüft“; Bestellung erst über den Webhook auf `paid`. **Lager** wird bei Zahlung reduziert, nicht beim Bestellen; Überverkauf → Bestellung markieren, Admin-Hinweis.
- Snapshot der Rechtstext-Versionen und Zustimmungen in der Bestellung (neue Spalten oder `shop_order_consents`).

## Session 5.6 – Bestellbestätigung auf dauerhaftem Datenträger

**Abnahme:** R-BEST-1…3, R-LBL-3, R-IMP-3; Mail-Versand CGI-tauglich.
- **Kern-Mail mit Anhängen:** `Mailer` um MIME-multipart (Text + PDF-Anhang) erweitern, Standardbibliothek (`mime/multipart`, `mime/quotedprintable`).
- **Eigener PDF-Schreiber** (ADR-007, ca. 150 Zeilen): Seiten, Text (Helvetica, WinAnsi für ä ö ü ß €), einfache Tabelle, Seitenumbruch; Bilder nur für die Labels (falls die Label-Grafik eingebettet werden muss: JPEG per `DCTDecode`). Tests: gültige PDF-Struktur (xref-Offsets), Umlaute, mehrseitig.
- Mail + PDF „Vertragsunterlagen“: Bestellung, Firmenangaben (R-IMP-3), AGB in der zum Zeitpunkt gültigen Version, Widerrufsbelehrung + Muster-Formular, abgegebene Zustimmungen (R-BEST-2), Labels (R-BEST-3/R-LBL-3).
- Downloads erst nach Zahlung: signierte, ablaufende Links (HMAC mit Schlüssel aus den Settings, Gültigkeit und Anzahl vor der Session klären), Auslieferung mit `Content-Disposition: attachment`.

## Session 5.7 – Widerrufsbutton (§ 13a FAGG)

**Abnahme:** R-WID-1…7; Handler-Tests inkl. Gastbestellung und Teilwiderruf.
- Öffentliche Seite über den Link **„Vertrag widerrufen“** (Hook aus 5.1, während der gesamten Frist erreichbar, ohne Login).
- Formular **nur**: Name, Bestellnummer, E-Mail; optional Artikel (Teilwiderruf) und Grund. Button exakt **„Widerruf bestätigen“**.
- **Sofortige** Eingangsbestätigung per Mail mit Inhalt der Erklärung, **Datum und Uhrzeit** (R-WID-5) – auch wenn Bestellnummer und E-Mail nicht zusammenpassen (neutral formuliert, keine Auskunft über fremde Bestellungen). Rate-Limit gegen Missbrauch.
- Admin-Posteingang „Widerrufe“: Status (eingegangen, geprüft, Ware erhalten, erstattet, abgelehnt mit Begründung), Mitteilung an den Kunden, Verknüpfung zur Bestellung und zur Erstattung (5.8).

## Session 5.8 – Rechnungen und Gutschriften

**Abnahme:** R-RE-1; Rechnung korrekt je Steuersatz und Land.
- Rechnung als PDF (Schreiber aus 5.6) mit allen Pflichtangaben nach UStG (inkl. UID, Leistungsdatum, Steuersatz und -betrag je Satz, ggf. Kleinunternehmer-Hinweis), lückenlose Nummer aus `shop_invoice_counter` in einer Transaktion.
- Gutschrift (`kind = credit_note`) bei Erstattung, eigene Nummer, Verweis auf die Rechnung. Erstattung per Klick über Stripe (vorhanden), Teil-Erstattung je Position.
- Offener Punkt aus 1.1: Zahlung trifft auf stornierte Bestellung → automatisch erstatten oder Admin-Aufgabe (vor der Session klären).
- Ablage: PDF im Datenordner (nicht öffentlich), 7 Jahre nicht löschbar (R-RE-2).

## Session 5.9 – Kundendaten und DSGVO

**Abnahme:** R-DSG-1…3, R-BAR-1.
- Gastbestellung als Standard; Kundenkonto optional mit `mod_users` (Rolle `customer`, eigener Login unter `/konto`, kein Admin-Zugang): Bestellungen, Rechnungen, Downloads.
- Auskunft: JSON-Export aller Daten zu einer E-Mail-Adresse (Admin). Anonymisierung: Name/Adresse/E-Mail ersetzen, Rechnungen und Buchungsdaten behalten (7 Jahre, BAO).
- Textbausteine für die Datenschutzerklärung (Stripe, Versanddienstleister, ggf. Google Analytics aus 4.7) im Admin.
- Barrierefreiheit (BaFG): Kern-Shop-Templates prüfen (Tastatur, Fokus, Labels, Fehlermeldungen mit `aria-describedby`); Kleinstunternehmen-Schalter aus 5.1 zeigt nur einen Hinweis, ändert nichts an der Barrierefreiheit der Kern-Templates.

## Session 5.10 – Compliance-Abnahme

**Abnahme:** alle `R-…` grün oder begründet als Betreiberpflicht markiert.
- Testbestellungen im Stripe-Testmodus (inkl. EPS und PayPal über Stripe): Ware AT, Ware DE mit OSS, Download, Dienstleistung, Wein 18+; jeweils Widerruf, Erstattung, Gutschrift.
- Automatischer Prüftest, der jede `R-…`-ID aus dem Katalog einem Test zuordnet (fehlende Zuordnung = Fehler).
- Betreiber-Checkliste aus dem Katalog in die Kunden-Doku (`docs/kunden/SHOP-CHECKLISTE.md`) übernehmen.
- Smoke-Test (3.5) um einen Shop-Durchlauf ohne Stripe (Vorkasse) erweitern.

---

## Abnahme Phase 5 (alles muss erfüllt sein)

- [x] 5.1 Betreiberangaben, Impressum, Pflichtseiten vorbefüllt, Bereitschaftsprüfung sperrt die Kasse
- [x] D.1 CMS-Admin in neuer Shell, Burger-Menü mobil, „Zu erledigen“, responsiv 360/768/1280
- [x] D.2 Factory im neuen Design, KI-Karte nur mit `mod_ai`, responsiv 360/768/1280
- [x] 5.2 Produkt-Admin vollständig, Downloads privat
- [x] 5.3 Preisangaben, Tiefstpreis, Labels, Hinweise je Produkttyp
- [x] 5.4 Steuern je Land und OSS, CSV-Export
- [x] 5.5 Checkout nach § 8 FAGG, Zustimmungen mit Zeitstempel, Lager bei Zahlung
- [x] 5.6 Bestätigung mit PDF, Downloads per signiertem Link
- [x] 5.7 Widerrufsbutton mit sofortiger Bestätigung, Admin-Posteingang
- [x] 5.8 Rechnungen und Gutschriften nach UStG
- [x] 5.9 Kundendaten, Auskunft, Anonymisierung, Barrierefreiheit
- [x] 5.10 alle `R-…` grün oder als Betreiberpflicht markiert; `make check` und CI grün (Stripe-Testmodus mit EPS/PayPal: manuell, siehe `docs/kunden/SHOP-CHECKLISTE.md`)

## Abschluss jeder Session

1. Session in `docs/UMSETZUNGSPLAN.md` abhaken, Abweichungen notieren; erfüllte `R-…`-IDs im Katalog mit Test-Namen ergänzen.
2. Committen (eine Session = ein oder wenige Commits), pushen, CI grün.
3. Nach Session 5.10: Release `v0.5.0`, in `CLAUDE.md` „Aktuelle Phase“ auf `@docs/phasen/PHASE-E.md` umstellen (Reihenfolge seit 08.12.2026: 5 → E → K → 6 → 7).

## Offene Fragen (vor der jeweiligen Session klären, nicht eigenmächtig entscheiden)

- ~~5.1: Barrierefreiheitserklärung~~ **Entschieden 03.12.2026:** **immer** als Pflichtseite im Register, unabhängig vom Kleinstunternehmen-Schalter (vorbefüllter Textbaustein, Inhalt vom Betreiber).
- ~~5.2: Größengrenze für Download-Dateien~~ **Entschieden 03.12.2026:** höchstens **300 MB** je Datei (`MaxBytesReader`). Im CGI-/Shared-Hosting-Betrieb können Hoster Upload und Laufzeit niedriger begrenzen – der Admin nennt die Grenze, ein Abbruch durch den Hoster bekommt eine verständliche Fehlermeldung.
- ~~5.3: EU-Label – Quelle der Grafiken~~ **Recherche 03.12.2026:** Die Kommission stellt die verbindlichen Vorlagen zur DVO (EU) 2025/1960 auf ihrer Publikationsseite bereit („Harmonised notice on legal guarantee of conformity and harmonised label for commercial guarantee of durability“, Annexe + Practical Guidelines mit ZIP „EU notice in all EU languages“, Vektordateien). Online: **farbig**, Layout/Farben/Schrift/Text unveränderbar; Gewährleistungshinweis gut sichtbar **vor** Vertragsschluss (Produktseite oder Kasse); Garantielabel **neben dem Produktbild** und im Warenkorb bzw. auf der letzten Bestellseite, verschachteltes Format erlaubt (volle Grafik beim ersten Klick/Hover/Touch); Garantielabel je Produkt mit Jahren („XX“, Halbjahresschritte), Marke und Modell; **beide Labels farbig in der Bestellbestätigung** (PDF). **Umsetzung:** Claude Code lädt vor 5.3 das deutsche Paket von der Kommissionsseite, legt die Dateien unter `internal/modules/shop/assets/eu-label/` ab und dokumentiert Quelle, Abrufdatum, SHA-256 und Nutzungsbedingungen in `VENDOR.md` (EU-Weiterverwendungsregeln prüfen). Garantielabel: Platzhalter nur im Text der offiziellen SVG ersetzen (Wertprüfung, Escaping). Für das PDF (5.6) erzeugt der **Browser** beim Speichern des Produkts ein JPEG des ausgefüllten Labels (Canvas, wie ADR-001) – keine Bildverarbeitung am Server. Ist die SVG-Vorlage nicht ausfüllbar: anhalten und fragen.
- **Ergänzung 07.12.2026 aus den „Practical guidelines“ der Kommission (DG JUST, Stand 27.04.2026):** (1) **Gewährleistungshinweis** gilt für den ganzen Shop, online farbig (RGB), vollständig und unverändert (keine Änderung an Farben, Abständen, Schrift, QR-Code, kein Zuschnitt, keine Zusätze), in Standardgröße lesbar; **immer zusätzlich ein klickbarer Link** auf dasselbe Ziel wie der QR-Code (de: `europa.eu/youreurope/garantien`). Platzierung online z. B. als Satz „Ihre gesetzlichen Gewährleistungsrechte“ in Kopf-/Fußzeile, Katalog oder Kasse, der den vollständigen Hinweis beim ersten Klick/Hover zeigt; außerdem in der Bestellbestätigung. (2) **Garantielabel** nur bei kostenloser Herstellergarantie über die ganze Ware > 2 Jahre; änderbar nur „XX“ (ganze Jahre oder ,5-Schritte mit Dezimalkomma, z. B. „2,5“ – passt zur 6-Monats-Prüfung aus 5.2), Marke und Modellkennung; Schrift Inter (Regular/SemiBold/ExtraBold, bereits lokal vendort); QR-Code nie kleiner als 2 × 2 cm; sichtbar vor dem Kauf beim Produkt (Produktbild, Galeriebild, Beschreibung oder verschachteltes Label – verschachtelt nur digital, farbig, nur „XX“ veränderbar, barrierefreier Text, volle Grafik beim ersten Klick/Hover/Tippen), unmittelbar vor der Bestellung in der Kasse und in der Bestellbestätigung; klickbarer Link auf `https://europa.eu/youreurope/commercial-guarantee-durability/index.htm` Pflicht. Die Garantiedaten liefert der Hersteller – der Händler muss sie nicht selbst recherchieren (Betreiberpflicht: Angaben übernehmen). Vektordateien: `https://commission.europa.eu/publications/high-resolution-vector-files-eu-notice-and-label-product-guarantees_en` (JPG/SVG/PNG).
- ~~5.3: Wortlaut des Kleinunternehmer-Hinweises auf Preis und Rechnung~~ **Entschieden 07.12.2026:** exakt **„Umsatzsteuerbefreit – Kleinunternehmer gemäß § 6 Abs. 1 Z 27 UStG.“** – feste Konstante (kein Theme-/Übersetzungstext), gleich auf Preisangabe (statt „inkl. USt.“) und Rechnung (5.8); Test prüft den exakten Wortlaut.
- ~~5.4: Lieferland-Regel und Länder außerhalb der EU~~ **Entschieden 08.12.2026:** Downloads nach Rechnungsland; Dienstleistungen mit Schalter „elektronisch erbracht“ je Produkt (an → Rechnungsland, aus → Sitz des Shops); **v1 nur EU-27** (CH/LI später); Kleinunternehmer und OSS schließen sich aus.
- ~~5.5: Altersbeschränkte Waren~~ **Entschieden 03.12.2026:** Altersbestätigung per **Checkbox** reicht im CMS (nicht vorausgewählt, mit Zeitstempel). Eine Zustellung mit Altersprüfung ist **Betreiberpflicht** und wird im Katalog und in der Betreiber-Checkliste als solche markiert; das CMS bietet optional eine Versandart mit dem Hinweis „Zustellung nur an Erwachsene“.
- ~~5.5: Vorkasse – wie lange wird eine unbezahlte Bestellung reserviert?~~ **Entschieden 08.12.2026:** **nie automatisch stornieren**; nach 14 Tagen meldet „Zu erledigen“ die offene Bestellung, der Admin storniert per Klick. Keine Reservierung – das Lager sinkt erst bei Zahlung. Außerdem entschieden: USt auf Versandkosten nach Entgelten (Aufteilung nach Warenwert), kein Gutscheinfeld in 5.5.
- ~~5.6: Download-Links – Gültigkeit und Anzahl~~ **Entschieden 08.12.2026:** **30 Tage, 10 Abrufe**; Bestätigung bei Vorkasse sofort, bei Stripe nach Zahlungseingang; Gewährleistungshinweis im PDF als offizielles JPG der Kommission.
- ~~5.8: Zahlung auf stornierte Bestellung (offen aus 1.1)~~ **Entschieden 09.12.2026:** **Admin-Aufgabe + Button „Zahlung erstatten“**, keine automatische Erstattung. Außerdem entschieden: Rechnung bei Waren mit „Als versendet markieren“, bei Downloads/Dienstleistungen bei Zahlung; Rechnung und Korrektur per Mail mit PDF-Anhang.
- ~~5.9: Kundenkonto~~ **Entschieden 03.12.2026:** **Kundenkonto in v1** (mit `mod_users`, Rolle `customer`, Login unter `/konto`: Bestellungen, Rechnungen, Downloads, Daten ändern, Konto löschen). Gastbestellung bleibt Standard; das Konto ist ein Angebot, keine Pflicht. **Ergänzt 09.12.2026:** Selbstregistrierung nur mit E-Mail (Link bestätigt die Adresse), Konto zeigt alle Bestellungen zur E-Mail inkl. früherer Gastbestellungen; „Konto löschen“ löscht nur den Zugang. Anonymisierung lässt Belege unverändert (nach 7 Jahren ab Ende des Ausstellungsjahres bereinigt ein Lazy-Job den Empfänger) und ist gesperrt, solange Vorgänge offen sind.
