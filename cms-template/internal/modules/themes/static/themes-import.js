// STYRIXA – Content-Import (Session T.1): Bilder des Pakets im Browser
// verkleinern (gleiche Verkleinerung wie die Mediathek, ADR-001) und einzeln
// hochladen; danach legt die htmx-Kette (#import-pages) die Seiten an. CSRF im
// Header wie beim Upload. Keine Inline-Skripte.
(function () {
	"use strict";

	var run = document.querySelector("[data-import-run]");
	if (!run) {
		return;
	}
	var base = run.getAttribute("data-base");
	var seqs = (run.getAttribute("data-images") || "").split(",").filter(Boolean);
	var bar = run.querySelector("[data-import-img-bar]");
	var status = run.querySelector("[data-import-img-status]");
	var pages = document.getElementById("import-pages");

	function startPages() {
		if (pages && window.htmx) {
			window.htmx.trigger(pages, "stx-import-pages");
		}
	}

	if (seqs.length === 0) {
		return; // die Seiten starten per hx-trigger="load"
	}
	var up = window.StyrixaMediaUpload;
	if (!up || typeof up.variants !== "function") {
		status.textContent = "Die Mediathek konnte nicht geladen werden. Bitte die Seite neu laden.";
		return;
	}

	function json(res) {
		return res.json().catch(function () { return {}; }).then(function (body) {
			if (!res.ok) {
				throw new Error(body.error || "Unerwartete Antwort (" + res.status + ").");
			}
			return body;
		});
	}

	function one(seq) {
		return fetch(base + "/image/" + seq, { credentials: "same-origin" }).then(function (res) {
			if (!res.ok) {
				throw new Error("Ein Bild aus dem Paket ist nicht mehr vorhanden (" + res.status + ").");
			}
			return res.blob();
		}).then(function (blob) {
			return up.variants(blob);
		}).then(function (vs) {
			var fd = new FormData();
			vs.forEach(function (v) {
				fd.append("variant", v.blob, v.width + (v.blob.type === "image/webp" ? ".webp" : ".jpg"));
			});
			return fetch(base + "/image/" + seq, {
				method: "POST",
				body: fd,
				credentials: "same-origin",
				headers: { "X-CSRF-Token": up.csrfToken() }
			});
		}).then(json);
	}

	var done = 0;
	seqs.reduce(function (p, seq) {
		return p.then(function () {
			return one(seq).then(function () {
				done++;
				bar.value = done;
				bar.textContent = done + " von " + seqs.length;
				status.textContent = done + " von " + seqs.length + " Bildern verarbeitet …";
			});
		});
	}, Promise.resolve()).then(function () {
		status.textContent = seqs.length === 1 ? "Das Bild ist in der Mediathek." : "Alle " + seqs.length + " Bilder sind in der Mediathek.";
		startPages();
	}).catch(function (err) {
		status.textContent = (err && err.message ? err.message : "Ein Bild konnte nicht verarbeitet werden.") + " Bitte die Seite neu laden, um fortzusetzen.";
	});
})();
