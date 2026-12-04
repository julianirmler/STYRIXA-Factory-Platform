# Vendorte Dateien der Factory-UI

| Datei | Herkunft | Version | Lizenz | SHA-256 |
|---|---|---|---|---|
| `public/fonts/inter-latin-wght-5.3.0.woff2` | npm `@fontsource-variable/inter@5.3.0`, `files/inter-latin-wght-normal.woff2` (unverändert, umbenannt) | 5.3.0 | OFL-1.1 (`public/fonts/OFL-Inter.txt`) | `3100e775e8616cd2611beecfa23a4263d7037586789b43f035236a2e6fbd4c62` |
| `public/fonts/space-grotesk-latin-wght-5.3.0.woff2` | npm `@fontsource-variable/space-grotesk@5.3.0`, `files/space-grotesk-latin-wght-normal.woff2` (unverändert, umbenannt) | 5.3.0 | OFL-1.1 (`public/fonts/OFL-SpaceGrotesk.txt`) | `0640890476fc1198ab4de571fb658de443c4d85b66466ec09534a8737ab1ce9d` |

Session D.2 (04.12.2026): byte-identisch mit den Dateien des CMS-Admins (`cms-template/internal/core/admin/static/`, Herkunft und Abruf siehe dort in `VENDOR.md`). Keine neue npm-Abhängigkeit, keine Verbindung zu Google Fonts oder einem CDN: Vite kopiert `public/` unverändert nach `dist/`, die factory-api liefert die Dateien aus demselben Ursprung aus (CSP `default-src 'self'`). Die OFL-Lizenztexte liegen neben den Schriften und werden mit ausgeliefert.

Prüfen:

```bash
shasum -a 256 factory-ui/public/fonts/*.woff2
```

Aktualisieren: zuerst im CMS-Admin (siehe dessen `VENDOR.md`), dann die Dateien hierher kopieren, `@font-face` in `src/index.css` und diese Tabelle anpassen.
