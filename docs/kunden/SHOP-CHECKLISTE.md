# Shop-Checkliste für Betreiberinnen und Betreiber

Stand: 12.12.2026 · gilt für STYRIXA CMS ab Version 0.5 mit dem Modul **Shop**.

Das CMS sorgt dafür, dass Ihr Shop die gesetzlichen Pflichten für den Verkauf an Verbraucher in Österreich und der EU **technisch** erfüllt: Pflichtangaben, Bestellbutton „zahlungspflichtig bestellen“, Widerrufsbutton, Bestätigung mit Vertragsunterlagen, Rechnungen, OSS-Export und mehr. Solange Pflichtangaben fehlen, bleibt die Kasse gesperrt – die Liste der offenen Punkte sehen Sie im Admin unter **Rechtliches** und auf der **Übersicht** („Zu erledigen“).

Einiges kann keine Software für Sie erledigen. Diese Liste nennt alles, was **Sie** vor dem Livegang und im laufenden Betrieb tun müssen.

> **Wichtig:** Steuer- und Rechtswerte sind vom Betreiber zu prüfen; STYRIXA leistet keine Rechts- oder Steuerberatung. Lassen Sie AGB, Datenschutzerklärung und Steuerfragen von einer Fachperson (z. B. WKO, Steuerberatung, Rechtsanwalt) prüfen.

## 1. Vor dem Livegang

### Unternehmen und Gewerbe

- [ ] Gewerbeberechtigung vorhanden, GISA-Zahl, Firmenbuchnummer (falls eingetragen) und UID bekannt
- [ ] **Rechtliches → Betreiberangaben** vollständig ausgefüllt (Firma, Rechtsform, Anschrift, Telefon, E-Mail, Firmenbuch, UID, Kammer, Aufsichtsbehörde, Unternehmensgegenstand, Medieninhaber); das Impressum entsteht daraus automatisch
- [ ] Angabe zur **alternativen Streitbeilegung** (Teilnahme ja/nein, Stelle) gemacht – und denselben Hinweis in Ihre AGB übernommen
- [ ] Telefonnummer ist keine Mehrwertnummer (0900/0930/0939 lehnt das CMS ab)
- [ ] Schalter **Kleinunternehmer** und **Kleinstunternehmen** (Barrierefreiheitsgesetz: < 10 Mitarbeiter und ≤ 2 Mio. € Umsatz oder Bilanzsumme) mit Ihrer Steuerberatung bzw. nach den tatsächlichen Zahlen gesetzt

### Rechtstexte (Pflichtseiten)

Das CMS legt die Pflichtseiten auf Wunsch aus Vorlagen an. Den Inhalt verantworten Sie.

- [ ] **AGB** erstellt bzw. geprüft (z. B. nach WKO-Muster), inkl. Hinweis auf alternative Streitbeilegung, Gefahrübergang erst bei Übergabe an den Verbraucher (§ 7b KSchG) und Lieferfrist
- [ ] **Widerrufsbelehrung** und **Muster-Widerrufsformular**: die vorbefüllte Fassung (FAGG Anhang I) an Ihr Angebot angepasst – wer die Rücksendekosten trägt, Waren/Downloads/Dienstleistungen – und veröffentlicht
- [ ] **Datenschutzerklärung** aus den Textbausteinen unter **Datenschutz** zusammengestellt, Ihren Versanddienstleister namentlich genannt, rechtlich geprüft
- [ ] **Versand & Zahlung**: Liefergebiete, Versandkosten, Lieferzeiten, Zahlungsarten beschrieben
- [ ] **Barrierefreiheitserklärung** gepflegt (auch als Kleinstunternehmen empfohlen)
- [ ] Alle Pflichtseiten **veröffentlicht** – erst dann gibt die Bereitschaftsprüfung die Kasse frei

### Produkte

- [ ] Je Produkt den richtigen **Typ** (Ware, Download, Dienstleistung) und die richtige **Steuerklasse** (z. B. Normalsatz, Lebensmittel) gewählt
- [ ] **Lieferzeit** je Ware höchstens 30 Tage, sonst gesondert vereinbaren
- [ ] **Altersgrenze** (16/18) bei Alkohol und anderen altersbeschränkten Waren gesetzt
- [ ] **Ausschluss des Widerrufsrechts** nur dort gewählt, wo er nach § 18 FAGG wirklich zutrifft (z. B. verderbliche Ware, entsiegelte Hygieneartikel)
- [ ] **Speditionsware** mit den Kosten der Rücksendung angegeben
- [ ] **Herstellergarantie** nur eintragen, wenn der Hersteller sie **kostenlos** für die ganze Ware über mehr als 2 Jahre gewährt; Dauer, Marke und Modell vom Hersteller übernehmen
- [ ] **Streichpreise** immer zusammen mit der Preissenkung setzen (ein später ergänzter Streichpreis ohne Preisänderung ist keine Ermäßigung; das CMS zeigt den niedrigsten Preis der letzten 30 Tage)
- [ ] Bewertungen: Das CMS hat keine Bewertungsfunktion. Wenn Sie Bewertungen über einen anderen Dienst einbinden, müssen Sie angeben, ob und wie sichergestellt ist, dass sie von echten Käufern stammen

### Steuern

- [ ] Mit der Steuerberatung geklärt: Kleinunternehmerregelung, OSS-Registrierung, Registrierkassen- und Belegpflicht
- [ ] Unter **Shop → Steuern** die vorbefüllten Steuersätze aller EU-Länder und die Zuordnung der Steuerklassen je Land geprüft
- [ ] OSS-Schalter gesetzt, sobald Sie registriert sind bzw. die Schwelle von 10.000 € (Fernverkäufe in andere EU-Länder) erreichen – das CMS zeigt den Stand an, stellt aber **nicht** selbst um
- [ ] Bei elektronisch erbrachten Leistungen (Downloads): Nachweis des Wohnsitzlandes der Kunden aufbewahren; Leistungsort-Sonderfälle bei Dienstleistungen geklärt

