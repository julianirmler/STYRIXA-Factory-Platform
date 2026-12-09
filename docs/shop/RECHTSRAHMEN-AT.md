# Rechtsrahmen STYRIXA Shop (Österreich + EU) – Anforderungskatalog

Stand: 09.12.2026 (Abnahme 5.10: jede ID geprüft durch `TestComplianceCatalogue`) · Grundlage für Phase 5 (`docs/UMSETZUNGSPLAN.md`). Jede Anforderung hat eine ID (`R-…`), auf die Sessions und Tests verweisen.

**Wichtig:** Diese Liste übersetzt die öffentlichen Informationen von WKO und USP in Software-Anforderungen. Sie ist **keine Rechtsberatung**. Inhalte (AGB, Datenschutzerklärung, Steuerfragen) verantwortet der Shop-Betreiber; das CMS stellt die Funktionen bereit und erzwingt, dass Pflichtangaben vorhanden sind.

**Rahmen (Entscheidungen 25.11.2026):** Verkauf an Verbraucher in **Österreich und der EU** · Produktarten **Waren, Downloads, Dienstleistungen** · **altersbeschränkte Waren** (z. B. Wein) möglich · gesetzliche Muster (Widerrufsbelehrung, Muster-Widerrufsformular) **vorbefüllt**.

## 1. Impressum und Offenlegung

| ID | Anforderung | Umsetzung im CMS |
|---|---|---|
| R-IMP-1 | Pflichtangaben nach § 5 ECG, § 14 UGB, § 63 GewO und Offenlegung nach § 25 MedienG | Settings „Betreiberangaben“ (Firma, Rechtsform, Anschrift der Niederlassung, Telefon, E-Mail, Firmenbuchnummer/-gericht, UID, GISA-Zahl, Kammer/Berufsverband, Aufsichtsbehörde, Medieninhaber, Unternehmensgegenstand); daraus erzeugte Seite „Impressum“, direkt auf der eigenen Website (nicht nur verlinkt) · ✅ 5.1: `TestR_IMP_1_CheckOperator`, `TestR_IMP_1_ImprintPage`, `TestR_IMP_1_LegalFormOnce` |
| R-IMP-2 | Impressum von jeder Seite erreichbar | fester Footer-Link in jedem Theme (Pflicht-Hook) · ✅ 5.1: `TestR_IMP_2_FooterHook`, `TestR_IMP_2_SiteLegalLinks` |
| R-IMP-3 | Firmenangaben auch in geschäftlichen E-Mails (UGB) | Footer aller Shop-Mails aus R-IMP-1 · ✅ 5.1: Textblock `core.OperatorFooter` (`TestR_IMP_3_OperatorFooter`); 5.6: in Bestell- und Download-Mails und im PDF (`TestR_IMP_3_OperatorFooterInMail`) |
| R-IMP-4 | **Kein** Hinweis/Link auf die EU-OS-Plattform (seit 20.07.2025 abgeschafft) | Test: kein `ec.europa.eu/consumers/odr` in Templates, Mails, Mustertexten · ✅ 5.1: `TestR_IMP_4_NoODRLink` |
| R-IMP-5 | Alternative Streitbeilegung (AStG): Angabe, ob der Betreiber an AS-Verfahren teilnimmt, plus E-Mail für Beschwerden | Settings-Feld; Ausgabe in Impressum und AGB-Hinweis · ✅ 5.1: `TestR_IMP_5_ADR` (Impressum); Hinweis in den AGB = **Betreiberpflicht** (AGB-Inhalt vom Betreiber) |

## 2. Informationen vor der Bestellung (§ 4 FAGG)

