// Deploy-Schlüssel im Browser erzeugen (Session D.3).
//
// Ein ed25519-Schlüsselpaar per WebCrypto, verpackt im OpenSSH-Format, das
// ssh.ParsePrivateKey in factory-api/internal/deploy/ssh.go liest. Keine
// Abhängigkeit, kein Server: Der private Schlüssel verlässt die Seite erst mit
// der Auslieferung und wird nirgends gespeichert (CLAUDE.md Regel 6).

export const KEY_COMMENT = "styrixa-deploy";
export const KEY_FILENAME = "styrixa-deploy.key";

const enc = new TextEncoder();

function u32(n) {
  return Uint8Array.of((n >>> 24) & 255, (n >>> 16) & 255, (n >>> 8) & 255, n & 255);
}

function concat(...parts) {
  const out = new Uint8Array(parts.reduce((s, p) => s + p.length, 0));
  let o = 0;
  for (const p of parts) {
    out.set(p, o);
    o += p.length;
  }
  return out;
}

// SSH-„string“: Länge (uint32, big endian) + Bytes.
function sshString(v) {
  const b = typeof v === "string" ? enc.encode(v) : v;
  return concat(u32(b.length), b);
}

function b64(bytes) {
  let s = "";
  for (const x of bytes) s += String.fromCharCode(x);
  return btoa(s);
}

/** Öffentlicher Schlüssel als Blob im SSH-Format (RFC 8709). */
export function publicKeyBlob(pub) {
  return concat(sshString("ssh-ed25519"), sshString(pub));
}

/** Zeile für authorized_keys: „ssh-ed25519 AAAA… styrixa-deploy“. */
export function publicKeyLine(pub, comment = KEY_COMMENT) {
  return `ssh-ed25519 ${b64(publicKeyBlob(pub))} ${comment}`;
}

/**
 * Privater Schlüssel im OpenSSH-Format („openssh-key-v1“, ohne Verschlüsselung).
 * seed = 32 Byte privater Schlüssel, pub = 32 Byte öffentlicher Schlüssel,
 * check = Zufallszahl, die OpenSSH zweimal ablegt (Prüfwert beim Entschlüsseln).
 */
export function openSSHPrivateKey(seed, pub, check, comment = KEY_COMMENT) {
  if (seed.length !== 32 || pub.length !== 32) throw new Error("ed25519-Schlüssel muss 32 Byte haben");
  let priv = concat(
    u32(check),
    u32(check),
    sshString("ssh-ed25519"),
    sshString(pub),
    sshString(concat(seed, pub)),
    sshString(comment),
  );
  // Auffüllen auf die Blockgröße 8 mit 1, 2, 3, …
  const pad = (8 - (priv.length % 8)) % 8;
  priv = concat(priv, Uint8Array.from({ length: pad }, (_, i) => i + 1));
  const body = concat(
    enc.encode("openssh-key-v1\0"),
    sshString("none"),
    sshString("none"),
    sshString(""),
    u32(1),
    sshString(publicKeyBlob(pub)),
    sshString(priv),
  );
  const lines = b64(body).match(/.{1,70}/g).join("\n");
  return `-----BEGIN OPENSSH PRIVATE KEY-----\n${lines}\n-----END OPENSSH PRIVATE KEY-----\n`;
}

/** Ob dieser Browser ed25519-Schlüssel erzeugen kann (sicherer Kontext + WebCrypto). */
export async function canGenerate(c = globalThis.crypto) {
  try {
    await c.subtle.generateKey({ name: "Ed25519" }, true, ["sign", "verify"]);
    return true;
  } catch {
    return false;
  }
}

/**
 * Erzeugt ein neues Schlüsselpaar.
 * @returns {Promise<{publicLine: string, privateKey: string}>}
 */
export async function generateDeployKey(c = globalThis.crypto) {
  const kp = await c.subtle.generateKey({ name: "Ed25519" }, true, ["sign", "verify"]);
  const pub = new Uint8Array(await c.subtle.exportKey("raw", kp.publicKey));
  const pkcs8 = new Uint8Array(await c.subtle.exportKey("pkcs8", kp.privateKey));
  // PKCS#8 für Ed25519 (RFC 8410): fester 16-Byte-Kopf, dann OCTET STRING mit dem 32-Byte-Seed.
  const seed = pkcs8.slice(pkcs8.length - 32);
  const check = c.getRandomValues(new Uint32Array(1))[0];
  const res = { publicLine: publicKeyLine(pub), privateKey: openSSHPrivateKey(seed, pub, check) };
  seed.fill(0);
  pkcs8.fill(0);
  return res;
}

/** Einzeiler für ein SSH-Terminal am Server, der die Zeile in authorized_keys einträgt. */
export function authorizedKeysCommand(line) {
  if (!/^ssh-ed25519 [A-Za-z0-9+/=]+ [\w.-]+$/.test(line)) throw new Error("ungültige Schlüsselzeile");
  return `mkdir -p ~/.ssh && chmod 700 ~/.ssh && echo '${line}' >> ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys`;
}
