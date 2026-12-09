// Build bei Bedarf (ADR-015): Zustand des Wartens auf ein neu gebautes Paket.
// Reine Funktionen; Netzwerk in api.js, Darstellung im Configurator.

/** Abfrageintervall des Bau-Status. */
export const BUILD_POLL_MS = 5000;

export const BUILD_ESTIMATE = "ca. 3–5 Min.";

export const BUILD_FAILED =
  "Das Paket konnte gerade nicht gebaut werden. Bitte versuche es in einigen Minuten erneut oder wähle eine Vorlage.";

const PHASES = ["queued", "building", "ready", "failed"];

const DEFAULT_MESSAGE = {
  starting: "Dein Paket wird bestellt …",
  queued: "Dein Paket ist bestellt und wartet auf einen freien Bauplatz.",
  building: "Dein Paket wird gebaut, signiert und geprüft.",
  ready: "Dein Paket ist fertig, signiert und geprüft.",
  failed: BUILD_FAILED,
};

export const initialBuild = { phase: "idle", id: null, progress: 0, message: "" };

const clamp = (n) => Math.max(0, Math.min(100, Math.round(Number(n) || 0)));

/**
 * Zustandsmaschine: idle → starting → queued → building → ready | failed.
 * Fortschritt läuft nur vorwärts; „ready“ ist immer 100 %.
 */
export function buildReducer(state, action) {
  switch (action.type) {
    case "start":
      return { phase: "starting", id: null, progress: 0, message: DEFAULT_MESSAGE.starting };
    case "status": {
      const s = action.status ?? {};
      if (!PHASES.includes(s.status)) return state;
      if (s.status === "failed") return { phase: "failed", id: s.id ?? state.id, progress: 0, message: s.message || BUILD_FAILED };
      const progress = s.status === "ready" ? 100 : Math.max(state.progress, clamp(s.progress));
      return { phase: s.status, id: s.id ?? state.id, progress, message: s.message || DEFAULT_MESSAGE[s.status] };
    }
    case "error":
      return { phase: "failed", id: state.id, progress: 0, message: action.message || BUILD_FAILED };
    case "reset":
      return initialBuild;
    default:
      return state;
  }
}

/** Läuft ein Bau (Anzeige sperren, weiter abfragen)? */
export function isBuilding(phase) {
  return phase === "starting" || phase === "queued" || phase === "building";
}

/**
 * Kundenmeldung zu einem Fehler aus api.js: deutsche Meldungen der API für
 * Auswahl-Fehler (422) und „nicht verfügbar“ (503) übernehmen, sonst
 * (Netzwerk, 5xx, unbekannt) eine verständliche Meldung ohne Technik.
 */
export function buildErrorMessage(e) {
  if (e && (e.status === 422 || e.status === 503) && e.message) return e.message;
  return BUILD_FAILED;
}

/** Schritte der Fortschrittsanzeige mit Zustand done | current | todo. */
export function buildSteps(phase) {
  const steps = [
    { id: "order", label: "Bestellt" },
    { id: "build", label: "Wird gebaut und signiert" },
    { id: "ready", label: "Geprüft und bereit" },
  ];
  const cur = { starting: 0, queued: 0, building: 1, ready: 3 }[phase] ?? -1;
  return steps.map((s, i) => ({ ...s, state: i < cur ? "done" : i === cur ? "current" : "todo" }));
}

/**
 * Verfügbarkeit einer Auswahl laut Katalog-Antwort von /api/packages/select:
 * "ready" (sofort verfügbar), "build" (wird bei Bestellung gebaut) oder
 * "unavailable" (fehlt und kann nicht gebaut werden).
 */
export function availability(selectResult) {
  if (!selectResult) return null;
  if (selectResult.status === "missing") return selectResult.buildable ? "build" : "unavailable";
  return "ready";
}

export const AVAILABILITY_TEXT = {
  ready: "Sofort verfügbar",
  build: `Wird für dich gebaut (${BUILD_ESTIMATE})`,
  unavailable: "Diese Zusammenstellung ist gerade nicht verfügbar – wähle eine Vorlage oder versuche es später erneut.",
};