| ID | Anforderung | Umsetzung |
|---|---|---|
| R-INF-1 | wesentliche Merkmale, Identität, Anschrift, **Telefon und E-Mail** | Produktseite + Pflichtseiten + Impressum · ✅ 5.3: Produktseite mit Titel, Marke, Kurztext, Beschreibung, Varianten, Bildern; Identität/Kontakt über Impressum-Link im Pflicht-Hook (`TestR_INF_1_ProductCharacteristics`) |
| R-INF-2 | Gesamtpreis inkl. Steuern und aller Nebenkosten | Preisanzeige (R-PRE), Versandkosten vor dem Checkout · ✅ 5.10: Versandkosten im Warenkorb, Gesamtpreis = Waren + Versand inkl. USt unmittelbar vor dem Button, keine weiteren Kosten (`TestR_INF_2_TotalPriceAllCosts`; Einzelheiten R-PRE-1, R-BST-1/2, R-PRE-5) |
| R-INF-3 | Zahlungs-, Liefer- und Leistungsbedingungen, **Lieferfrist** | Seite „Versand & Zahlung“, Lieferzeit je Produkt · ✅ 5.10: Pflichtseite „Versand & Zahlung“ sperrt unveröffentlicht die Kasse, Lieferzeit und Link auf der Produktseite, Lieferzeit in der Zusammenfassung vor dem Button (`TestR_INF_3_TermsAndDeliveryTime`). **Betreiberpflicht:** Inhalt der Seite „Versand & Zahlung“ |
| R-INF-4 | Widerrufsbedingungen, Frist, Verfahren, **Muster-Widerrufsformular**, Hinweis auf Bestehen und Platzierung der **Online-Widerrufsfunktion** (§ 13a) | vorbefüllte Seite „Widerrufsbelehrung“ inkl. Formular, Textbaustein zum Widerrufsbutton · ✅ 5.1: `TestR_INF_4_WithdrawalTemplate` (Wortlaut FAGG Anhang I, Fassung BGBl. I Nr. 59/2026) |
| R-INF-5 | ggf. Rücksendekosten; Hinweis, wenn Ware nicht per Post rücksendbar ist (Höhe angeben) | Setting „Rücksendekosten trägt“; Produktfeld „Speditionsware“ mit Kostenangabe · 5.2: Produktfeld mit Pflicht-Kostenangabe (`TestR_INF_5_FreightNeedsReturnCost`); Ausgabe auf der Produktseite mit 5.3 · ✅ 5.3: Hinweis „Speditionsware … Kosten der Rücksendung betragen höchstens …“ mit Link auf die Widerrufsbelehrung (`TestR_INF_5_FreightNotice`) |
| R-INF-6 | ggf. Hinweis auf Verlust des Widerrufsrechts (Downloads, Dienstleistungen, ausgenommene Waren) | Produkttyp-abhängiger Hinweis · 5.2: Produktfeld „Ausschluss des Widerrufsrechts“ nach § 18 FAGG je Produkttyp (`TestProductValidate`); Hinweis auf der Produktseite mit 5.3; ob ein Ausschlussgrund zutrifft, ist **Betreiberpflicht** · ✅ 5.3: Hinweise je Produkttyp und Ausschlussgrund (Download Z 11, Dienstleistung Z 1/§ 16, § 18-Gründe; `TestR_INF_6_WithdrawalNotes`) |
| R-INF-7 | Gewährleistung/Garantien mit **EU-Gewährleistungslabel** (seit 27.09.2026, DVO (EU) 2025/1960; § 4 Abs 1 Z 12, 12a FAGG) | siehe R-LBL-1, siehe R-LBL-2, siehe R-LBL-3, siehe R-LBL-4 (Prüftests dort) |
| R-INF-8 | AGB vor der Bestellung abrufbar und akzeptiert | Pflichtseite „AGB“ (Inhalt vom Betreiber), Checkbox im Checkout · ✅ 5.5: `TestR_INF_8_TermsRequired` |

## 3. Preisangaben

