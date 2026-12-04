// Schnellstart-Vorlagen und Gruppierung der Module für Schritt 1.
// Reine Funktionen; Module kommen aus GET /api/catalog.
import { normalize } from "./selection.js";

export const PRESETS = [
  {
    id: "website",
    label: "Website",
    desc: "Seiten, Bilder und gute Auffindbarkeit bei Google und KI-Antworten.",
    modules: ["media", "seo"],
  },
  {
    id: "website-design",
    label: "Website mit eigenem Design",
    desc: "Alles aus „Website“, dazu Farben, Schriften und hochladbare Themes.",
    modules: ["media", "seo", "design", "themes"],
  },
  {
    id: "shop",
    label: "Online-Shop",
    desc: "Produkte, Kasse und Rechnungen – nach österreichischem und EU-Recht.",
    modules: ["media", "seo", "design", "shop"],
  },
];

/** Erweiterungen bekommen eine eigene Karte – nur, wenn der Katalog sie führt. */
export const EXTENSIONS = ["ai"];

/** Auswahl einer Vorlage; Module, die der Katalog nicht kennt, fallen weg. */
export function presetSelection(id, modules) {
  const p = PRESETS.find((x) => x.id === id);
  return normalize(new Set(p ? p.modules : []), modules);
}

/** Vorlagen, deren Module der Katalog (nach Normalisierung) nicht unterscheidet, gelten beide als aktiv. */
export function activePreset(selected, modules) {
  const key = (s) => [...s].sort().join(",");
  const cur = key(normalize(selected, modules));
  return PRESETS.find((p) => key(presetSelection(p.id, modules)) === cur)?.id ?? null;
}

/**
 * Teilt den Katalog für die Anzeige:
 * always = Pflichtmodule, optional = normale Karten, extensions = eigene Karte (z. B. KI-Assistent).
 */
export function groupModules(modules) {
  const out = { always: [], optional: [], extensions: [] };
  for (const m of modules) {
    if (m.required) out.always.push(m);
    else if (EXTENSIONS.includes(m.id)) out.extensions.push(m);
    else out.optional.push(m);
  }
  return out;
}
