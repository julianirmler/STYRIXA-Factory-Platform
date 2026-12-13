# Inhaltspaket (STYRIXA Content-Paket v1)

Stand: 13.12.2026 · gilt für das STYRIXA CMS mit dem Modul **Themes**.

Mit einem Inhaltspaket bringen Sie fertige Seiten und Bilder auf einmal ins CMS – zum Beispiel Texte, die eine Agentur oder ein Designer vorbereitet hat. Das Paket ist eine ZIP-Datei. Sie laden es unter **Themes → Content-Import** hoch.

Das Wichtigste vorab:

- Alle Seiten entstehen als **Entwurf**. Veröffentlicht wird erst, wenn Sie es im Editor tun.
- **Nichts wird überschrieben.** Ist eine Adresse schon vergeben, bekommt die neue Seite eine Nummer (`kontakt-2`).
- Vor dem Import sehen Sie eine **Vorschau**: welche Seiten unter welcher Adresse entstehen, welche Bilder dazukommen und was übersprungen wird.
- Ein Import lässt sich **rückgängig machen**, solange die Seiten und Bilder unverändert sind.

Ein vollständiges Beispiel liegt unter [`beispiele/inhaltspaket-beispiel/`](beispiele/inhaltspaket-beispiel/), fertig gepackt als [`beispiele/inhaltspaket-beispiel.zip`](beispiele/inhaltspaket-beispiel.zip).

## Aufbau

```
content.json            Name, Version, Sprache und Seitenliste (Pflicht)
pages/<adresse>.md      Seite in Markdown – oder –
pages/<adresse>.json    Seite im Editor-Format des CMS
media/<bild>.jpg        Bilder: JPEG, PNG oder WebP
media/media.json        Alt-Texte und Ordner der Bilder (empfohlen)
README.md               beliebiger Hinweis, wird nicht importiert
```

Die Dateien dürfen direkt in der ZIP liegen oder in **einem** gemeinsamen Ordner (wie beim Packen eines Ordners üblich).

## content.json

```json
{
  "schema": 1,
  "name": "Weingut Muster",
  "version": "1.0.0",
  "language": "de-AT",
  "pages": [
    {
      "slug": "start",
      "title": "Willkommen am Weingut Muster",
      "home": true,
      "order": 0,
      "seo": { "title": "Weingut Muster – Wein aus der Südsteiermark", "description": "Familienweingut …" },
      "answer": { "question": "Was bietet das Weingut Muster?", "answer": "Wir keltern Weine …" }
    },
    { "slug": "weine", "title": "Unsere Weine", "order": 1 },
    { "slug": "sauvignon-blanc", "title": "Sauvignon Blanc", "parent": "weine", "order": 1 }
  ]
}
```

| Feld | Pflicht | Bedeutung |
|---|---|---|
| `schema` | ja | immer `1` |
| `name` | ja | Name des Pakets (1–80 Zeichen). Er steht im Vermerk „Importiert aus …“ und ist der Standardordner für die Bilder. |
| `version` | ja | z. B. `1.0.0` |
| `language` | ja | `de`, `de-AT`, `de-DE` oder `de-CH` |
| `pages[].slug` | ja | letzter Teil der Adresse: Kleinbuchstaben, Ziffern, Bindestriche (`ueber-uns`). Zugleich der Dateiname unter `pages/`. Im Paket eindeutig. |
| `pages[].title` | ja | Seitentitel (höchstens 200 Zeichen) |
| `pages[].parent` | nein | `slug` der Elternseite im selben Paket; höchstens 5 Ebenen |
| `pages[].order` | nein | Reihenfolge unter Geschwistern (0–9999). Sie bestimmt die Reihenfolge im Menü. |
| `pages[].home` | nein | `true` = Startseite. Gibt es schon eine Startseite, bleibt diese (Hinweis im Ergebnis). |
| `pages[].seo` | nein | SEO-Titel (höchstens 70 Zeichen) und Beschreibung (höchstens 160 Zeichen); nur mit dem Modul SEO |
| `pages[].answer` | nein | Kurzantwort für Suchmaschinen und KI-Antworten (Frage und Antwort); wird der erste Block der Seite |

Unbekannte Felder werden abgelehnt – so fällt ein Tippfehler sofort auf.

## Seiten in Markdown

Erlaubt ist eine feste Teilmenge:

| Schreibweise | Ergebnis |
|---|---|
| `# Titel`, `## Titel`, `### Titel` | Zwischenüberschrift (der Seitentitel kommt aus `content.json`) |
| Leerzeile | neuer Absatz |
| `- Punkt` | Aufzählung |
| `1. Punkt` | nummerierte Liste |
| `**fett**`, `*kursiv*` | Hervorhebung |
| `[Text](/kontakt)` | Link: `https://`, `http://`, `mailto:`, `tel:`, `/…` oder `#…` |
| `> Zitat` | Zitat |
| `---` | Trennlinie |
| `![Alt-Text](media/bild.jpg)` | Bild – in einer eigenen Zeile |