| ID | Anforderung | Umsetzung |
|---|---|---|
| R-PRE-1 | Bruttopreise „inkl. USt.“, Versandkosten-Hinweis mit Link | Produkt-, Katalog-, Warenkorbseite · ✅ 5.3 Produkt- und Katalogseite: feste Texte „inkl. USt.“ und „zzgl. Versand“ (Link auf „Versand & Zahlung“, nur bei Waren) über den Pflicht-Hook `stx:price` (`TestR_PRE_1_PriceNote`); Warenkorb mit 5.5 |
| R-PRE-2 | Grundpreis (Preis je Mengeneinheit) wo vorgeschrieben | Produktfelder Inhalt/Einheit (vorhanden), Anzeige · ✅ 5.3: Grundpreis je 1 kg / 1 l / 1 m / 1 m² / 1 m³ / 1 Stück, kaufmännisch gerundet, ohne float (`TestR_PRE_2_BasePrice`) |
| R-PRE-3 | Preisermäßigung mit niedrigstem Preis der letzten **30 Tage** (§ 9a PrAG) | Preisverlauf (vorhanden), Anzeige neben Streichpreis · ✅ 5.3: nur bei Streichpreis; Referenz = niedrigster Preis in den 30 Tagen vor Beginn des aktuellen Preises, ohne früheren Preis bzw. nach ≥ 30 Tagen unverändert = aktueller Preis (`TestR_PRE_3_Lowest30`). **Betreiberpflicht:** Streichpreis zusammen mit der Preissenkung setzen (ein später ergänzter Streichpreis ohne Preisänderung ist keine Ermäßigung) |
| R-PRE-4 | Kleinunternehmerregelung: keine USt ausweisen, Hinweis auf Steuerbefreiung | Setting; Preis- und Rechnungstexte passen sich an · Wortlaut (Konstante): „Umsatzsteuerbefreit – Kleinunternehmer gemäß § 6 Abs. 1 Z 27 UStG.“ · ✅ 5.3: Konstante statt „inkl. USt.“ auf Produkt- und Katalogseite (`TestR_PRE_4_SmallBusiness`); Rechnung mit 5.8 |
| R-PRE-5 | keine Zuschläge für Zahlungsmittel über den Kosten (ZaDiG 2018) | Shop bietet **keine** Zahlungsgebühren an · ✅ 5.5: `TestR_PRE_5_NoPaymentSurcharge` |
| R-PRE-6 | Bewertungen: Angabe, ob echte Käufer sichergestellt sind (UWG) | v1 ohne Bewertungsfunktion – nichts umzusetzen; bei späterem Ausbau Pflicht. **Betreiberpflicht:** wer Bewertungen über fremde Dienste oder Inhalte einbindet, gibt an, ob und wie echte Käufer sichergestellt sind |

## 4. Bestellvorgang (§ 8 FAGG, KSchG)

| ID | Anforderung | Umsetzung |
|---|---|---|
| R-BST-1 | Lieferbeschränkungen und akzeptierte Zahlungsmittel **spätestens zu Beginn** des Bestellvorgangs | Hinweisblock im Warenkorb (Liefergebiete, Zahlungsarten) · ✅ 5.5: `TestR_BST_1_CartShowsAreasAndPayments` |
| R-BST-2 | **unmittelbar vor** dem Bestellbutton: Merkmale, Gesamtpreis inkl. Steuern und Versand, ggf. Laufzeit – hervorgehoben, **nicht nur per Link** | Zusammenfassung direkt über dem Button · ✅ 5.5: `TestR_BST_2_SummaryDirectlyAboveButton` (keine Laufzeiten/Abos im Shop) |
| R-BST-3 | Button gut lesbar **„zahlungspflichtig bestellen“** – sonst ist der Verbraucher nicht gebunden | fester Text, Test · ✅ 5.5: `TestR_BST_3_ButtonText` |
| R-BST-4 | **keine vorausgewählten** Zusatzleistungen; Extrazahlungen nur per ausdrücklicher Zustimmung (§ 6c KSchG) | alle Checkboxen leer; Test · ✅ 5.5: `TestR_BST_4_NoPreselectedCheckbox` |
| R-BST-5 | Geoblocking-VO: Kunden aus allen EU-Ländern dürfen zu gleichen Bedingungen bestellen; Einschränkung nur der **Lieferadresse** zulässig | Rechnungsadresse EU-weit; Liefergebiete konfigurierbar; keine Texte „nur für Kunden aus Österreich“ · ✅ 5.5: `TestR_BST_5_BillingAllEU` |
| R-BST-6 | Downloads: ausdrückliche Zustimmung zur sofortigen Bereitstellung **und** Bestätigung der Kenntnis vom Verlust des Widerrufsrechts | zwei aktive Checkboxen nur bei Downloads, Zeitstempel speichern · ✅ 5.5: `TestR_BST_6_DownloadConsents` |
| R-BST-7 | Dienstleistungen mit Beginn in der Widerrufsfrist: ausdrückliches Verlangen **und** Kenntnisbestätigung (anteilige Zahlung bei Widerruf) | zwei aktive Checkboxen, Zeitstempel · ✅ 5.5: `TestR_BST_7_ServiceConsents` |
| R-BST-8 | Altersbeschränkte Waren: Altersbestätigung des Käufers | Checkbox „mindestens 16/18 Jahre“ je höchster Altersgrenze im Warenkorb, Vermerk auf Lieferschein · ✅ 5.5: `TestR_BST_8_AgeConfirmation`; Zustellung mit Altersprüfung = **Betreiberpflicht** (Versandart „Zustellung nur an Erwachsene“) |
| R-BST-9 | Kontakt zu bestehenden Verträgen nicht über Mehrwertnummer (§ 6b KSchG) | Hinweis in den Settings, Validierung der Telefonnummer (keine 0900/0930/0939) · ✅ 5.5: `TestR_BST_9_NoPremiumPhone` (seit 5.1) |

