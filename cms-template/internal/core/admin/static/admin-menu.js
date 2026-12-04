// STYRIXA Admin – Burger-Menü (Session D.1). Ohne JavaScript öffnet das
// <details>-Element die Navigation; mit JavaScript übernimmt ein echter Button
// mit aria-expanded/aria-controls. Schließen per Button und Escape, der Fokus
// springt beim Öffnen auf den ersten Link und beim Schließen zurück.
(function () {
	"use strict";
	var details = document.querySelector("[data-stx-menu]");
	var button = document.querySelector("[data-stx-burger]");
	if (!details || !button) return;
	var drawer = document.getElementById(button.getAttribute("aria-controls"));
	var summary = details.querySelector("summary");
	if (!drawer || !summary) return;

	var iconOpen = button.innerHTML;
	var iconClose = '<svg class="icon" aria-hidden="true" focusable="false" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M6 6l12 12M18 6L6 18"></path></svg>';

	// <details> bleibt offen und unsichtbar; sichtbar ist nur noch der Drawer.
	details.open = true;
	summary.hidden = true;
	drawer.hidden = true;
	button.hidden = false;

	function set(open, focus) {
		drawer.hidden = !open;
		button.setAttribute("aria-expanded", open ? "true" : "false");
		button.setAttribute("aria-label", open ? "Menü schließen" : "Menü öffnen");
		button.innerHTML = open ? iconClose : iconOpen;
		if (!focus) return;
		if (open) {
			var first = drawer.querySelector("a, button");
			if (first) first.focus();
		} else {
			button.focus();
		}
	}

	button.addEventListener("click", function () {
		set(drawer.hidden, true);
	});
	document.addEventListener("keydown", function (e) {
		if (e.key === "Escape" && !drawer.hidden) {
			set(false, true);
		}
	});
	// Breiter als 1024 px übernimmt die Seitenleiste; ein offener Drawer schließt sich.
	if (window.matchMedia) {
		var wide = window.matchMedia("(min-width: 1024px)");
		var onWide = function () { if (wide.matches) set(false, false); };
		if (wide.addEventListener) wide.addEventListener("change", onWide);
	}
})();
