// STYRIXA Admin – Lotse, Hilfe-Seitenleiste (Session L.1).
// „? Hilfe“ lädt den Artikel per htmx (hx-get) in #lotse-body; dieses Skript
// öffnet die Leiste, setzt den Fokus auf die Überschrift und schließt per
// Button oder Escape (Fokus zurück auf den Button). Ab 1024 px Breite liegt
// die Leiste rechts neben dem Inhalt, darunter als Vollbild-Dialog.
// Ohne JavaScript ist der Button ein normaler Link ins Hilfe-Center.
(function () {
	"use strict";
	var panel = document.getElementById("lotse-panel");
	var body = document.getElementById("lotse-body");
	if (!panel || !body) return;
	var opener = null;

	function open(btn) {
		opener = btn;
		panel.hidden = false;
		document.documentElement.classList.add("lotse-open");
		document.querySelectorAll("[data-lotse-open]").forEach(function (b) {
			b.setAttribute("aria-expanded", "true");
		});
	}

	function close() {
		if (panel.hidden) return;
		panel.hidden = true;
		document.documentElement.classList.remove("lotse-open");
		document.querySelectorAll("[data-lotse-open]").forEach(function (b) {
			b.setAttribute("aria-expanded", "false");
		});
		if (opener) opener.focus();
	}

	document.addEventListener("click", function (e) {
		var btn = e.target.closest && e.target.closest("[data-lotse-open]");
		if (btn) {
			if (!window.htmx) return; // ohne htmx bleibt es ein Link
			open(btn);
			return;
		}
		if (e.target.closest && e.target.closest("[data-lotse-close]")) close();
	});
	document.addEventListener("keydown", function (e) {
		if (e.key === "Escape") close();
	});
	document.body.addEventListener("htmx:afterSwap", function (e) {
		if (e.detail.target !== body) return;
		var h = body.querySelector("h2");
		if (h) h.focus();
	});
	// Fehler beim Laden: dann eben die ganze Seite im Hilfe-Center.
	document.body.addEventListener("htmx:responseError", function (e) {
		if (e.detail.target !== body || !opener) return;
		window.location.href = opener.getAttribute("href");
	});
	document.body.addEventListener("htmx:sendError", function (e) {
		if (e.detail.target !== body || !opener) return;
		window.location.href = opener.getAttribute("href");
	});
})();
