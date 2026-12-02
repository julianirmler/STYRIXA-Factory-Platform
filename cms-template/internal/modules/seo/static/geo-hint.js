/* STYRIXA – Answer-First-Hinweis im Seiten-Editor (Erweiterungspunkt
 * core.ExtEditor, Session 4.3). Der Editor meldet seine Blocktypen über das
 * Ereignis „styrixa:editor-blocks“; fehlt ein Antwort-Block, erscheint ein
 * Hinweis. Er blockiert nichts – Speichern und Veröffentlichen bleiben möglich.
 */
(function () {
	"use strict";

	var slot = document.querySelector("[data-styrixa-panels]");
	if (!slot) {
		return;
	}
	var hint = null;
	var shown = null; // zuletzt angezeigter Zustand, damit Screenreader nicht alle 5 s ansagen

	function create() {
		hint = document.createElement("p");
		hint.className = "notice seo-geo-hint";
		hint.setAttribute("role", "status");
		hint.hidden = true;
		hint.textContent = "Tipp: Diese Seite hat noch keinen Block „Antwort zuerst“. Eine kurze, direkte Antwort " +
			"am Anfang („Answer First“) hilft Suchmaschinen und KI-Assistenten, die Seite richtig " +
			"zusammenzufassen und zu zitieren. Einfügen über „+“ → „Antwort zuerst“.";
		slot.insertBefore(hint, slot.firstChild);
	}

	document.addEventListener("styrixa:editor-blocks", function (e) {
		var types = (e.detail && e.detail.types) || [];
		var missing = types.indexOf("answer") < 0;
		if (missing === shown) {
			return;
		}
		if (!hint) {
			create();
		}
		hint.hidden = !missing;
		shown = missing;
	});
})();
