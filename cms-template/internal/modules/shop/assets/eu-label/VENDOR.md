# EU-Gewährleistungshinweis und Garantielabel (Session 5.3)

Verbindliche Vorlagen der Durchführungsverordnung (EU) 2025/1960 (harmonisierter Hinweis zur gesetzlichen Gewährleistung, harmonisiertes Label zur gewerblichen Haltbarkeitsgarantie „GARAN“), Pflicht seit 27.09.2026.

**Quelle:** Europäische Kommission, GD Justiz und Verbraucher (DG JUST), Seite „Practical guidelines and High Resolution Vector files of the EU notice and label on product guarantees“ (veröffentlicht 19.03.2026), <https://commission.europa.eu/publications/practical-guidelines-and-high-resolution-vector-files-eu-notice-and-label-product-guarantees_en>. Abgerufen am **07.12.2026**.

| Datei hier | Original im ZIP | ZIP (SHA-256 des ZIP) | SHA-256 der Datei |
|---|---|---|---|
| `gewaehrleistung-de.svg` | `Legal guarantee_notice DE.svg` (farbig) | `SVG.zip` (`6797b40b19af8c26906ef31b8aec3351685b9b6fb4d3d9a3bffa90f14bdf6b84`) | `fd39364dbe42fa775ff55fb9b7aa80c377a5d04219929fef86a8522eed486b1a` |
| `garantielabel.svg` | `GARAN Label_colour.svg` | `GARAN label for website.zip` (`fb38533adc243094a7bfcf3d0545037c681aa5d5210b6d0c7327744921923e93`) | `3414c8366823db39702d2557e614f882b530487ce589e903afdc98b7225e1ab1` |
| `garantielabel-kurz.svg` | `GARAN Label_nested display.svg` (verschachtelte Anzeige) | `GARAN label for website.zip` | `1c1122b25f39333b329e4156b572b65f1f850592df0b061358b9404f43acb994` |
| `gewaehrleistung-de.jpg` (Session 5.6) | `JPG/Legal guarantee_notice_DE.jpg` (farbig, 1654 × 2339 px, RGB, Baseline) | `PNG and JPG.zip` (`93b4ac17c0904a5cddbef51c590a22e23ab817f3ed034e27f3290f7f5bb7178a`), abgerufen am **08.12.2026** von <https://commission.europa.eu/document/download/dbd46ba2-77d2-4a74-ad52-120bc7bf02ea_en?filename=PNG%20and%20JPG.zip> | `a198854c7909dc0262f09c0b6c708972eba8984e10d6002dee3243bf33477954` |

Die Dateien sind **byte-identisch** zum Original (nur umbenannt), damit die Prüfsummen nachprüfbar sind:

```bash
shasum -a 256 internal/modules/shop/assets/eu-label/*.svg internal/modules/shop/assets/eu-label/*.jpg
```

Geprüft beim Übernehmen: keine Skripte, keine Event-Attribute, kein `foreignObject`, keine externen Adressen (nur die SVG-/XLink-Namensräume), keine eingebetteten Rasterbilder. Der Gewährleistungshinweis enthält seinen Text als Pfade (sprachfest), das Garantielabel ist sprachneutral.

## Nutzung

- **Gewährleistungshinweis:** unverändert ausgeliefert unter `/shop/static/eu-label/gewaehrleistung-de.svg` und angezeigt auf `/shop/gewaehrleistung` (Link „Ihre gesetzlichen Gewährleistungsrechte“ im Pflicht-Hook `stx:foot`) – mit klickbarem Link auf dasselbe Ziel wie der QR-Code (`https://europa.eu/youreurope/garantien`). Der Hinweis deckt neue und gebrauchte Waren ab (Text: „Für gebrauchte Waren kann ein kürzerer Zeitraum gelten …“).
- **Garantielabel:** Der Server ersetzt **nur** die drei vorgesehenen Textfelder – „XX“ (Jahre, ganze oder ,5-Schritte), „Brand/ Trademark“ (Marke) und „Model identifier“ (Modellkennung) – mit XML-escapten Produktwerten (`internal/modules/shop/label.go`) und bettet die vendorte Inter-Schrift (`internal/core/admin/static/inter-latin-wght-5.3.0.woff2`, OFL) als `data:`-URI ein, weil ein SVG in `<img>` keine fremden Schriften laden darf. Farben, Abstände, QR-Code und alle Pfade bleiben unverändert. Nur bei sehr langen Werten wird die Schriftgröße dieser Textfelder verkleinert, damit nichts über den Rand läuft.
- **Bestellbestätigung (PDF, Session 5.6):** Der Gewährleistungshinweis wird als `gewaehrleistung-de.jpg` unverändert (Rohdaten per `DCTDecode`, keine Neukodierung) als ganze Seite in die Vertragsunterlagen eingebettet, das ganze Bild verweist auf `https://europa.eu/youreurope/garantien`, darunter steht derselbe Link als Text. Das **Garantielabel** erzeugt der Browser des Admins beim Öffnen des Produkts aus dem ausgefüllten SVG als JPEG (Canvas, 1400 px breit, ADR-001); der Server prüft nur den JPEG-Kopf und das Seitenverhältnis und legt es unter `<data>/shop-labels/<sha256>.jpg` ab. Im PDF ist es 296 pt (≈ 104 mm) breit – der QR-Code misst damit ≈ 23 mm (Pflicht: mindestens 2 × 2 cm) – und verweist auf `https://europa.eu/youreurope/commercial-guarantee-durability/index.htm`.
- Die Schwarz-Weiß-Fassungen und die übrigen Sprachen sind **nicht** übernommen (online ist die farbige Fassung Pflicht; Shop-Sprache ist Deutsch).

## Nutzungsbedingungen

© Europäische Union. Laut Rechtlichem Hinweis der Kommission (<https://commission.europa.eu/legal-notice_en>, abgerufen 07.12.2026) gilt für Inhalte der EU auf der Website die Weiterverwendung nach dem Beschluss 2011/833/EU unter **CC BY 4.0** (Quellenangabe, Änderungen kennzeichnen); Logos und Kennzeichen sind davon ausgenommen. Die Verwendung des Hinweises und des Labels ist für Händler durch die DVO (EU) 2025/1960 **vorgeschrieben** – das CMS verwendet sie genau dafür und nur in der vorgeschriebenen Form. Quellenangabe: diese Datei. Änderung: Ausfüllen der vorgesehenen Felder des Garantielabels (s. o.).

## Aktualisieren

ZIPs von der Kommissionsseite in einen leeren Ordner laden, Prüfsummen notieren, die vier Dateien unverändert unter den Namen oben ablegen, Tabelle anpassen, `go test ./internal/modules/shop/ -run Label` ausführen (prüft, dass die Platzhalter „XX“, „Brand/“ und „Model identifier“ noch genau einmal vorkommen).