### Versand, Zahlung, Jugendschutz

- [ ] Liefergebiete und Versandarten unter **Shop → Einstellungen** angelegt (Rechnungsadressen sind immer aus allen EU-Ländern möglich – Geoblocking-Verordnung)
- [ ] Bei altersbeschränkten Waren eine Versandart **„Zustellung nur an Erwachsene“** angelegt und beim Zusteller die Altersprüfung beauftragt
- [ ] Verpackungen lizenziert (Verpackungsverordnung; seit 12.08.2026 zusätzlich EU-Verpackungsverordnung PPWR); ggf. Elektro- und Batterie-Pflichten erfüllt
- [ ] **Vorkasse**: Kontoinhaber, IBAN und BIC eingetragen
- [ ] **Stripe** (optional): Konto eröffnet, Zahlarten (Karte, EPS, PayPal, Klarna …) im Stripe-Dashboard freigeschaltet, Webhook mit den Ereignissen `checkout.session.*` und `charge.refunded` auf die im Admin angezeigte Adresse eingerichtet
- [ ] E-Mail-Versand unter **Website → E-Mail** eingerichtet und mit einer Testmail geprüft (ohne funktionierenden Versand keine Bestellbestätigungen). Port 587 (STARTTLS) oder 465 (SSL/TLS), wie Ihr Anbieter es angibt
- [ ] **Auf Webspace (CGI):** unter **Website → Zeitgesteuerte Aufgaben (Cron)** einen Cron-Schlüssel erzeugen und beim Hoster einen Cron-Job anlegen, der den angezeigten Befehl alle 5 Minuten ausführt. Ohne Cron scheitern Bestellbestätigungen mit PDF oft am Zeitlimit des Webservers („Zu erledigen“ weist darauf hin)

### Testbestellungen im Stripe-Testmodus

Vor dem Livegang mit Stripe-**Test**-Schlüsseln (`sk_test_…`) je eine Bestellung durchspielen – das CMS zeigt im Testmodus einen Hinweis. Je Bestellung prüfen: Bestätigungsmail mit PDF „Vertragsunterlagen“, Rechnung (bei Waren nach „Als versendet markieren“), Widerruf über „Vertrag widerrufen“ mit sofortiger Eingangsbestätigung, Erstattung per Klick in der Bestellung, Rechnungskorrektur per Mail.

- [ ] Ware nach Österreich (Karte)
- [ ] Ware nach Deutschland mit OSS aktiv (Rechnung mit deutschem Steuersatz und Hinweis „Ort der Leistung“)
- [ ] Download (beide Zustimmungen in der Kasse, Download-Link in der Mail)
- [ ] Dienstleistung (beide Zustimmungen in der Kasse)
- [ ] Wein bzw. Ware ab 18 (Altersbestätigung in der Kasse)
- [ ] Je eine Zahlung mit **EPS** und mit **PayPal** über Stripe
- [ ] Eine Bestellung mit **Vorkasse**: Bankdaten auf der Danke-Seite, im Admin „Zahlung eingegangen“ wählen

Danach die Test-Schlüssel durch die Live-Schlüssel (`sk_live_…`) und das Live-Webhook-Secret ersetzen.

## 2. Im laufenden Betrieb

- [ ] **Widerrufe** (Shop → Widerrufe) laufend bearbeiten: Erstattung binnen 14 Tagen ab Eingang des Widerrufs, bei Waren nach Rücksendung bzw. Nachweis der Absendung
- [ ] **Vorkasse**: offene Bestellungen nach 14 Tagen nachfassen oder stornieren (das CMS meldet sie unter „Zu erledigen“, storniert aber nie selbst)
- [ ] **OSS-Meldung** jedes Quartal aus dem CSV-Export (Shop → Steuern) in FinanzOnline abgeben; Berichtigungen aus Erstattungen in der Meldung des laufenden Zeitraums angeben
- [ ] Rechnungen bei Dienstleistungen mit abweichendem Leistungszeitraum und bei Rechnungen über 10.000 € an Unternehmer (UID des Empfängers) prüfen
- [ ] **Datensicherung** des Datenordners (Datenbank, Rechnungs-PDFs) regelmäßig; Belege 7 Jahre aufbewahren (BAO)
- [ ] **Auskunfts- und Löschanfragen** (Admin → Datenschutz) binnen eines Monats beantworten, Identität der anfragenden Person prüfen; Daten auch bei Stripe und Versanddienstleistern löschen bzw. dort anfragen; Datensicherungen berücksichtigen
- [ ] Nach Ablauf der Aufbewahrungsfrist Belege nicht anonymisierter Kunden über Auskunft/Anonymisierung bereinigen
- [ ] Bei Änderungen an AGB, Widerrufsbelehrung oder Datenschutz eine neue Fassung veröffentlichen – alte Bestellungen behalten die Fassung, die der Kunde gesehen hat
- [ ] Eigene Themes und Inhalte barrierefrei halten (Kontraste, Alternativtexte, Überschriften)

## Grundlage

Die Liste folgt dem Anforderungskatalog [`docs/shop/RECHTSRAHMEN-AT.md`](../shop/RECHTSRAHMEN-AT.md); dort ist zu jeder Anforderung vermerkt, was das CMS erledigt (mit Prüftest) und was als **Betreiberpflicht** bei Ihnen liegt. Quellen: USP, WKO (siehe Katalog).
