// Anmeldung an der Factory (Session F.1, ADR-017). In den Betriebsarten
// „test“ und „prod“ braucht jede /api/*-Anfrage eine Sitzung; „local“ kommt
// ohne Anmeldung aus. Die Sitzung steckt in einem HttpOnly-Cookie – das UI
// sieht die ID nie.
import { ApiError } from "./api.js";

export { UNAUTHORIZED_EVENT } from "./api.js";

export const ENV_TEXT = {
  test: "Testsystem – Bestellungen hier sind nur Tests, neue Pakete werden nicht gebaut.",
};

/** Nur Ziffern; Leerzeichen und Bindestriche aus der App fallen weg. */
export function normalizeCode(s) {
  return String(s ?? "").replace(/\D/g, "");
}

/** Fehler je Feld; leeres Objekt = alles in Ordnung. */
export function validateLogin({ name, password, code }) {
  const errors = {};
  if (!String(name ?? "").trim()) errors.name = "Bitte gib deinen Benutzernamen ein.";
  if (!password) errors.password = "Bitte gib dein Passwort ein.";
  const c = normalizeCode(code);
  if (!c) errors.code = "Bitte gib den Code aus deiner Authenticator-App ein.";
  else if (c.length !== 6) errors.code = "Der Code hat 6 Ziffern.";
  return errors;
}

/** Verständliche Meldung zu einem Fehler beim Anmelden – nie technischer Text. */
export function loginErrorMessage(err) {
  switch (err?.status) {
    case 401:
      return "Anmeldung fehlgeschlagen. Benutzername, Passwort oder Code stimmen nicht.";
    case 429:
      return "Zu viele Fehlversuche. Bitte warte 15 Minuten und versuche es dann erneut.";
    case 403:
      return "Die Anfrage wurde abgelehnt. Bitte lade die Seite neu und versuche es erneut.";
    case undefined:
      return "Keine Verbindung zur Factory. Bitte prüfe deine Internetverbindung.";
    default:
      return "Anmelden ist gerade nicht möglich. Bitte versuche es später erneut.";
  }
}

/**
 * Stand der Sitzung.
 * @returns {Promise<{env: "local"|"test"|"prod", user?: string, authenticated: boolean}>}
 */
export async function getSession(signal) {
  const res = await fetch("/api/session", { signal, credentials: "same-origin" });
  if (res.status === 401) {
    const body = await res.json().catch(() => ({}));
    return { env: body.env || "prod", authenticated: false };
  }
  if (!res.ok) throw new ApiError(res.status, "Factory derzeit nicht erreichbar");
  const body = await res.json();
  return { env: body.env, user: body.user, authenticated: true };
}

/** @returns {Promise<{env, user}>} – wirft ApiError (Status für loginErrorMessage). */
export async function login({ name, password, code }, signal) {
  let res;
  try {
    res = await fetch("/api/auth/login", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      credentials: "same-origin",
      body: JSON.stringify({ name: String(name).trim(), password, code: normalizeCode(code) }),
      signal,
    });
  } catch (e) {
    if (e.name === "AbortError") throw e;
    throw new ApiError(undefined, "Netzwerkfehler");
  }
  if (!res.ok) throw new ApiError(res.status, "Anmeldung fehlgeschlagen");
  return res.json();
}

export async function logout() {
  await fetch("/api/auth/logout", { method: "POST", credentials: "same-origin" }).catch(() => {});
}