## 5. Bestätigung auf dauerhaftem Datenträger (§ 7 Abs 3 FAGG)

| ID | Anforderung | Umsetzung |
|---|---|---|
| R-BEST-1 | Vertragsbestätigung mit **allen vorvertraglichen Informationen**, spätestens bei Lieferung | Bestellmail mit PDF „Vertragsunterlagen“ (Bestellung, AGB, Widerrufsbelehrung, Muster-Widerrufsformular, Labels) · ✅ 5.6: Rechtstexte in der Fassung der Bestellung, Vorkasse sofort, Stripe nach Zahlung (`TestR_BEST_1_ConfirmationDocuments`, `TestOutboxStripeAfterPayment`) |
| R-BEST-2 | bei Downloads/Dienstleistungen die abgegebenen Zustimmungen in der Bestätigung | ✅ 5.6: Abschnitt im PDF mit Wortlaut und Zeitstempel (`TestR_BEST_2_ConsentsInConfirmation`) |
| R-BEST-3 | Gewährleistungs- (und ggf. Garantie-)Label auch in der Bestellmail | ✅ 5.6: farbig im PDF-Anhang (offizielles JPG bzw. Browser-JPEG des Labels, QR ≥ 2 cm) mit Links (`TestR_BEST_3_LabelsInConfirmation`) |

## 6. Widerrufsrecht und Widerrufsbutton (§§ 11, 13a FAGG; gilt seit 01.10.2026, bei Ausrichtung auf andere EU-Länder seit 19.06.2026)

| ID | Anforderung | Umsetzung |
|---|---|---|
| R-WID-1 | Funktion **„Vertrag widerrufen“**, hervorgehoben, leicht auffindbar, während der ganzen Frist verfügbar, auf allen Geräten; ein unauffälliger Footer-Link reicht nicht | eigener, hervorgehobener Button im Footer jedes Themes (Pflicht-Hook) + Link in jeder Bestellmail + im Kundenkonto · ✅ 5.7: Seite auch bei gesperrter Kasse, Link in der Bestellmail (`TestR_WID_1_LinkInMailAndPage`, `TestR_IMP_2_FooterHook`); ✅ 5.9: Link in jeder Bestellung im Kundenkonto (`TestAccountOrders`) |
| R-WID-2 | **ohne Login** nutzbar (auch Gastbestellungen) | ✅ 5.7: öffentliches Formular (`TestR_WID_2_NoLogin`) |
| R-WID-3 | Pflichtfelder **nur**: Name, Vertragsidentifikation (Bestellnummer), Kommunikationsmittel für die Bestätigung (E-Mail); optional Auswahl der Artikel (Teilwiderruf) und freiwilliger Grund | ✅ 5.7: Formular, Test der Pflichtfelder; Teilwiderruf als Freitext (`TestR_WID_3_OnlyRequiredFields`) |
| R-WID-4 | Bestätigungsschaltfläche **„Widerruf bestätigen“** | ✅ 5.7: fester Text (`TestR_WID_4_ButtonText`) |
| R-WID-5 | **unverzügliche Eingangsbestätigung** auf dauerhaftem Datenträger mit Erklärung, **Datum und Uhrzeit** – neutral formuliert, auch wenn der Widerruf später unwirksam ist | Mail sofort (nicht als später Job), Anzeige auf der Seite, Eintrag in der DB · ✅ 5.7: nach der Antwort derselben Anfrage, MEZ/MESZ, Rate-Limit ohne Abweisung (`TestR_WID_5_ImmediateNeutralReceipt`, `TestWithdrawRateLimit`) |
| R-WID-6 | Widerrufsfrist 14 Tage; fehlt Button oder Belehrung, verlängert sie sich um 12 Monate | vorbefüllte Belehrung + Readiness-Check (R-SYS-1) · ✅ 5.7 (`TestR_WID_6_DeadlinePrerequisites`) |
| R-WID-7 | Rückzahlung, Rücksendekosten, Prüfung | Admin-Posteingang „Widerrufe“ mit Status (eingegangen → berechtigt/unwirksam → erstattet), Mitteilung an Kunden, Erstattung per Klick (Stripe) · ✅ 5.7: Posteingang, Status, Mitteilung (`TestR_WID_7_AdminInbox`); ✅ 5.8: Erstattung je Position in der Bestellung über Stripe (idempotent, „Erneut versuchen“) oder erfasst, Widerruf bei Vollerstattung „erstattet“ (`TestR_WID_7_RefundByClick`). **Betreiberpflicht:** Frist von 14 Tagen einhalten, Rücksendung bzw. Nachweis bei Waren prüfen |

