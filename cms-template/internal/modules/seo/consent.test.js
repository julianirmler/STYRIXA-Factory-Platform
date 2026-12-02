// Tests für public/consent.js (Session 4.7) – ohne Browser, mit node --test.
// Ein kleines Schein-DOM zeichnet Cookies, geladene Skripte und Fokus auf.
"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const path = require("node:path");
const consent = require(path.join(__dirname, "public", "consent.js"));

const ID = "G-AB12CD34EF";

// fakeEl: gerade genug Element für consent.js.
function fakeEl(attrs) {
	const el = {
		attrs: attrs || {},
		hidden: true,
		listeners: {},
		focused: false,
		getAttribute(n) {
			return n in this.attrs ? this.attrs[n] : null;
		},
		addEventListener(type, fn) {
			(this.listeners[type] = this.listeners[type] || []).push(fn);
		},
		fire(type, ev) {
			(this.listeners[type] || []).forEach((fn) => fn(ev || {}));
		},
		focus() {
			this.focused = true;
		},
		querySelector() {
			return null;
		}
	};
	return el;
}

// fakeCookies bildet document.cookie nach: Zuweisen setzt oder löscht (Max-Age=0).
function fakeCookies(initial) {
	const jar = new Map(Object.entries(initial || {}));
	const writes = [];
	return {
		jar,
		writes,
		get() {
			return [...jar].map(([k, v]) => k + "=" + v).join("; ");
		},
		set(s) {
			writes.push(s);
			const [pair, ...attrs] = s.split(";").map((p) => p.trim());
			const eq = pair.indexOf("=");
			const name = pair.slice(0, eq);
			if (attrs.some((a) => a === "Max-Age=0")) {
				jar.delete(name);
			} else {
				jar.set(name, pair.slice(eq + 1));
			}
		}
	};
}

function setup(cookies, opts) {
	opts = opts || {};
	const c = fakeCookies(cookies);
	const deny = fakeEl({ "data-stx-consent": "deny" });
	const grant = fakeEl({ "data-stx-consent": "grant" });
	const open = fakeEl({ "data-stx-consent": "open" });
	const banner = fakeEl({ id: "stx-consent" });
	banner.querySelector = () => deny; // erste Schaltfläche
	const script = fakeEl({ "data-ga-id": opts.id === undefined ? ID : opts.id });
	const loadedScripts = [];
	let reloaded = 0;
	const body = {
		firstChild: null,
		insertBefore(el) {
			this.firstChild = el;
		}
	};
	const doc = {
		body,
		head: {
			appendChild(el) {
				loadedScripts.push(el.src);
			}
		},
		querySelector(sel) {
			if (sel === "script[data-ga-id]") {
				return script;
			}
			if (sel === '[data-stx-consent="open"]') {
				return open;
			}
			return null;
		},
		querySelectorAll() {
			return [deny, grant, open];
		},
		getElementById(id) {
			return id === "stx-consent" ? banner : null;
		},
		createElement() {
			return {};
		}
	};
	Object.defineProperty(doc, "cookie", { get: c.get, set: c.set });
	const win = {
		location: {
			protocol: opts.protocol || "https:",
			hostname: opts.hostname || "www.example.at",
			reload() {
				reloaded++;
			}
		}
	};
	consent.start(doc, win);
	return {
		c, doc, win, banner, deny, grant, open, loadedScripts, body,
		get reloaded() {
			return reloaded;
		}
	};
}

const google = (list) => list.filter((s) => /google/.test(String(s)));

test("ohne Entscheidung: Banner sichtbar, keine Anfrage an Google, kein Cookie", () => {
	const e = setup();
	assert.equal(e.banner.hidden, false);
	assert.equal(e.open.hidden, false, "Cookie-Einstellungen sichtbar");
	assert.equal(e.body.firstChild, e.banner, "Banner vorn im Dokument");
	assert.equal(e.deny.focused || e.grant.focused, false, "kein Fokus-Diebstahl, nichts vorausgewählt");
	assert.deepEqual(google(e.loadedScripts), []);
	assert.equal(e.c.writes.length, 0);
	assert.equal(e.win.gtag, undefined);
});

