import { test } from "node:test";
import assert from "node:assert/strict";
import { formatSize, moduleLabel, moduleMeta, targetMeta } from "./moduleMeta.js";

test("bekannte und unbekannte Modul-IDs", () => {
  assert.ok(moduleMeta("shop").features.length > 0);
  const f = moduleMeta("neu");
  assert.ok(f.icon && f.desc);
  assert.equal(moduleMeta("toString"), f);
});

test("Plattform-Fallback", () => {
  assert.equal(targetMeta("linux/amd64").label, "Linux");
  assert.deepEqual(targetMeta("freebsd/riscv64"), { label: "freebsd", sub: "riscv64", option: "freebsd · riscv64" });
});

test("Größen", () => {
  assert.equal(formatSize(512), "512 B");
  assert.equal(formatSize(12.5 * 1024 * 1024), "12,5 MB");
});

test("verständliche Namen und Server-Typ-Texte", () => {
  assert.equal(moduleLabel({ id: "media", name: "Media Management" }), "Medien");
  assert.equal(moduleLabel({ id: "neu", name: "Neues Modul" }), "Neues Modul");
  assert.equal(moduleMeta("ai").extension, true);
  assert.equal(targetMeta("linux/amd64").option, "Linux · Intel/AMD (die meisten Server)");
  assert.equal(targetMeta("freebsd/riscv64").option, "freebsd · riscv64");
});