## 7. Gewährleistungs- und Garantielabel (DVO (EU) 2025/1960, seit 27.09.2026)

| ID | Anforderung | Umsetzung |
|---|---|---|
| R-LBL-1 | Gewährleistungslabel: unveränderte **farbige** EU-Grafik mit QR-Code, in allen Shop-Sprachen, an zentraler gut sichtbarer Stelle | offizielle deutsche Fassung vendort (Quelle: EU-Kommission), Ausgabe auf Produkt- und Infoseite; Variante für Gebrauchtwaren · ✅ 5.3: offizielle farbige deutsche Fassung vendort (`internal/modules/shop/assets/eu-label/VENDOR.md`), unverändert unter `/shop/gewaehrleistung` mit Link auf `europa.eu/youreurope/garantien`; zentral im Pflicht-Hook `stx:foot` („Ihre gesetzlichen Gewährleistungsrechte“) und auf jeder Warenseite (`TestR_LBL_1_GuaranteeNotice`). Ein Hinweis deckt neue und gebrauchte Waren ab; Shop-Sprache nur Deutsch |
| R-LBL-2 | Garantielabel nur bei kostenloser Herstellergarantie > 2 Jahre (vom Hersteller mitgeteilt); anpassbar nur Dauer, Marke, Modell | Produktfelder; Ausgabe auf Produktseite **und** unmittelbar vor der Bestellung · 5.2: Felder mit Prüfung (Halbjahresschritte, Marke + Modell ab 25 Monaten, nur Waren; `TestR_LBL_2_WarrantyLabelOnlyAbove24Months`); Ausgabe mit 5.3/5.5; dass die Garantie kostenlos ist, bestätigt der **Betreiber** · ✅ 5.3 Produktseite: verschachtelte Anzeige, volle Grafik beim ersten Klick (`<details>`, ohne JS), nur „XX“/Marke/Modell ausgefüllt, Inter eingebettet, Pflicht-Link zur Haltbarkeitsgarantie (`TestR_LBL_2_WarrantyLabel`, `TestLabelTemplates`); Kasse mit 5.5 |
| R-LBL-3 | beide Labels in der Bestellmail | ✅ 5.6: siehe R-BEST-3; Mailtext mit beiden Pflicht-Links (`TestR_LBL_3_LabelsInMail`) |
| R-LBL-4 | Downloads/Dienstleistungen: Gewährleistungsinformation ohne Label | Textbaustein · ✅ 5.3: Textbaustein VGG (Download) bzw. gesetzliche Gewährleistung (Dienstleistung), kein Label (`TestR_LBL_4_DigitalServiceNoLabel`) |

## 8. Lieferung, Steuern, Rechnung

