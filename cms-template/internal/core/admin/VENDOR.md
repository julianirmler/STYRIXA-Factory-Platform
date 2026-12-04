# Vendorte Dateien der Admin-Shell

| Datei | Herkunft | Version | Lizenz | SHA-256 |
|---|---|---|---|---|
| `static/htmx-2.0.11.min.js` | npm `htmx.org@2.0.11`, `dist/htmx.min.js` (unverändert) | 2.0.11 | 0BSD | `d6fdc75f204e6bdefa99b69bf1e6d4ac69b8a364f77929f45c13476b4000f717` |
| `static/inter-latin-wght-5.3.0.woff2` | npm `@fontsource-variable/inter@5.3.0`, `files/inter-latin-wght-normal.woff2` (unverändert, umbenannt) | 5.3.0 | OFL-1.1 (`licenses/OFL-Inter.txt`) | `3100e775e8616cd2611beecfa23a4263d7037586789b43f035236a2e6fbd4c62` |
| `static/space-grotesk-latin-wght-5.3.0.woff2` | npm `@fontsource-variable/space-grotesk@5.3.0`, `files/space-grotesk-latin-wght-normal.woff2` (unverändert, umbenannt) | 5.3.0 | OFL-1.1 (`licenses/OFL-SpaceGrotesk.txt`) | `0640890476fc1198ab4de571fb658de443c4d85b66466ec09534a8737ab1ce9d` |

Die Datei bleibt byte-identisch zum Original, damit die Prüfsumme nachprüfbar ist.

Prüfen:

```bash
shasum -a 256 internal/core/admin/static/htmx-2.0.11.min.js internal/core/admin/static/*.woff2
```

Aktualisieren: `npm pack htmx.org@<version>` (npm prüft die Registry-Integrität), `package/dist/htmx.min.js` als `static/htmx-<version>.min.js` ablegen, alte Datei löschen, Konstante `htmxFile` in `internal/core/admin.go` und diese Tabelle anpassen. Der Dateiname trägt die Version, die ausgelieferte URL zusätzlich einen Inhalts-Hash – Browser-Caches (`immutable`) laden nach einem Update also sicher neu.

htmx-Konfiguration (`<meta name="htmx-config">` im Layout): `includeIndicatorStyles: false` (keine Inline-Styles, die CSP erlaubt nur `'self'`), `allowEval: false`, `allowScriptTags: false`.

## Schriften (Session D.1, 03.12.2026)

Inter (Text) und Space Grotesk (Überschriften) als **variable** Schriften, nur die Teilmenge „latin“ (U+0000–00FF, €, typografische Zeichen – deckt ä ö ü ß und de-AT/de-DE/de-CH ab), zusammen ca. 70 KB. Geladen werden sie ausschließlich vom eigenen Server (`font-src` = `'self'` über `default-src`), keine Verbindung zu Google Fonts oder einem CDN. `admin.css` verweist relativ auf die Dateinamen; die Route `/admin/static/` liefert `.woff2` deshalb auch ohne Inhalts-Hash aus (die Version steht im Namen).

Abgerufen mit `npm pack @fontsource-variable/inter@5.3.0 @fontsource-variable/space-grotesk@5.3.0` (npm prüft die Registry-Integrität; sha512 laut Registry: Inter `OupL48va…6b1oUA==`, Space Grotesk `2IxmvfB0…AH0Zqt4oJBBAdw==`). Die OFL verlangt, dass die Lizenz die Schriften begleitet: `licenses/` enthält die Lizenztexte aus den Paketen; sie liegen im Repository, nicht im Binary.

Aktualisieren: Pakete in einem leeren Verzeichnis mit `npm pack` holen, die beiden `*-latin-wght-normal.woff2` mit neuer Version im Namen ablegen, alte löschen, `@font-face` in `static/admin.css` und diese Tabelle anpassen.
