-- Themes (Session 4.6): hochgeladene Themes nach Spezifikation v1. Dateien
-- liegen unter <data>/themes/<id>/<version>/ (theme.json, templates/, assets/);
-- jede Version ist unveränderlich. Aktiv/vorher stehen in core_settings
-- (themes.active, themes.previous).
CREATE TABLE themes_installed (
	id          TEXT    NOT NULL,
	version     TEXT    NOT NULL,
	name        TEXT    NOT NULL,
	type        TEXT    NOT NULL CHECK (type IN ('website', 'shop')),
	description TEXT    NOT NULL DEFAULT '',
	author      TEXT    NOT NULL DEFAULT '',
	files       INTEGER NOT NULL,
	bytes       INTEGER NOT NULL,
	screenshot  TEXT    NOT NULL DEFAULT '',
	tokens      TEXT    NOT NULL DEFAULT '', -- geprüfter JSON-Wert aus theme.json
	uploaded_by INTEGER REFERENCES core_users(id) ON DELETE SET NULL,
	uploaded_at TEXT    NOT NULL,
	PRIMARY KEY (id, version)
);