| ID | Anforderung | Umsetzung |
|---|---|---|
| R-LIE-1 | Lieferung ohne Vereinbarung binnen **30 Tagen** (§ 7a KSchG); Gefahr geht erst mit Übergabe an den Verbraucher über (§ 7b KSchG) | Lieferzeit je Produkt (max. 30 Tage ohne Vereinbarung), AGB-Hinweis vom Betreiber · ✅ 5.2: Produktfeld 1–30 Tage, im Admin und per DB-CHECK erzwungen (`TestR_LIE_1_DeliveryDaysMax30`); Gefahrübergang/AGB-Hinweis = **Betreiberpflicht** |
| R-STE-1 | EU-Fernverkauf: über **10.000 €** EU-weit Besteuerung im Bestimmungsland (OSS) | Setting „OSS aktiv“; Steuersätze je EU-Land mit Gültigkeit; Satz nach Lieferland · ✅ 5.4: Sätze aller 27 Länder mit Gültigkeit, pflegbar ohne Überschreiben (`TestR_STE_1_RatesAllEU`, `TestR_STE_1_RateMaintenance`); Satz nach Leistungsort mit OSS, sonst Sitz; Downloads/elektronische Dienstleistungen nach Rechnungsland (`TestR_STE_1_TaxMatrix`, `TestR_STE_1_SupplyCountry`, `TestR_STE_1_ElectronicOnlyServices`); einheitliche Bruttopreise (`TestR_STE_1_UniformGross`); Schwellen-Anzeige, Kleinunternehmer ⊕ OSS, nur EU, fehlende Sätze sperren die Kasse (`TestR_STE_1_AdminAndReadiness`). **Betreiberpflicht:** Startwerte und Zuordnung der Klassen je Land prüfen, OSS-Registrierung und Schalter, Nachweis des Kundenwohnsitzes bei elektronischen Leistungen, Leistungsort-Sonderfälle bei Dienstleistungen |
| R-STE-2 | OSS-Meldung | Export je Quartal (Land × Steuersatz × Netto/USt) als CSV · ✅ 5.4: `/admin/shop/taxes/oss.csv` nach Zahlungseingang, Quartal in Wiener Zeit, Dezimalkomma, `EL` für Griechenland (`TestR_STE_2_OSSExport`); ✅ 5.8: Erstattungen mindern Zeile bzw. Abschnitt „Berichtigungen früherer Zeiträume“, ebenso die Schwelle (`TestR_STE_2_OSSRefunds`). **Betreiberpflicht:** Meldung in FinanzOnline abgeben, Berichtigungen in der Meldung des laufenden Zeitraums angeben |
| R-RE-1 | Rechnung mit Pflichtangaben nach UStG, fortlaufende Nummer | ✅ 5.8: Rechnung bei Versand bzw. Zahlung (Downloads/Dienstleistungen), Pflichtangaben § 11 UStG mit Leistungsdatum je Position, USt je Satz und Land, OSS-Hinweis, Kleinunternehmer-Konstante; lückenlose Nummern je Jahr; Rechnungskorrektur mit Verweis bei Erstattung (`TestR_RE_1_InvoiceMandatoryFields`, `TestR_RE_1_NumbersGapless`, `TestR_RE_1_InvoiceAtShippingAndPayment`, `TestR_RE_1_CreditNotePartial`). **Betreiberpflicht:** bei Dienstleistungen mit abweichendem Leistungszeitraum und bei Rechnungen über 10.000 € brutto an Unternehmer (UID des Empfängers) prüfen |
| R-RE-2 | Aufbewahrung 7 Jahre (BAO) | Kundendaten anonymisieren, Rechnungen behalten (R-DSG-3) · ✅ 5.8: Beleg-Snapshot in der DB, PDF nicht öffentlich im Datenordner (0600), aus dem Snapshot identisch wiederherstellbar, kein Lösch-Pfad (`TestR_RE_2_InvoiceStoredAndRestorable`); ✅ 5.9: Anonymisierung lässt Belege unverändert, nach Ablauf der Frist (7 Jahre ab Ende des Ausstellungsjahres) bereinigt der Lazy-Job `shop.retention` den Empfänger im Snapshot und löscht das PDF (`TestR_DSG_3_InvoiceRetention`). **Betreiberpflicht:** Datensicherung des Datenordners; Belege nicht anonymisierter Kunden nach Fristablauf über Auskunft/Anonymisierung bereinigen |

## 9. Datenschutz und Barrierefreiheit

