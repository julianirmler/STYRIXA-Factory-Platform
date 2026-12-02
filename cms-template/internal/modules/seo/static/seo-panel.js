/* STYRIXA – Feld „Suchmaschinen“ im Seiten-Editor (Erweiterungspunkt
 * core.ExtEditor, Session 4.2). Hängt sich an [data-styrixa-panels], liest und
 * speichert über /admin/seo/pages/{id}. Gespeichert wird beim Verlassen eines
 * Felds, mit Strg/⌘+S und auf Knopfdruck; geprüft wird am Server.
 */
(function () {
	"use strict";

	var slot = document.querySelector("[data-styrixa-panels]");
	if (!slot) {
		return;
	}
	var url = "/admin/seo/pages/" + encodeURIComponent(slot.dataset.pageId);
	var loaded = false;
	var saved = "";      // zuletzt gespeicherter Stand (JSON)
	var saving = false;
	var again = false;   // während des Speicherns kam eine Änderung dazu

	function el(tag, props) {
		var e = document.createElement(tag);
		Object.keys(props || {}).forEach(function (k) {
			e[k] = props[k];
		});
		return e;
	}

	var panel = el("section", { className: "seo-panel" });
	panel.setAttribute("aria-labelledby", "seo-panel-h");
	panel.appendChild(el("h2", { id: "seo-panel-h", textContent: "Suchmaschinen" }));

	function field(id, label, control, max, hint) {
		control.id = id;
		control.maxLength = max;
		control.setAttribute("aria-describedby", id + "-hint");
		panel.appendChild(el("label", { htmlFor: id, textContent: label }));
		panel.appendChild(control);
		var count = el("p", { id: id + "-hint", className: "hint seo-panel__count" });
		panel.appendChild(count);
		control.countNow = function () {
			count.textContent = Array.from(control.value).length + " von " + max + " Zeichen. " + hint;
		};
		control.addEventListener("input", control.countNow);
		control.countNow();
	}

	var title = el("input", { type: "text", autocomplete: "off" });
	var desc = el("textarea", { rows: 3 });
	var noindex = el("input", { type: "checkbox", id: "seo-noindex" });
	field("seo-title", "SEO-Titel", title, 70, "Leer = Seitentitel und Name der Website.");
	field("seo-description", "Beschreibung", desc, 160, "Leer = Kurzantwort des ersten Antwort-Blocks.");
	var check = el("label", { className: "check" });
	check.appendChild(noindex);
	check.appendChild(document.createTextNode("Nicht indexieren (Seite bleibt erreichbar, fehlt aber in Suchmaschinen und Sitemap)"));
	panel.appendChild(check);

	var bar = el("div", { className: "seo-panel__bar" });
	var button = el("button", { type: "button", textContent: "Suchmaschinen-Angaben speichern", disabled: true });
	var status = el("span", { className: "hint" });
	status.setAttribute("role", "status");
	bar.appendChild(button);
	bar.appendChild(status);
	panel.appendChild(bar);
	panel.appendChild(el("p", { className: "hint", textContent: "Gilt sofort für die veröffentlichte Seite, unabhängig vom Entwurf." }));
	slot.appendChild(panel);

	function say(text, isError) {
		status.textContent = text;
		status.className = isError ? "err" : "hint";
	}

	function state() {
		return JSON.stringify({ title: title.value, description: desc.value, noindex: noindex.checked });
	}

	function request(opts) {
		opts.credentials = "same-origin";
		return fetch(url, opts).then(function (res) {
			return res.json().catch(function () {
				return {};
			}).then(function (j) {
				if (!res.ok) {
					var e = new Error(j.error || "Die Angaben konnten nicht übertragen werden (" + res.status + ").");
					e.status = res.status;
					throw e;
				}
				return j;
			});
		});
	}

	function save() {
		if (!loaded) {
			return;
		}
		if (saving) {
			again = true;
			return;
		}
		var sent = state();
		if (sent === saved) {
			return;
		}
		saving = true;
		say("Wird gespeichert …");
		request({
			method: "POST",
			keepalive: true, // überlebt den Wechsel der Seite, z. B. durch „Veröffentlichen“
			headers: { "Content-Type": "application/json", "X-CSRF-Token": slot.dataset.csrf },
			body: sent
		}).then(function () {
			saved = sent;
			say("Gespeichert.");
		}, function (err) {
			say(err.message || "Speichern fehlgeschlagen.", true);
		}).then(function () {
			saving = false;
			if (again) {
				again = false;
				save();
			}
		});
	}

	[title, desc, noindex].forEach(function (c) {
		c.disabled = true;
		c.addEventListener("change", save);
	});
	button.addEventListener("click", save);
	document.addEventListener("keydown", function (e) {
		if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === "s") {
			save();
		}
	});
	window.addEventListener("beforeunload", function (e) {
		if (loaded && !saving && state() !== saved) {
			e.preventDefault();
			e.returnValue = "";
		}
	});

	request({ method: "GET" }).then(function (m) {
		title.value = m.title || "";
		desc.value = m.description || "";
		noindex.checked = !!m.noindex;
		[title, desc].forEach(function (c) {
			c.countNow();
		});
		[title, desc, noindex, button].forEach(function (c) {
			c.disabled = false;
		});
		saved = state();
		loaded = true;
	}, function (err) {
		if (err.status === 403) {
			panel.remove(); // Autoren: Suchmaschinen-Angaben pflegt die Redaktion (Session 4.4)
			return;
		}
		say(err.message, true);
	});
})();
