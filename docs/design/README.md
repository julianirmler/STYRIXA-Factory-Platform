# Designvorlagen (03.12.2026)

Markup der freigegebenen Designvorschläge als Referenz für Claude Code. Die Dateien sind **Entwürfe**, kein Produktivcode: Sie zeigen Aufbau, Texte, Farben, Abstände und das responsive Verhalten (Mobile First). Umgesetzt wird mit den Mitteln des jeweiligen Teils – Factory: React + Tailwind (`factory-ui`), CMS: `html/template` + htmx mit einem Admin-Stylesheet.

| Ordner | Inhalt | Online ansehen |
|---|---|---|
| `factory/` | Factory: `Main` (Zusammenstellen), `Ausliefern`, `Pruefen` (Fingerprint-Dialog), `Fertig` (Installieren); `*-Mobil` = dieselben Seiten in 390 px | [Designvorschlag Factory](https://claude.ai/artifact/W1DkGwB1WXXt7BYaDa9P1j) |
| `cms/` | CMS-Admin: `Main` (Übersicht), `Seiten`, `Editor`, `Medien`, `Login` (2FA), `Installation`, `Sidebar` (Navigation: Desktop-Leiste, mobil Burger-Menü); `*-Mobil` und `Menue-Mobil` = Handy-Ansichten | [Designvorschlag CMS](https://claude.ai/artifact/LTiadpY5qA44EhFXvCL2PM) |

**Gestaltung (für beide):** Ink `#0F172A`, Fläche `#F5F7FA`, Karten `#FFFFFF` mit Rand `#E2E8F0`, Akzent `#0E7490` (Hover `#155E75`, hell `#ECFEFF`), Erfolg `#15803D`, Warnung `#B45309` auf `#FFFBEB`; Text sekundär `#475569`/`#64748B`. Schriften Inter (Text) und Space Grotesk (Überschriften), **lokal** ausliefern. Radius 10–16 px, Klickflächen ≥ 44 px. Breakpoints: Basis 360 px, `min-width: 768px`, `min-width: 1024px`.

**Hinweise zu den Dateien:** `{{…}}`, `<sc-if>`, `<sc-for>`, `<dc-import>` und `data-props` gehören zum Design-Werkzeug und werden nicht übernommen. Zahlen in eckigen Klammern (`[ANZAHL]`) sind Platzhalter – angezeigt werden echte Werte. Die Google-Fonts-Verknüpfung im Entwurf entfällt im Produkt.
