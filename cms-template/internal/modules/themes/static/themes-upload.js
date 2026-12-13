// STYRIXA – Themes: ZIP-Upload (Session 4.6) und Content-Paket (T.1). Per fetch mit CSRF im Header
// X-CSRF-Token (Phasenregel 4: nie als Formularfeld, sonst liest der Kern den
// ganzen Body vor dem Größenlimit). Fehler kommen als deutsche Meldung.
(function () {
	"use strict";

	function csrfToken() {
		try {
			return JSON.parse(document.body.getAttribute("hx-headers") || "{}")["X-CSRF-Token"] || "";
		} catch (e) {
			return "";
		}
	}

	document.querySelectorAll("form[data-themes-upload]").forEach(function (form) {
		var status = form.querySelector("[data-themes-upload-status]");
		form.addEventListener("submit", function (ev) {
			ev.preventDefault();
			var button = form.querySelector("button[type=submit]");
			button.disabled = true;
			status.textContent = "Wird hochgeladen und geprüft …";
			fetch(form.getAttribute("data-themes-upload"), {
				method: "POST",
				body: new FormData(form),
				credentials: "same-origin",
				headers: { "X-CSRF-Token": csrfToken() }
			}).then(function (res) {
				return res.json().catch(function () {
					return { error: res.status === 413 ? "Die ZIP-Datei ist zu groß." : "Unerwartete Antwort (" + res.status + ")." };
				}).then(function (data) {
					if (!res.ok) {
						throw new Error(data.error || "Hochladen fehlgeschlagen.");
					}
					if (data.url) { // Content-Import (T.1): weiter zur Vorschau
						status.textContent = "Das Paket ist geprüft. Die Vorschau wird geöffnet …";
						window.location.href = data.url;
						return;
					}
					status.textContent = "„" + data.name + "“ " + data.version + " ist installiert. Seite wird neu geladen …";
					window.location.reload();
				});
			}).catch(function (err) {
				status.textContent = err.message || "Hochladen fehlgeschlagen.";
				button.disabled = false;
			});
		});
	});
})();
