/* STYRIXA – Einwilligung für Google Analytics 4 (Session 4.7, ADR-013).
 * Nur eingebunden, wenn im Admin eine Mess-ID hinterlegt ist. Opt-in:
 * gtag.js wird erst nach „Akzeptieren“ von Google geladen, vorher gibt es
 * keine einzige Anfrage an Google. Die Entscheidung liegt 12 Monate im
 * First-Party-Cookie „stx_consent“ (mit Version); „Ablehnen“ über
 * „Cookie-Einstellungen“ widerruft, löscht die GA-Cookies und lädt die Seite
 * neu, damit gtag.js nicht weiterläuft. Kein Inline-Skript (CSP).
 * In Node (node --test) liefert die Datei nur ihre Funktionen.
 */
(function (root, factory) {
	"use strict";
	var api = factory();
	if (typeof module === "object" && module.exports) {
		module.exports = api;
	} else if (root && root.document) {
		api.start(root.document, root);
	}
})(typeof window !== "undefined" ? window : this, function () {
	"use strict";

	var COOKIE = "stx_consent";
	var VERSION = "1"; // erhöhen, wenn sich der Zweck ändert → Banner erscheint erneut
	var MAX_AGE = 365 * 24 * 60 * 60; // 12 Monate
	var GA_COOKIE = /^(_ga|_gid|_gat)/; // _ga, _ga_<Stream>, _gid, _gat…
	var GA_ID = /^G-[A-Z0-9]{4,20}$/;

	function cookieNames(str) {
		return String(str || "").split(";").map(function (p) {
			return p.split("=")[0].trim();
		}).filter(Boolean);
	}

	function cookieValue(str, name) {
		var parts = String(str || "").split(";");
		for (var i = 0; i < parts.length; i++) {
			var p = parts[i].trim();
			var eq = p.indexOf("=");
			if (eq > 0 && p.slice(0, eq) === name) {
				return p.slice(eq + 1);
			}
		}
		return null;
	}

	// readConsent: "granted", "denied" oder null (keine oder veraltete Entscheidung).
	function readConsent(str) {
		var m = /^(\d+)\.(granted|denied)$/.exec(cookieValue(str, COOKIE) || "");
		return m && m[1] === VERSION ? m[2] : null;
	}

	function consentCookie(choice, secure) {
		return COOKIE + "=" + VERSION + "." + (choice === "granted" ? "granted" : "denied") +
			"; Max-Age=" + MAX_AGE + "; Path=/; SameSite=Lax" + (secure ? "; Secure" : "");
	}

	// domains: GA setzt seine Cookies auf die höchste mögliche Domain
	// (z. B. „.example.at“). Ohne Liste der öffentlichen Endungen werden alle
	// Stufen versucht; zu hohe lehnt der Browser ab. "" = nur dieser Host.
	function domains(hostname) {
		var h = String(hostname || "").toLowerCase();
		if (!h || h.indexOf(".") < 0 || /^[\d.]+$/.test(h) || h.indexOf(":") >= 0) {
			return [""];
		}
		var parts = h.split(".");
		var out = [""];
		for (var i = 0; i < parts.length - 1; i++) {
			out.push(parts.slice(i).join("."));
		}
		return out;
	}

	// deleteCookies: alle Zuweisungen an document.cookie, die die GA-Cookies löschen.
	function deleteCookies(str, hostname) {
		var out = [];
		cookieNames(str).filter(function (n) {
			return GA_COOKIE.test(n);
		}).forEach(function (n) {
			domains(hostname).forEach(function (d) {
				out.push(n + "=; Max-Age=0; Path=/" + (d ? "; Domain=" + d : ""));
			});
		});
		return out;
	}

	function loadGA(doc, win, id) {
		win.dataLayer = win.dataLayer || [];
		win.gtag = function () {
			win.dataLayer.push(arguments);
		};
		win.gtag("js", new Date());
		win.gtag("config", id, { allow_google_signals: false, allow_ad_personalization_signals: false });
		var s = doc.createElement("script");
		s.async = true;
		s.src = "https://www.googletagmanager.com/gtag/js?id=" + encodeURIComponent(id);
		doc.head.appendChild(s);
	}

	function start(doc, win) {
		var script = doc.querySelector("script[data-ga-id]");
		var id = script && script.getAttribute("data-ga-id");
		var banner = doc.getElementById("stx-consent");
		if (!id || !GA_ID.test(id) || !banner) {
			return;
		}
		var openButton = doc.querySelector('[data-stx-consent="open"]');
		var secure = win.location.protocol === "https:";
		var loaded = false;
		var returnFocus = null;

		// Ganz nach vorn, damit Tastatur und Screenreader den Hinweis zuerst erreichen.
		if (doc.body && doc.body.firstChild !== banner) {
			doc.body.insertBefore(banner, doc.body.firstChild);
		}

		function load() {
			if (!loaded) {
				loaded = true;
				loadGA(doc, win, id);
			}
		}

		function show(focus) {
			banner.hidden = false;
			if (focus) {
				var first = banner.querySelector("button");
				if (first) {
					first.focus();
				}
			}
		}

		function hide() {
			banner.hidden = true;
			if (returnFocus) {
				returnFocus.focus();
				returnFocus = null;
			}
		}

		function decide(choice) {
			doc.cookie = consentCookie(choice, secure);
			if (choice === "granted") {
				hide();
				load();
				return;
			}
			win["ga-disable-" + id] = true;
			deleteCookies(doc.cookie, win.location.hostname).forEach(function (c) {
				doc.cookie = c;
			});
			hide();
			if (loaded) {
				win.location.reload(); // gtag.js läuft sonst bis zum nächsten Seitenwechsel
			}
		}

		doc.querySelectorAll("[data-stx-consent]").forEach(function (el) {
			var action = el.getAttribute("data-stx-consent");
			el.addEventListener("click", function () {
				if (action === "open") {
					returnFocus = el;
					show(true);
				} else {
					decide(action === "grant" ? "granted" : "denied");
				}
			});
		});
		// Escape schließt nur, wenn schon eine Entscheidung vorliegt.
		banner.addEventListener("keydown", function (e) {
			if (e.key === "Escape" && readConsent(doc.cookie)) {
				hide();
			}
		});

		if (openButton) {
			openButton.hidden = false;
		}
		var c = readConsent(doc.cookie);
		if (c === "granted") {
			load();
		} else if (c === null) {
			show(false);
		}
	}

	return {
		COOKIE: COOKIE,
		VERSION: VERSION,
		readConsent: readConsent,
		consentCookie: consentCookie,
		domains: domains,
		deleteCookies: deleteCookies,
		start: start
	};
});
