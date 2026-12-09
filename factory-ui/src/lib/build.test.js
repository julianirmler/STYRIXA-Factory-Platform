import { test } from "node:test";
import assert from "node:assert/strict";
import {
  availability,
  BUILD_FAILED,
  buildErrorMessage,
  buildReducer,
  buildSteps,
  initialBuild,
  isBuilding,
} from "./build.js";

const run = (...actions) => actions.reduce(buildReducer, initialBuild);

test("Ablauf bestellt → baut → fertig", () => {
  let s = run({ type: "start" });
  assert.equal(s.phase, "starting");
  assert.ok(isBuilding(s.phase));
  s = buildReducer(s, { type: "status", status: { id: "media-seo", status: "queued", progress: 2, message: "wartet" } });
  assert.deepEqual(s, { phase: "queued", id: "media-seo", progress: 2, message: "wartet" });
  s = buildReducer(s, { type: "status", status: { id: "media-seo", status: "building", progress: 46 } });
  assert.equal(s.phase, "building");
  assert.equal(s.progress, 46);
  assert.ok(s.message.length > 0, "Standardtext, wenn die API keinen liefert");
  s = buildReducer(s, { type: "status", status: { id: "media-seo", status: "ready", progress: 0 } });
  assert.equal(s.phase, "ready");
  assert.equal(s.progress, 100);
  assert.ok(!isBuilding(s.phase));
});

test("Fortschritt läuft nie rückwärts und bleibt in 0–100", () => {
  let s = run({ type: "start" }, { type: "status", status: { status: "building", progress: 60 } });
  s = buildReducer(s, { type: "status", status: { status: "building", progress: 30 } });
  assert.equal(s.progress, 60);
  s = buildReducer(s, { type: "status", status: { status: "building", progress: 900 } });
  assert.equal(s.progress, 100);
  s = run({ type: "status", status: { status: "queued", progress: "kaputt" } });
  assert.equal(s.progress, 0);
});

test("unbekannter Status ändert nichts", () => {
  const s = run({ type: "start" });
  assert.equal(buildReducer(s, { type: "status", status: { status: "success" } }), s);
  assert.equal(buildReducer(s, { type: "status" }), s);
  assert.equal(buildReducer(s, { type: "gibtsnicht" }), s);
});

test("Fehler: verständliche Meldung, kein technischer Text", () => {
  let s = run({ type: "start" }, { type: "status", status: { id: "seo", status: "failed", progress: 40 } });
  assert.equal(s.phase, "failed");
  assert.equal(s.message, BUILD_FAILED);
  assert.equal(s.progress, 0);
  assert.equal(s.id, "seo");
  s = run({ type: "start" }, { type: "error" });
  assert.equal(s.message, BUILD_FAILED);
  assert.equal(run({ type: "start" }, { type: "reset" }), initialBuild);
});

test("Fehlermeldungen aus der API nur für Auswahl- und Verfügbarkeitsfehler", () => {
  assert.equal(buildErrorMessage({ status: 422, message: "Modul „Shop“ benötigt „Media“" }), "Modul „Shop“ benötigt „Media“");
  assert.equal(buildErrorMessage({ status: 503, message: "Bitte wähle eine Vorlage" }), "Bitte wähle eine Vorlage");
  for (const e of [new TypeError("Failed to fetch"), { status: 502, message: "HTTP 502" }, { status: 500, message: "panic" }, null]) {
    assert.equal(buildErrorMessage(e), BUILD_FAILED);
  }
});

test("Schritte der Fortschrittsanzeige", () => {
  const states = (p) => buildSteps(p).map((s) => s.state);
  assert.deepEqual(states("queued"), ["current", "todo", "todo"]);
  assert.deepEqual(states("building"), ["done", "current", "todo"]);
  assert.deepEqual(states("ready"), ["done", "done", "done"]);
  assert.deepEqual(states("failed"), ["todo", "todo", "todo"]);
});

test("Verfügbarkeit laut Katalog", () => {
  assert.equal(availability(null), null);
  assert.equal(availability({ status: "ready", id: "media-seo_linux_amd64" }), "ready");
  assert.equal(availability({ id: "alt_ohne_status" }), "ready");
  assert.equal(availability({ status: "missing", buildable: true }), "build");
  assert.equal(availability({ status: "missing", buildable: false }), "unavailable");
});
