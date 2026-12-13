import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createHash, createPrivateKey, createPublicKey, sign, verify } from "node:crypto";
import {
  authorizedKeysCommand,
  canGenerate,
  generateDeployKey,
  openSSHPrivateKey,
  publicKeyLine,
} from "./sshkey.js";

// Gemeinsame Vorlage mit dem Go-Test TestBrowserGeneratedKey (factory-api):
// Go baut den Schlüssel nach (internal/deploy/testkey) und prüft, dass
// ssh.ParsePrivateKey genau diese Bytes liest.
const testdata = new URL("../../../factory-api/internal/deploy/testdata/", import.meta.url);
const SEED = Uint8Array.from({ length: 32 }, (_, i) => i + 1);

function pubFromSeed(seed) {
  const der = Buffer.concat([Buffer.from("302e020100300506032b657004220420", "hex"), Buffer.from(seed)]);
  const spki = createPublicKey(createPrivateKey({ key: der, format: "der", type: "pkcs8" })).export({ format: "der", type: "spki" });
  return new Uint8Array(spki.subarray(-32));
}

// OpenSSH-Privatformat aus dem Text zurücklesen (Gegenprobe, unabhängig vom Schreiber).
function parseOpenSSH(pem) {
  const m = pem.match(/^-----BEGIN OPENSSH PRIVATE KEY-----\n([A-Za-z0-9+/=\n]+)\n-----END OPENSSH PRIVATE KEY-----\n$/);
  assert.ok(m, "PEM-Rahmen");
  const b = Buffer.from(m[1].replace(/\n/g, ""), "base64");
  let o = 0;
  const u32 = () => ((o += 4), b.readUInt32BE(o - 4));
  const str = () => {
    const n = u32();
    o += n;
    return b.subarray(o - n, o);
  };
  assert.equal(b.subarray(0, 15).toString("latin1"), "openssh-key-v1\0");
  o = 15;
  const r = { cipher: str().toString(), kdf: str().toString(), kdfopts: str().length, n: u32(), pubBlob: str() };
  const priv = str();
  assert.equal(o, b.length, "keine Bytes hinter dem privaten Teil");
  // privater Teil
  const p = { o: 0 };
  const pu32 = () => ((p.o += 4), priv.readUInt32BE(p.o - 4));
  const pstr = () => {
    const n = pu32();
    p.o += n;
    return priv.subarray(p.o - n, p.o);
  };
  r.check1 = pu32();
  r.check2 = pu32();
  r.type = pstr().toString();
  r.pub = pstr();
  r.priv = pstr();
  r.comment = pstr().toString();
  r.padding = [...priv.subarray(p.o)];
  r.privLen = priv.length;
  return r;
}

test("feste Vorlage: Bytes gleich wie die Go-Testdatei", () => {
  const pub = pubFromSeed(SEED);
  // Keine Schlüsseldatei im Repo (Secret-Scanner): Go baut denselben Schlüssel
  // (internal/deploy/testkey), beide prüfen gegen dieselbe SHA-256.
  const sum = createHash("sha256").update(openSSHPrivateKey(SEED, pub, 0x12345678)).digest("hex");
  assert.equal(sum, readFileSync(new URL("browser_ed25519.key.sha256", testdata), "utf8").trim());
  assert.equal(publicKeyLine(pub) + "\n", readFileSync(new URL("browser_ed25519.key.pub", testdata), "utf8"));
});

test("öffentliche Zeile: Format ssh-ed25519 <base64> styrixa-deploy", async () => {
  const { publicLine } = await generateDeployKey();
  const m = publicLine.match(/^ssh-ed25519 ([A-Za-z0-9+/]+=*) styrixa-deploy$/);
  assert.ok(m, publicLine);
  const blob = Buffer.from(m[1], "base64");
  assert.equal(blob.length, 4 + 11 + 4 + 32);
  assert.equal(blob.subarray(4, 15).toString(), "ssh-ed25519");
});

test("privater Schlüssel: OpenSSH-Format, ohne Verschlüsselung, passt zur öffentlichen Zeile und signiert", async () => {
  assert.ok(await canGenerate());
  const { publicLine, privateKey } = await generateDeployKey();
  for (const l of privateKey.trim().split("\n")) assert.ok(l.length <= 70, "Zeilen höchstens 70 Zeichen");
  const k = parseOpenSSH(privateKey);
  assert.equal(k.cipher, "none");
  assert.equal(k.kdf, "none");
  assert.equal(k.kdfopts, 0);
  assert.equal(k.n, 1);
  assert.equal(k.check1, k.check2);
  assert.equal(k.type, "ssh-ed25519");
  assert.equal(k.comment, "styrixa-deploy");
  assert.equal(k.privLen % 8, 0);
  assert.deepEqual(k.padding, k.padding.map((_, i) => i + 1));
  assert.equal(Buffer.from(publicLine.split(" ")[1], "base64").toString("base64"), k.pubBlob.toString("base64"));
  assert.deepEqual([...k.priv.subarray(32)], [...k.pub], "priv = seed || pub");
  // Seed ergibt wirklich diesen öffentlichen Schlüssel, und die Signatur prüft.
  const seed = k.priv.subarray(0, 32);
  assert.deepEqual([...pubFromSeed(seed)], [...k.pub]);
  const der = Buffer.concat([Buffer.from("302e020100300506032b657004220420", "hex"), seed]);
  const sk = createPrivateKey({ key: der, format: "der", type: "pkcs8" });
  const sig = sign(null, Buffer.from("styrixa"), sk);
  assert.ok(verify(null, Buffer.from("styrixa"), createPublicKey(sk), sig));
});

test("jeder Aufruf erzeugt einen neuen Schlüssel", async () => {
  const a = await generateDeployKey();
  const b = await generateDeployKey();
  assert.notEqual(a.publicLine, b.publicLine);
  assert.notEqual(a.privateKey, b.privateKey);
});

test("ohne WebCrypto-Ed25519: canGenerate meldet false", async () => {
  const kaputt = { subtle: { generateKey: async () => { throw new Error("NotSupportedError"); } } };
  assert.equal(await canGenerate(kaputt), false);
  assert.equal(await canGenerate({}), false);
});

test("Einzeiler für authorized_keys", () => {
  const line = publicKeyLine(pubFromSeed(SEED));
  assert.equal(
    authorizedKeysCommand(line),
    `mkdir -p ~/.ssh && chmod 700 ~/.ssh && echo '${line}' >> ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys`,
  );
  for (const bad of ["", "ssh-ed25519 AAAA x'; rm -rf ~; echo '", "ssh-rsa AAAA styrixa-deploy", "ssh-ed25519 AAAA$(id) x"]) {
    assert.throws(() => authorizedKeysCommand(bad), bad);
  }
});
