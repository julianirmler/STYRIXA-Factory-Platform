-- styrixa:foreign-keys-off
-- Kern: weitere Rollen (Session 4.4). SQLite ändert einen CHECK nur über einen
-- Neuaufbau der Tabelle; Sessions, Resets und Revisionen verweisen weiter auf
-- core_users (Fremdschlüssel währenddessen aus, danach foreign_key_check).
-- admin    = alles
-- editor   = alle Inhalte bearbeiten und veröffentlichen, kein Raw-HTML
-- author   = nur eigene Seiten, kein Veröffentlichen
-- customer = kein Admin-Zugang (Kundenkonten, Phase 5)
CREATE TABLE core_users_new (
	id            INTEGER PRIMARY KEY,
	email         TEXT NOT NULL UNIQUE COLLATE NOCASE,
	password_hash TEXT NOT NULL,
	created_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
	role          TEXT NOT NULL DEFAULT 'admin' CHECK (role IN ('admin', 'editor', 'author', 'customer'))
);
INSERT INTO core_users_new (id, email, password_hash, created_at, role)
	SELECT id, email, password_hash, created_at, role FROM core_users;
DROP TABLE core_users;
ALTER TABLE core_users_new RENAME TO core_users;