test("Akzeptieren: Cookie mit Version für 12 Monate, gtag.js wird geladen", () => {
	const e = setup();
	e.grant.fire("click");
	assert.equal(e.c.writes[0], "stx_consent=1.granted; Max-Age=31536000; Path=/; SameSite=Lax; Secure");
	assert.equal(e.banner.hidden, true);
	assert.deepEqual(e.loadedScripts, ["https://www.googletagmanager.com/gtag/js?id=G-AB12CD34EF"]);
	const config = e.win.dataLayer.find((a) => a[0] === "config");
	assert.equal(config[1], ID);
	assert.equal(config[2].allow_google_signals, false);
	assert.equal(config[2].allow_ad_personalization_signals, false);
	e.grant.fire("click"); // doppelt: nicht zweimal laden
	assert.equal(e.loadedScripts.length, 1);
});

test("Ablehnen: Cookie gesetzt, nichts von Google", () => {
	const e = setup({}, { protocol: "http:" });
	e.deny.fire("click");
	assert.equal(e.c.jar.get("stx_consent"), "1.denied");
	assert.ok(!e.c.writes[0].includes("Secure"), "ohne https kein Secure");
	assert.equal(e.banner.hidden, true);
	assert.deepEqual(e.loadedScripts, []);
	assert.equal(e.reloaded, 0);
});

test("gespeicherte Entscheidung wirkt beim nächsten Aufruf", () => {
	const granted = setup({ stx_consent: "1.granted" });
	assert.equal(granted.banner.hidden, true);
	assert.equal(granted.loadedScripts.length, 1);
	const denied = setup({ stx_consent: "1.denied" });
	assert.equal(denied.banner.hidden, true);
	assert.deepEqual(denied.loadedScripts, []);
	// Alte Version oder Unsinn: erneut fragen, nichts laden.
	for (const v of ["0.granted", "2.granted", "granted", "1.granted.x", "1.GRANTED"]) {
		const e = setup({ stx_consent: v });
		assert.equal(e.banner.hidden, false, v);
		assert.deepEqual(e.loadedScripts, [], v);
	}
});

test("Widerruf: GA-Cookies gelöscht, GA abgeschaltet, Seite neu geladen", () => {
	const e = setup({ stx_consent: "1.granted", _ga: "GA1.1.1", _ga_AB12CD34EF: "GS1.1", _gid: "x", andere: "bleibt" });
	assert.equal(e.loadedScripts.length, 1);
	e.open.fire("click");
	assert.equal(e.banner.hidden, false);
	assert.equal(e.deny.focused, true, "Fokus in den Banner");
	e.deny.fire("click");
	assert.equal(e.c.jar.get("stx_consent"), "1.denied");
	assert.deepEqual([...e.c.jar.keys()].sort(), ["andere", "stx_consent"]);
	assert.equal(e.win["ga-disable-" + ID], true);
	assert.equal(e.reloaded, 1);
	assert.equal(e.open.focused, true, "Fokus zurück auf „Cookie-Einstellungen“");
	// Auch die Domain-Varianten, auf die GA seine Cookies setzt.
	assert.ok(e.c.writes.includes("_ga=; Max-Age=0; Path=/; Domain=example.at"));
	assert.ok(e.c.writes.includes("_ga=; Max-Age=0; Path=/; Domain=www.example.at"));
	assert.ok(e.c.writes.includes("_ga=; Max-Age=0; Path=/"));
});

test("Escape schließt nur mit vorhandener Entscheidung", () => {
	const fresh = setup();
	fresh.banner.fire("keydown", { key: "Escape" });
	assert.equal(fresh.banner.hidden, false);
	const e = setup({ stx_consent: "1.denied" });
	e.open.fire("click");
	e.banner.fire("keydown", { key: "Escape" });
	assert.equal(e.banner.hidden, true);
	assert.equal(e.c.writes.length, 0, "Escape ändert nichts");
});

test("ungültige oder fehlende Mess-ID: nichts passiert", () => {
	for (const id of ["", "UA-1-1", "G-AB12\"x"]) {
		const e = setup({}, { id });
		assert.equal(e.banner.hidden, true, id);
		assert.equal(e.open.hidden, true, id);
	}
});

test("domains und deleteCookies", () => {
	assert.deepEqual(consent.domains("www.example.co.at"), ["", "www.example.co.at", "example.co.at", "co.at"]);
	assert.deepEqual(consent.domains("localhost"), [""]);
	assert.deepEqual(consent.domains("127.0.0.1"), [""]);
	assert.deepEqual(consent.deleteCookies("stx_consent=1.granted; foo=1", "example.at"), []);
	assert.deepEqual(consent.deleteCookies("_gat_x=1", "localhost"), ["_gat_x=; Max-Age=0; Path=/"]);
});
