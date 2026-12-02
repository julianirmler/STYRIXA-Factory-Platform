// STYRIXA – Design: Uploads (Schriften, Logo) und Farbwähler (Session 4.5).
// Uploads per fetch mit CSRF im Header X-CSRF-Token (Phasenregel 4: nie als
// Formularfeld, sonst liest der Kern den ganzen Body vor dem Größenlimit).
(function () {
	"use strict";

	function csrfToken() {
		try {
			return JSON.parse(document.body.getAttribute("hx-headers") || "{}")["X-CSRF-Token"] || "";
		} catch (e) {
			return "";
		}
	}

	document.querySelectorAll("form[data-design-upload]").forEach(function (form) {
		var status = form.querySelector("[data-design-upload-status]");
		form.addEventListener("submit", function (ev) {
			ev.preventDefault();
			var button = form.querySelector("button[type=submit]");
			button.disabled = true;
			status.textContent = "Wird hochgeladen …";
			fetch(form.getAttribute("data-design-upload"), {
				method: "POST",
				body: new FormData(form),
				credentials: "same-origin",
				headers: { "X-CSRF-Token": csrfToken() }
			}).then(function (res) {
				return res.json().catch(function () {
					return { error: "Unerwartete Antwort (" + res.status + ")." };
				}).then(function (data) {
					if (!res.ok) {
						throw new Error(data.error || "Hochladen fehlgeschlagen.");
					}
					status.textContent = "Gespeichert. Seite wird neu geladen …";
					window.location.reload();
				});
			}).catch(function (err) {
				status.textContent = err.message || "Hochladen fehlgeschlagen.";
				button.disabled = false;
			});
		});
	});

	// Farbwähler und Textfeld synchron halten (das Textfeld wird gesendet).
	document.querySelectorAll("input[type=color][data-design-mirror]").forEach(function (picker) {
		var text = document.getElementById(picker.getAttribute("data-design-mirror"));
		if (!text) {
			return;
		}
		picker.addEventListener("input", function () {
			text.value = picker.value;
		});
		text.addEventListener("input", function () {
			if (/^#[0-9a-fA-F]{6}$/.test(text.value)) {
				picker.value = text.value.toLowerCase();
			}
		});
	});
})();
