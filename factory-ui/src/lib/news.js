// „Neuigkeiten“ (Session F.2): CHANGELOG.md, von der factory-api gelesen und als
// JSON geliefert (GET /api/news). Das Testsystem bekommt zusätzlich den Abschnitt
// „Unveröffentlicht“, das Produktivsystem nur veröffentlichte Releases – das
// entscheidet der Server. Texte kommen als Stücke (Text, Code, fett) und werden
// von React escaped dargestellt, nie als HTML.
import { ApiError, UNAUTHORIZED_EVENT } from "./api.js";

/** Hash-Adresse der Ansicht (Link in der Kopfzeile, Zurück-Taste schließt sie). */
export const NEWS_HASH = "#neuigkeiten";

/** Bereiche in fester Reihenfolge, wie in CHANGELOG.md. */
export const AREAS = ["CMS", "Shop", "Factory", "Betrieb"];

/** Badge-Farben je Bereich (Kontrast ≥ 4,5:1 auf dem jeweiligen Hintergrund). */
export const AREA_STYLE = {
  CMS: "bg-cyan-50 text-cyan-900 border-cyan-200",
  Shop: "bg-emerald-50 text-emerald-900 border-emerald-200",
  Factory: "bg-violet-50 text-violet-900 border-violet-200",
  Betrieb: "bg-slate-100 text-slate-800 border-slate-300",
};

const MONTHS = ["Jänner", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"];

/** „2026-12-13“ → „13. Dezember 2026“ (de-AT: Jänner). Unbekanntes Format bleibt stehen. */
export function formatDate(iso) {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(iso ?? "");
  if (!m) return iso ?? "";
  const month = MONTHS[Number(m[2]) - 1];
  return month ? `${Number(m[3])}. ${month} ${m[1]}` : iso;
}

/** Version für die Anzeige: „v0.5.0“ → „CMS-Release v0.5.0“, „factory-v1.0.0“ → „Factory 1.0.0“. */
export function releaseTitle(r) {
  if (r.unreleased) return "Unveröffentlicht";
  if (r.version.startsWith("factory-v")) return `Factory ${r.version.slice("factory-v".length)}`;
  return `Version ${r.version}`;
}

/** Installierte Factory-Version lesbar: „edge-20261213T101500Z-abc…“ → „Teststand vom 13. Dezember 2026 (abc1234)“. */
export function versionLabel(v) {
  const m = /^edge-(\d{4})(\d{2})(\d{2})T\d{6}Z-([0-9a-f]{7})/.exec(v ?? "");
  if (m) return `Teststand vom ${formatDate(`${m[1]}-${m[2]}-${m[3]}`)} (${m[4]})`;
  if (!v || v === "dev") return "Entwicklungsstand";
  return `Version ${v}`;
}

/**
 * Nur Punkte eines Bereichs; leere Gruppen und Abschnitte fallen weg.
 * area leer/„alle“ → unverändert.
 */
export function filterByArea(releases, area) {
  if (!area || area === "alle") return releases;
  return releases
    .map((r) => ({
      ...r,
      groups: r.groups.map((g) => ({ ...g, items: g.items.filter((i) => i.area === area) })).filter((g) => g.items.length > 0),
    }))
    .filter((r) => r.groups.length > 0);
}

/** Bereiche, die in den Abschnitten überhaupt vorkommen (für die Filter-Knöpfe). */
export function areasIn(releases) {
  const seen = new Set(releases.flatMap((r) => r.groups.flatMap((g) => g.items.map((i) => i.area))));
  return AREAS.filter((a) => seen.has(a));
}

/** @returns {Promise<{env, version, releases: object[], areas: string[]}>} */
export async function getNews(signal) {
  let res;
  try {
    res = await fetch("/api/news", { signal, credentials: "same-origin" });
  } catch (e) {
    if (e.name === "AbortError") throw e;
    throw new ApiError(undefined, "Netzwerkfehler");
  }
  if (res.status === 401 && typeof window !== "undefined") {
    window.dispatchEvent(new Event(UNAUTHORIZED_EVENT));
  }
  if (!res.ok) throw new ApiError(res.status, "Neuigkeiten nicht verfügbar");
  return res.json();
}
