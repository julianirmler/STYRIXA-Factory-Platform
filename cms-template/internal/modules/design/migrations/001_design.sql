-- Design (Session 4.5): hochgeladene Schriften (WOFF2). Dateien liegen unter
-- <data>/design/fonts/<key>.woff2; key = 128 Bit Zufall (Base32 klein), Teil der URL.
-- Tokens, Vorlage, Logo und Rechtslinks stehen in core_settings (design.*).
CREATE TABLE design_fonts (
	id         INTEGER PRIMARY KEY,
	key        TEXT    NOT NULL UNIQUE,
	family     TEXT    NOT NULL,
	weight     TEXT    NOT NULL DEFAULT '400',
	style      TEXT    NOT NULL DEFAULT 'normal' CHECK (style IN ('normal', 'italic')),
	bytes      INTEGER NOT NULL,
	created_by INTEGER REFERENCES core_users(id) ON DELETE SET NULL,
	created_at TEXT    NOT NULL
);
