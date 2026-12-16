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

	var panel = el("section", { className: "card seo-panel" });
	panel.setAttribute("aria-labelledby", "seo-panel-h");
	panel.appendChild(el("h2", { id: "seo-panel-h", textContent: "Suchmaschinen" }));

	// Feld mit Zähler „41 / 70“ in der Beschriftung (Session D.1); der Hinweis
	// darunter ist per aria-describedby mit dem Feld verbunden.
	// Mit „more“ folgt die längere Erklärung aufklappbar (Hinweis zum Feld, L.1).
	function field(id, label, control, max, hint, more) {
		control.id = id;
		control.maxLength = max;
		control.setAttribute("aria-describedby", id + "-hint");
		var lab = el("label", { htmlFor: id, className: "seo-panel__label" });
		lab.appendChild(el("span", { textContent: label }));
		var n = el("span", { className: "seo-panel__n" });
		lab.appendChild(n);
		panel.appendChild(lab);
		panel.appendChild(control);
		var count = el("p", { id: id + "-hint", className: "hint seo-panel__count" });
		panel.appendChild(count);
		if (more) {
			var d = el("details", { className: "field-more" });
			d.appendChild(el("summary", { textContent: "Mehr dazu" }));
			d.appendChild(el("p", { textContent: more }));
			panel.appendChild(d);
		}
		control.countNow = function () {
			var len = Array.from(control.value).length;
			n.textContent = len + " / " + max;
			count.textContent = len + " von " + max + " Zeichen. " + hint;
			updatePreview();
		};
		control.addEventListener("input", control.countNow);
	}

	var title = el("input", { type: "text", autocomplete: "off" });
	var desc = el("textarea", { rows: 3 });
	var noindex = el("input", { type: "checkbox", id: "seo-noindex" });
	// Vorschau, wie Google den Eintrag ungefähr zeigt (nur Anzeige).
	var preview = el("div", { className: "seo-preview" });
	var pUrl = el("span", { className: "seo-preview__url" });
	var pTitle = el("span", { className: "seo-preview__title" });
	var pDesc = el("span", { className: "seo-preview__desc" });
	preview.appendChild(el("span", { className: "visually-hidden", textContent: "Vorschau in Google: " }));
	[pUrl, pTitle, pDesc].forEach(function (x) { preview.appendChild(x); });
	var pageTitle = document.getElementById("page-title");
	function updatePreview() {
		var path = (slot.dataset.pagePath || "/").replace(/^\/+/, "");
		pUrl.textContent = location.host + (path ? " › " + path.split("/").join(" › ") : "");
		pTitle.textContent = title.value.trim() || (pageTitle && pageTitle.value.trim()) || "Seitentitel";
		pDesc.textContent = desc.value.trim() || "Ohne Beschreibung zeigt Google die Kurzantwort.";
	}

	field("seo-title", "SEO-Titel", title, 70, "Leer = Seitentitel und Name der Website.",
		"Der SEO-Titel ist die blaue Zeile im Google-Ergebnis. Nennen Sie vorne, worum es geht, z. B. „Tischlerei in Graz – Küchen nach Maß“. Google kürzt nach etwa 60 Zeichen.");
	field("seo-description", "Beschreibung", desc, 160, "Leer = Kurzantwort des ersten Antwort-Blocks.",
		"Die Beschreibung steht unter dem Titel im Suchergebnis und entscheidet oft, ob jemand klickt. Fassen Sie den Nutzen der Seite in ein bis zwei Sätzen zusammen. Google kann trotzdem einen eigenen Ausschnitt zeigen.");
	panel.appendChild(preview);
	title.countNow();
	desc.countNow();
	if (pageTitle) {
		pageTitle.addEventListener("input", updatePreview);
	}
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
