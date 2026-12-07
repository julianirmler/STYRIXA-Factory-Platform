/* STYRIXA – Shop-Admin (Session 5.2): Rückfragen, Produktbilder aus der
 * Mediathek (window.StyrixaMediaPicker, core.ExtMediaPicker) und Upload der
 * privaten Download-Dateien. Texte aus der Datenbank nur per textContent bzw.
 * als Attribut, nie als HTML.
 */
(function () {
	"use strict";

	document.querySelectorAll("form[data-confirm]").forEach(function (form) {
		form.addEventListener("submit", function (ev) {
			if (!window.confirm(form.dataset.confirm)) {
				ev.preventDefault();
			}
		});
	});

	/* ---------- Produktbilder ---------- */

	var list = document.querySelector("[data-shop-images]");
	if (list) {
		var wire = function (li) {
			var up = li.querySelector("[data-shop-image-up]");
			var rm = li.querySelector("[data-shop-image-remove]");
			up.hidden = false;
			rm.hidden = false;
			up.addEventListener("click", function () {
				if (li.previousElementSibling) {
					list.insertBefore(li, li.previousElementSibling);
					up.focus();
				}
			});
			rm.addEventListener("click", function () {
				var next = li.nextElementSibling || li.previousElementSibling;
				li.remove();
				var f = next && next.querySelector("button");
				(f || add || list).focus();
			});
		};
		var button = function (text, attr) {
			var b = document.createElement("button");
			b.type = "button";
			b.className = "btn-secondary";
			b.textContent = text;
			b.setAttribute(attr, "");
			b.hidden = true;
			return b;
		};
		list.querySelectorAll("li").forEach(wire);

		var add = document.querySelector("[data-shop-image-add]");
		if (add && window.StyrixaMediaPicker) {
			add.hidden = false;
			add.addEventListener("click", function () {
				window.StyrixaMediaPicker.pick().then(function (p) {
					if (!p || !p.id) {
						return;
					}
					var exists = Array.prototype.some.call(list.querySelectorAll("input[name=media]"), function (i) {
						return i.value === String(p.id);
					});
					if (exists) {
						return;
					}
					var li = document.createElement("li");
					var img = document.createElement("img");
					img.src = p.thumb || p.url;
					img.alt = p.alt || "";
					img.width = 120;
					img.height = 120;
					var input = document.createElement("input");
					input.type = "hidden";
					input.name = "media";
					input.value = String(p.id);
					li.append(img, input, button("Nach vorne", "data-shop-image-up"), button("Entfernen", "data-shop-image-remove"));
					list.appendChild(li);
					wire(li);
					add.focus();
				});
			});
		}
	}

	/* ---------- Download-Dateien ---------- */

	var form = document.querySelector("[data-shop-upload]");
	if (!form) {
		return;
	}
	var start = form.querySelector("[data-shop-upload-start]");
	var status = form.querySelector("[data-shop-upload-status]");
	var fileIn = form.querySelector("input[type=file]");
	start.disabled = false;

	function setStatus(text, error) {
		status.textContent = text;
		status.className = error ? "err" : "hint";
	}

	form.addEventListener("submit", function (ev) {
		ev.preventDefault();
		var file = fileIn.files && fileIn.files[0];
		if (!file) {
			setStatus("Bitte eine Datei auswählen.", true);
			fileIn.focus();
			return;
		}
		// Felder vor der Datei: der Server liest den Body als Strom.
		var data = new FormData();
		var variant = form.querySelector("select[name=variant_id]");
		if (variant) {
			data.append("variant_id", variant.value);
		}
		data.append("file", file, file.name);

		var xhr = new XMLHttpRequest();
		xhr.open("POST", form.action);
		xhr.setRequestHeader("X-CSRF-Token", form.dataset.csrf);
		xhr.responseType = "json";
		xhr.upload.addEventListener("progress", function (e) {
			if (e.lengthComputable) {
				setStatus("Wird hochgeladen … " + Math.floor((e.loaded / e.total) * 100) + " %", false);
			}
		});
		xhr.addEventListener("load", function () {
			var res = xhr.response || {};
			if (xhr.status === 201) {
				setStatus("Hochgeladen: " + (res.name || file.name), false);
				window.location.assign(window.location.pathname + "?saved=1#dateien");
				return;
			}
			start.disabled = false;
			setStatus(res.error || (xhr.status === 413
				? "Die Datei ist für diesen Webhoster zu groß."
				: "Der Upload ist fehlgeschlagen. Bitte erneut versuchen."), true);
		});
		xhr.addEventListener("error", function () {
			start.disabled = false;
			setStatus("Der Upload wurde unterbrochen. Bei großen Dateien begrenzt manchmal der Webhoster Größe oder Dauer – bitte erneut versuchen.", true);
		});
		start.disabled = true;
		setStatus("Wird hochgeladen …", false);
		xhr.send(data);
	});
})();
