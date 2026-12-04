// Ablauf eines Deployments als reine Zustandsfunktion:
//   start → (log)* → identity → confirm → (log)* → result | error
// Der Server meldet unbekannte/geänderte Server-Identitäten mit `identity`;
// nach Bestätigung sendet das UI dieselbe Anfrage mit `fingerprint` erneut.

export const initialDeploy = {
  phase: "idle", // idle | running | confirm | done | error
  logs: [],
  identity: null, // {kind, fingerprint, mismatch}
  result: null,
  error: null,
};

const now = () => new Date().toLocaleTimeString("de-AT");
const withLog = (s, level, msg, step = "") => [...s.logs, { level, msg, step, t: now() }];

export function deployReducer(s, a) {
  switch (a.type) {
    case "start":
      return { ...initialDeploy, phase: "running", logs: withLog(initialDeploy, "info", "Paket wird geladen und geprüft …") };
    case "log":
      if (s.phase !== "running") return s;
      return { ...s, logs: withLog(s, a.level, a.msg, a.step) };
    case "identity":
      if (s.phase !== "running") return s;
      return { ...s, phase: "confirm", identity: a.identity };
    case "confirm":
      if (s.phase !== "confirm") return s;
      // Geänderte Identität nur nach ausdrücklicher zweiter Bestätigung
      if (s.identity.mismatch && !a.acknowledged) return s;
      return { ...s, phase: "running", identity: null };
    case "cancel":
      if (s.phase !== "confirm") return s;
      return {
        ...s,
        phase: "idle",
        identity: null,
        logs: withLog(s, "warn", "Deployment abgebrochen – Fingerprint nicht bestätigt"),
      };
    case "result":
      if (s.phase !== "running") return s;
      return { ...s, phase: "done", result: a.result };
    case "error":
      if (s.phase !== "running") return s;
      return { ...s, phase: "error", error: a.message, logs: withLog(s, "error", a.message) };
    case "end":
      // Stream ohne abschließendes Ereignis beendet
      if (s.phase !== "running") return s;
      return deployReducer(s, { type: "error", message: "Verbindung zur Factory unterbrochen" });
    case "reset":
      return initialDeploy;
    default:
      return s;
  }
}

/** Schlüssel für bestätigte Fingerprints (nur im Speicher, je Ziel). */
export const pinKey = (method, host, port) => `${method}:${host.toLowerCase()}:${Number(port) || 0}`;

/** Prüft die Eingaben; liefert deutsche Hinweise (leer = gültig). */
export function validateDeploy(method, form, target) {
  if (method === "download") return [];
  const e = [];
  if (!/^[A-Za-z0-9.-]+$/.test(form.host)) e.push("Host ohne Protokoll angeben, z. B. ftp.kunde.at");
  if (form.port !== "" && !(Number.isInteger(Number(form.port)) && form.port > 0 && form.port < 65536))
    e.push("Port muss zwischen 1 und 65535 liegen");
  if (!/^[A-Za-z0-9._@+-]+$/.test(form.user)) e.push("Benutzername fehlt");
  // Zugangsdaten werden nach jedem Deploy geleert – vor dem Absenden abfangen,
  // sonst scheitert es erst am Server („attempted methods [none]“).
  const auth = method === "ftp" ? "password" : form.auth;
  if (auth === "key") {
    const key = (form.privateKey || "").trim();
    if (!key) e.push("Privater Schlüssel fehlt – er wird nach jedem Deploy aus Sicherheitsgründen geleert, bitte erneut einfügen");
    else if (!/^-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]+-----END [A-Z0-9 ]*PRIVATE KEY-----$/.test(key))
      e.push("Privater Schlüssel unvollständig – bitte komplett inkl. BEGIN- und END-Zeile einfügen");
  } else if (!form.password || !form.password.trim()) {
    e.push("Passwort fehlt – es wird nach jedem Deploy aus Sicherheitsgründen geleert, bitte erneut eingeben");
  }
  // gleiche Regel wie der Server (deploy.rePath): Pfade gehen in Shell-/FTP-Befehle
  const dir = (method === "ssh" ? form.remoteDir : form.docroot).trim();
  const dirLabel = method === "ssh" ? "App-Ordner" : "Document-Root";
  if (!/^[A-Za-z0-9._/~+-]*$/.test(dir))
    e.push(`${dirLabel}: nur Buchstaben, Ziffern und . _ / ~ + - erlaubt (keine Leerzeichen oder Umlaute)`);
  else if (dir.split("/").includes(".."))
    e.push(`${dirLabel}: „..“ ist nicht erlaubt`);
  else if (dir.startsWith("-")) e.push(`${dirLabel}: darf nicht mit - beginnen`);
  else if (dir.includes("~") && dir !== "~" && !dir.startsWith("~/")) e.push(`${dirLabel}: ~ nur am Anfang erlaubt`);
  if (method === "ftp" && !/^https?:\/\/[^/]+/.test(form.publicUrl)) e.push("Website-URL für den Health-Check fehlt");
  if (method === "ftp" && !target.startsWith("linux/"))
    e.push("Webspace läuft auf Linux – Zielplattform Linux wählen");
  return e;
}

