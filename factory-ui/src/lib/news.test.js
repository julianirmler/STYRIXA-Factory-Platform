import { test } from "node:test";
import assert from "node:assert/strict";
import { areasIn, filterByArea, formatDate, releaseTitle, versionLabel } from "./news.js";

const releases = [
  {
    version: "Unveröffentlicht",
    unreleased: true,
    groups: [{ name: "Neu", items: [{ area: "Factory", text: [{ t: "Neuigkeiten" }] }] }],
  },
  {
    version: "v0.5.0",
    date: "2026-12-13",
    groups: [
      { name: "Neu", items: [{ area: "Shop", text: [{ t: "Kasse" }] }, { area: "Factory", text: [{ t: "Build" }] }] },
      { name: "Sicherheit", items: [{ area: "Factory", text: [{ t: "CSP" }] }] },
    ],
  },
  { version: "v0.1.0", date: "2026-01-05", groups: [{ name: "Neu", items: [{ area: "CMS", text: [{ t: "Kern" }] }] }] },
];

test("Datum de-AT", () => {
  assert.equal(formatDate("2026-12-13"), "13. Dezember 2026");
  assert.equal(formatDate("2026-01-05"), "5. Jänner 2026");
  assert.equal(formatDate("kaputt"), "kaputt");
  assert.equal(formatDate(undefined), "");
});

test("Titel je Abschnitt", () => {
  assert.equal(releaseTitle(releases[0]), "Unveröffentlicht");
  assert.equal(releaseTitle(releases[1]), "Version v0.5.0");
  assert.equal(releaseTitle({ version: "factory-v1.2.0" }), "Factory 1.2.0");
});

test("installierte Version lesbar", () => {
  assert.equal(versionLabel("edge-20261213T101500Z-abc1234def56"), "Teststand vom 13. Dezember 2026 (abc1234)");
  assert.equal(versionLabel("1.0.0"), "Version 1.0.0");
  assert.equal(versionLabel("dev"), "Entwicklungsstand");
});

test("Filter nach Bereich entfernt leere Gruppen und Abschnitte", () => {
  assert.equal(filterByArea(releases, "alle"), releases);
  const shop = filterByArea(releases, "Shop");
  assert.deepEqual(shop.map((r) => r.version), ["v0.5.0"]);
  assert.deepEqual(shop[0].groups.map((g) => g.name), ["Neu"]);
  assert.equal(shop[0].groups[0].items.length, 1);
  const fac = filterByArea(releases, "Factory");
  assert.deepEqual(fac.map((r) => r.version), ["Unveröffentlicht", "v0.5.0"]);
  assert.deepEqual(fac[1].groups.map((g) => g.name), ["Neu", "Sicherheit"]);
  assert.deepEqual(filterByArea(releases, "Betrieb"), []);
});

test("nur vorkommende Bereiche als Filter, feste Reihenfolge", () => {
  assert.deepEqual(areasIn(releases), ["CMS", "Shop", "Factory"]);
  assert.deepEqual(areasIn([]), []);
});