| ID | Anforderung | Umsetzung |
|---|---|---|
| R-DSG-1 | DSGVO/TKG: keine nicht notwendigen Cookies ohne Einwilligung | Shop nutzt nur ein technisch notwendiges Warenkorb-Cookie, kein Tracking → kein Banner · ✅ 5.5: `TestR_DSG_1_OnlyNecessaryCookies` (Warenkorb- und CSRF-Cookie erst mit dem Warenkorb); ✅ 5.9: Kundenkonto setzt nur `stx_csrf` und das Sitzungs-Cookie `stx_konto` (`TestR_DSG_1_AccountCookiesNecessary`) |
| R-DSG-2 | Datenschutzerklärung | Pflichtseite (Inhalt Betreiber), Textbausteine zu Stripe und Versand · ✅ 5.9: Admin „Datenschutz“ zeigt Bausteine aller Module zum Kopieren – technisch notwendige Cookies (Kern), Bestellungen, Stripe, Vorkasse, Versand, Widerruf, Kundenkonto (Shop), Google Analytics nur mit gültiger Mess-ID (SEO); Link aus dem Pflichtseiten-Register (`TestR_DSG_2_PrivacyAdminSnippets`, `TestR_DSG_2_PrivacySnippets`, `TestR_DSG_2_AnalyticsSnippet`). **Betreiberpflicht:** Datenschutzerklärung aus den Bausteinen erstellen, Versanddienstleister benennen, rechtlich prüfen |
| R-DSG-3 | Auskunft und Löschung | Admin: Kundendaten exportieren (JSON), anonymisieren unter Wahrung der 7-Jahres-Aufbewahrung · ✅ 5.9: `/admin/datenschutz` (nur Admin): JSON-Auskunft je E-Mail (Bestellungen mit Adressen, Positionen, Zustimmungen, Rechtstext-Fassungen, Verlauf, Belegen, Erstattungen, Mails, Downloads; Widerrufe; Konto; Aktivität), E-Mail nur im POST-Body, nie im Log (`TestR_DSG_3_ExportJSON`, `TestR_DSG_3_AdminExport`, `TestR_DSG_3_UsersActivity`); Anonymisieren mit Bestätigung in einer Transaktion – Name, Anschrift, E-Mail, Sendungsnummer, Download-Links, ungesendete Mails, Kundenkonto weg, Belege/Beträge/Steuern/Zustimmungen bleiben (`TestR_DSG_3_Anonymize`, `TestR_DSG_3_AdminAnonymize`); gesperrt bei offenen Bestellungen, Erstattungen oder Widerrufen (`TestR_DSG_3_AnonymizeBlocked`); Aufbewahrungsfrist der Belege siehe R-RE-2 (`TestR_DSG_3_InvoiceRetention`). Optionales Kundenkonto mit `mod_users` unter `/konto` (Bestellungen, Rechnungen, Downloads, Daten ändern, Konto löschen). **Betreiberpflicht:** Anfragen binnen eines Monats beantworten, Identität des Anfragenden prüfen, Daten bei Stripe und Versanddienstleistern dort löschen bzw. anfragen, Datensicherungen berücksichtigen |
| R-BAR-1 | BaFG: Webshops müssen barrierefrei sein, **außer** der Betreiber ist ein Kleinstunternehmen (< 10 Mitarbeiter, ≤ 2 Mio. € Umsatz oder Bilanzsumme) | Checkout/Shop-Seiten immer WCAG 2.1 AA (Standard für alle); Setting „Kleinstunternehmen: nein“ → Pflichtseite „Barrierefreiheit“ · ✅ 5.9: Kern-Shop- und Konto-Templates: jedes Feld mit Label, Fehlermeldung `role="alert"` mit Fokus, betroffene Felder mit `aria-invalid` + `aria-describedby` (auch Kasse Schritt 1), kein positiver `tabindex`, keine vorausgewählten Checkboxen, sichtbarer `:focus-visible`-Rahmen, Klickflächen ≥ 44 px (`TestR_BAR_1_ShopTemplatesAccessible`, `TestR_BAR_1_AccountTemplatesAccessible`). **Betreiberpflicht:** eigene Themes und Inhalte barrierefrei halten, Barrierefreiheitserklärung pflegen |

## 10. System-Absicherung

| ID | Anforderung | Umsetzung |
|---|---|---|
| R-SYS-1 | Kein Verkauf, solange Pflichtangaben fehlen | **Shop-Bereitschaftsprüfung**: Checkout gesperrt (Hinweis im Admin), bis Betreiberangaben, Pflichtseiten (Impressum, AGB, Widerrufsbelehrung, Datenschutz, Versand & Zahlung, ggf. Barrierefreiheit), Liefergebiete, Steuer-Setup und mindestens eine Zahlungsart vollständig sind · ✅ 5.1: `TestR_SYS_1_Readiness`, `TestR_SYS_1_CheckoutLocked` (Vorkasse als Zahlungsart ab 5.5) |
| R-SYS-2 | Änderungen an Rechtstexten nachvollziehbar | Versionen der Pflichtseiten; jede Bestellung speichert die Versions-IDs, die der Kunde gesehen hat · ✅ 5.1 (Versionen): `TestR_SYS_2_LegalVersions`; ✅ 5.5 (Snapshot): `TestR_SYS_2_OrderSnapshot` |
| R-SYS-3 | Hinweis im Admin | „Rechts- und Steuerwerte sind vom Betreiber zu prüfen; keine Rechtsberatung“ · ✅ 5.1: `TestR_SYS_3_AdminLegal`, `TestR_SYS_1_CheckoutLocked` (Shop-Admin) |