/** Konsolenbefehl, mit dem der Kunde den Host-Key desselben Typs prüft (leer = unbekannter Typ). */
export function hostKeyCheckCommand(keyType) {
  const file = { ED25519: "ed25519", ECDSA: "ecdsa", RSA: "rsa" }[keyType];
  return file ? `ssh-keygen -lf /etc/ssh/ssh_host_${file}_key.pub` : "";
}

/** Anfrage-Body für POST /api/packages/{id}/deploy. */
export function deployBody(method, form, fingerprint) {
  const publicUrl = form.publicUrl === "https://" ? "" : form.publicUrl.trim();
  const base = {
    method,
    host: form.host.trim(),
    port: Number(form.port) || 0,
    user: form.user,
    publicUrl,
    fingerprint: fingerprint || "",
  };
  const target =
    method === "ssh"
      ? { ...base, remoteDir: form.remoteDir.trim(), appPort: Number(form.appPort) || 8080 }
      : { ...base, remoteDir: form.docroot.trim(), tls: form.tls };
  const auth = method === "ftp" ? "password" : form.auth;
  return {
    target,
    password: auth === "password" ? form.password : "",
    privateKey: auth === "key" ? form.privateKey : "",
  };
}

/**
 * Vergleicht einen vom Kunden eingefügten Wert mit dem Fingerprint des Servers
 * („SHA256:<base64>“). Akzeptiert die Ausgabe von ssh-keygen (ganze Zeile), den
 * Wert ohne „SHA256:“ und Hex mit oder ohne Doppelpunkte (Zertifikate im Hoster-Panel).
 * @returns {"empty"|"match"|"mismatch"}
 */
export function compareFingerprint(input, fingerprint) {
  const text = (input || "").trim();
  if (!text) return "empty";
  const want = String(fingerprint || "").replace(/^SHA256:/, "").replace(/=+$/, "");
  let got = "";
  const hex = text.match(/(?:[0-9a-f]{2}:){31}[0-9a-f]{2}|\b[0-9a-f]{64}\b/i);
  const b64 = text.match(/SHA256:([A-Za-z0-9+/]+)/);
  if (b64) got = b64[1];
  else if (hex) got = hexToBase64(hex[0].replace(/:/g, ""));
  else got = text.replace(/\s+/g, "");
  return got.replace(/=+$/, "") === want ? "match" : "mismatch";
}

function hexToBase64(hex) {
  let bin = "";
  for (let i = 0; i < hex.length; i += 2) bin += String.fromCharCode(parseInt(hex.slice(i, i + 2), 16));
  return btoa(bin);
}

// Schritte für die „Erledigt“-Liste, in Ablauf-Reihenfolge. Ein Schritt gilt als
// erledigt, wenn der Server dafür eine ok-Meldung geschickt hat.
const DONE_STEPS = [
  { step: "connect", label: "Verbunden" },
  { step: "platform", label: "Server geprüft" },
  { step: "check", label: "Webspace geprüft" },
  { step: "upload", label: "Übertragen" },
  { step: "data", label: "Datenordner geschützt" },
  { step: "htaccess", label: "Webserver eingerichtet" },
  { step: "switch", label: "Neue Version aktiviert" },
  { step: "service", label: "Dienst gestartet" },
  { step: "health", label: "Erreichbar" },
];

/**
 * Erledigte Schritte aus dem Protokoll, je Schritt mit der letzten ok-Meldung
 * als Detail (echte Werte statt Platzhalter).
 * @returns {{step: string, label: string, detail: string}[]}
 */
export function doneSteps(logs) {
  const last = new Map();
  for (const l of logs) if (l.level === "ok" && l.step) last.set(l.step, l.msg);
  return DONE_STEPS.filter((d) => last.has(d.step)).map((d) => ({ ...d, detail: last.get(d.step) }));
}
