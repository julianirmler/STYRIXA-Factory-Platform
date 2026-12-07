/* STYRIXA – Editor.js als Formularfeld (Erweiterungspunkt core.ExtBlockEditor, Session 5.2).
 *
 * Markup auf der Seite eines anderen Moduls:
 *   <div data-styrixa-blocks data-input="ID" [data-allow-raw="1"]>
 *     <div class="editorjs"></div>
 *   </div>
 *   <input type="hidden" id="ID" name="…" value="{Editor.js-JSON}">
 * Beim Absenden schreibt das Skript den aktuellen Inhalt in das versteckte
 * Feld und sendet das Formular dann normal ab. Ohne JavaScript bleibt der
 * gespeicherte Inhalt unverändert. Prüfung und Bereinigung macht der Server
 * (core.BlockContent).
 */
(function () {
	"use strict";

	var B = window.StyrixaBlocks;
	if (typeof window.EditorJS !== "function" || !B || !B.config) {
		return;
	}

	document.querySelectorAll("[data-styrixa-blocks]").forEach(function (root) {
		var input = document.getElementById(root.dataset.input || "");
		var holder = root.querySelector(".editorjs");
		var form = input && input.form;
		if (!input || !holder || !form) {
			return;
		}
		var data;
		try {
			data = JSON.parse(input.value || "{}");
		} catch (e) {
			data = {};
		}
		if (!Array.isArray(data.blocks)) {
			data = { blocks: [] };
		}
		var cfg = B.config(root.dataset.allowRaw === "1");
		var ready = false;
		var editor = new window.EditorJS({
			holder: holder,
			data: data,
			tools: cfg.tools,
			inlineToolbar: cfg.inline,
			i18n: cfg.i18n,
			style: { nonce: window.StyrixaStyleNonce }, // siehe editor-nonce.js
			minHeight: 80,
			onReady: function () {
				ready = true;
			}
		});

		var sending = false;
		form.addEventListener("submit", function (ev) {
			if (sending || !ready) {
				return; // Editor nicht bereit: gespeicherter Inhalt bleibt
			}
			ev.preventDefault();
			var submitter = ev.submitter;
			editor.save().then(function (out) {
				input.value = out.blocks.length ? JSON.stringify({ blocks: out.blocks }) : "";
			}).catch(function () {
				// Inhalt nicht lesbar: alten Stand senden statt nichts
			}).then(function () {
				sending = true;
				if (typeof form.requestSubmit === "function") {
					form.requestSubmit(submitter || undefined);
				} else {
					form.submit();
				}
			});
		});
	});
})();
