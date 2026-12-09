import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { activePreset, groupModules, presetSelection, PRESETS } from "./presets.js";

const MODULES = [
  { id: "dashboard", name: "Dashboard", required: true },
  { id: "content", name: "Content Management", required: true },
  { id: "media", name: "Media Management" },
  { id: "seo", name: "SEO & GEO Management" },
  { id: "users", name: "User Management" },
  { id: "design", name: "Design Management" },
  { id: "themes", name: "Theme Management", requires: ["design"] },
  { id: "shop", name: "Shop Management", requires: ["media"] },
];
const WITH_AI = [...MODULES, { id: "ai", name: "KI-Assistent", requires: ["content"] }];
const sorted = (s) => [...s].sort();

test("drei Schnellstart-Vorlagen", () => {
  assert.deepEqual(
    PRESETS.map((p) => p.label),
    ["Website", "Website mit eigenem Design", "Online-Shop"]
  );
});

test("Vorlagen enthalten Pflichtmodule und Abhängigkeiten", () => {
  const cases = [
    ["website", ["content", "dashboard", "media", "seo"]],
    ["website-design", ["content", "dashboard", "design", "media", "seo", "themes"]],
    ["shop", ["content", "dashboard", "design", "media", "seo", "shop"]],
    ["unbekannt", ["content", "dashboard"]],
  ];
  for (const [id, want] of cases) assert.deepEqual(sorted(presetSelection(id, MODULES)), want, id);
});

test("Vorlage ohne Modul im Katalog lässt es weg", () => {
  const noShop = MODULES.filter((m) => m.id !== "shop");
  assert.ok(!presetSelection("shop", noShop).has("shop"));
});

test("aktive Vorlage wird erkannt", () => {
  assert.equal(activePreset(presetSelection("website-design", MODULES), MODULES), "website-design");
  assert.equal(activePreset(new Set(["media", "seo"]), MODULES), "website");
  assert.equal(activePreset(new Set(["media", "seo", "users"]), MODULES), null);
});

test("KI-Karte nur, wenn mod_ai im Katalog steht", () => {
  const without = groupModules(MODULES);
  assert.deepEqual(without.extensions, [], "ohne ai keine Erweiterungs-Karte");
  assert.ok(!without.optional.some((m) => m.id === "ai"));

  const withAi = groupModules(WITH_AI);
  assert.deepEqual(withAi.extensions.map((m) => m.id), ["ai"]);
  assert.ok(!withAi.optional.some((m) => m.id === "ai"), "ai nicht doppelt als normale Karte");
});

test("Pflichtmodule unter „Immer dabei“", () => {
  const g = groupModules(MODULES);
  assert.deepEqual(g.always.map((m) => m.id), ["dashboard", "content"]);
  assert.equal(g.optional.length, 6);
});

// ADR-015: release.yml baut die Vorlagen aus builds/vorlagen.json vor – sie
// müssen den Schnellstart-Vorlagen entsprechen (plus „Komplett“), sonst wartet
// ein Kunde mit einer Vorlage auf einen Bau.
test("Schnellstart-Vorlagen werden vorgebaut (builds/vorlagen.json)", () => {
  const file = JSON.parse(readFileSync(new URL("../../../builds/vorlagen.json", import.meta.url), "utf8"));
  const prebuilt = new Map(file.vorlagen.map((v) => [v.id, v]));
  for (const p of PRESETS) {
    const v = prebuilt.get(p.id);
    assert.ok(v, `Vorlage ${p.id} fehlt in builds/vorlagen.json`);
    assert.deepEqual(sorted(v.module), sorted(p.modules), `Module der Vorlage ${p.id}`);
  }
  assert.equal(prebuilt.get("komplett")?.alle, true, "Komplett = alle Module");
  assert.equal(prebuilt.size, PRESETS.length + 1);
});