## Betreiber-Checkliste (nicht Software – vor dem Livegang vom Shop-Betreiber zu erledigen)

Kunden-Fassung mit allen Betreiberpflichten aus den Tabellen und den Testbestellungen: [`docs/kunden/SHOP-CHECKLISTE.md`](../kunden/SHOP-CHECKLISTE.md).

- Gewerbeberechtigung, GISA-Zahl, Firmenbuch, UID
- AGB und Datenschutzerklärung erstellen bzw. prüfen lassen (z. B. WKO-Muster)
- Verpackungen lizenzieren (Verpackungsverordnung; ab 12.08.2026 zusätzlich EU-Verpackungsverordnung PPWR); ggf. Elektro-/Batterie-Pflichten
- Steuern mit Steuerberatung klären: OSS-Registrierung, Kleinunternehmerregelung, Registrierkassen-/Belegpflicht; Startwerte der Steuersätze je Land und die Steuerklasse jedes Produkts prüfen; vierteljährliche OSS-Meldung aus dem CSV-Export abgeben
- Jugendschutz: Altersgrenzen je Produkt prüfen, Versand mit Altersprüfung beim Zusteller beauftragen
- Impressum-Angaben, AStG-Hinweis in den AGB, AGB, Datenschutzerklärung, Versand & Zahlung und Barrierefreiheitserklärung inhaltlich prüfen; die vorbefüllte Widerrufsbelehrung an das eigene Angebot anpassen und veröffentlichen
- BaFG: Kleinstunternehmen ja/nein prüfen
- Stripe-Konto, Zahlarten (EPS, Klarna, PayPal) freischalten
- Rechnungen: bei Dienstleistungen mit abweichendem Leistungszeitraum die Rechnung prüfen; Datenordner (Rechnungs-PDFs, Datenbank) regelmäßig sichern und 7 Jahre aufbewahren
- DSGVO: Datenschutzerklärung aus den Textbausteinen (Admin „Datenschutz“) erstellen; Auskunfts- und Löschanfragen binnen eines Monats beantworten, Identität prüfen; Daten bei Stripe und Versanddienstleistern dort löschen bzw. anfragen; Datensicherungen berücksichtigen

## Quellen

- USP: [Rechtliche Pflichten für Onlineshops](https://www.usp.gv.at/themen/betrieb-und-umwelt/laufender-betrieb/weitere-informationen-laufender-betrieb/e-commerce-kompetenz/anleitungen-um-einen-online-shop-aufzubauen/rechtliche-pflichten-fuer-onlineshops.html)
- WKO: [Webshops – die wesentlichen Bestimmungen (Verbraucherrechte)](https://www.wko.at/internetrecht/webshops-die-wesentlichen-bestimmungen-verbraucherrechte)
- WKO NÖ: [Widerrufsbutton und Gewährleistungs-/Garantielabel](https://www.wko.at/noe/e-commerce/e-commerce-rechtsfrage-22-widerrufsbutton)
- WKO: [Widerrufsbutton im Webshop](https://www.wko.at/internetrecht/e-commerce-widerrufsbutton-webshop) · RIS: [BGBl. I Nr. 59/2026 (VerbRÄG 2026)](https://ris.bka.gv.at/Dokumente/BgblAuth/BGBLA_2026_I_59/BGBLA_2026_I_59.pdf)
- WKO: [Alternative Streitbeilegung / OS-Plattform](https://www.wko.at/internetrecht/alternative-streitbeilegung)
- WKO: [Impressum und Pflichtangaben im E-Commerce](https://www.wko.at/internetrecht/informationspflichten-nach-dem-e-commerce-gesetz--dem-unte)
- WKO: [Barrierefreiheitsgesetz im E-Commerce – FAQ](https://www.wko.at/internetrecht/barrierefreiheitsgesetz-im-e-commerce-faq)
- WKO NÖ: [Umweltrechtliche Aspekte im Versandhandel](https://www.wko.at/noe/e-commerce/umweltrechtliche-aspekte-im-versandhandel)