**Nicht unterstützt** sind HTML, Tabellen, Code (`` ` ``-Zeichen und Code-Blöcke), eingerückte Zeilen und verschachtelte Listen, `####` und tiefer. Solche Stellen werden mit Datei und Zeilennummer gemeldet – nichts wird still weggelassen.

## Seiten im Editor-Format

`pages/<adresse>.json` enthält die Blöcke so, wie der Editor des CMS sie speichert (`{"blocks":[…]}`): Absatz, Überschrift (Ebene 2–4), Liste, Zitat, Trennlinie, Bild, FAQ, Kurzantwort, Call-to-Action. In Texten sind nur fett, kursiv, unterstrichen, markiert, Code und Links erlaubt.

Abgelehnt werden **Raw-HTML-Blöcke**, andere HTML-Tags, `on…=`-Attribute und `javascript:`-Links. Bilder verweisen auf eine Datei im Paket: `"file": {"url": "media/bild.jpg"}`.

## Bilder

- JPEG, PNG oder WebP, höchstens 20 MB je Bild und 60 Bilder je Paket.
- Beim Import verkleinert Ihr Browser die Bilder genau wie beim normalen Hochladen in die Mediathek. Bitte die Seite währenddessen offen lassen.
- `media/media.json` legt Alt-Text und Ordner fest:

```json
{ "images": [ { "file": "weingarten.jpg", "alt": "Rebzeilen auf einem Hügel", "folder": "Weingut Muster" } ] }
```

- Fehlt der Alt-Text, wird der Alt-Text aus dem Bild-Block der Seite übernommen. Gibt es auch dort keinen, wird das Bild als **dekorativ** importiert, und die Vorschau weist darauf hin. Tragen Sie den Alt-Text dann in den Medien nach.
- Bilder von fremden Servern (`https://…`) sind nicht erlaubt (Datenschutz). Jedes Bild muss im Paket liegen.
- Ohne das Modul **Medien** werden Bilder übersprungen, die Seiten werden trotzdem angelegt.

## Was nie ins Paket gehört

- **Pflichtseiten** wie Impressum, Datenschutzerklärung, AGB, Widerrufsbelehrung, Versand und Zahlung, Barrierefreiheit. Diese pflegen Sie unter **Einstellungen → Rechtliches**. Ein Paket mit solchen Adressen wird abgelehnt.
- Reservierte Adressen des Systems (z. B. `admin`, `shop`, `media`, `konto`).
- Betreiberangaben, Benutzer, Design-Einstellungen und Shop-Daten. Das Format hat dafür bewusst keine Felder.

## Grenzen

- höchstens 50 MB je Paket (gepackt und entpackt)
- höchstens 50 Seiten und 60 Bilder
- je Seitendatei höchstens 1 MB
- keine versteckten Dateien, keine Links, keine verschlüsselten ZIPs

## Ablauf im CMS

1. **Themes → Content-Import** öffnen und die ZIP-Datei hochladen. Das Paket wird vollständig geprüft, bevor etwas angelegt wird. Fehler kommen mit Dateiname.
2. Die **Vorschau** zeigt Seiten (Titel, künftige Adresse, Elternseite), Bilder und Hinweise. Mit **Verwerfen** wird nichts angelegt.
3. **Import starten**: Erst werden die Bilder verkleinert und in die Mediathek geladen, dann entstehen die Seiten nacheinander. Ein Fortschrittsbalken zeigt den Stand.
4. Die Seiten stehen danach als Entwurf in der Seitenliste, markiert mit **Import**. In den Versionen steht „Importiert aus ‹Paket› ‹Version›“.
5. Prüfen, anpassen und veröffentlichen.

## Import rückgängig machen

Im Content-Import beim jeweiligen Paket auf **Import rückgängig machen** klicken. Gelöscht werden alle Seiten und Bilder dieses Imports, die seither

- nicht bearbeitet,
- nicht veröffentlicht und
- (bei Bildern) nirgends verwendet

wurden. Alles andere bleibt und wird mit Grund aufgelistet, damit nichts verloren geht, an dem Sie schon gearbeitet haben.

## Beispiel neu packen

Wer das Beispiel ändert, packt die ZIP neu (ein Test prüft, dass Ordner und ZIP übereinstimmen):

```bash
cd docs/kunden/beispiele/inhaltspaket-beispiel && rm -f ../inhaltspaket-beispiel.zip && zip -X -r ../inhaltspaket-beispiel.zip content.json README.md pages media
```
