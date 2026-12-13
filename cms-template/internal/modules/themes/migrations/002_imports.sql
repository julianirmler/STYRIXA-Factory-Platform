-- Content-Import (Session T.1): geprüfte Content-Pakete und ihre Bestandteile.
-- Der Import läuft schrittweise (CGI: jede Anfrage ein Schritt); der Stand
-- steht hier, nicht im Speicher. Bild-Originale liegen bis zum Ende unter
-- <data>/content-import/<id>/.
CREATE TABLE themes_imports (
	id          INTEGER PRIMARY KEY,
	name        TEXT    NOT NULL,
	version     TEXT    NOT NULL,
	status      TEXT    NOT NULL CHECK (status IN ('checked', 'running', 'done', 'undone')),
	warnings    TEXT    NOT NULL DEFAULT '[]', -- JSON-Liste, Hinweise der Prüfung
	result      TEXT    NOT NULL DEFAULT '[]', -- JSON-Liste, Meldungen von Import und Rückgängig
	created_by  INTEGER REFERENCES core_users(id) ON DELETE SET NULL,
	created_at  TEXT    NOT NULL,
	finished_at TEXT    NOT NULL DEFAULT '',
	undone_at   TEXT    NOT NULL DEFAULT ''
);

-- seq: Bilder 0…59 (= Nummer im Platzhalter /__import__/<seq>), Seiten ab 100
-- in Anlage-Reihenfolge. target: Seite = Pfad, Bild = JSON (URL, Maße, Varianten).
CREATE TABLE themes_import_items (
	import_id  INTEGER NOT NULL REFERENCES themes_imports(id) ON DELETE CASCADE,
	seq        INTEGER NOT NULL,
	kind       TEXT    NOT NULL CHECK (kind IN ('page', 'image')),
	source     TEXT    NOT NULL,
	title      TEXT    NOT NULL DEFAULT '',
	slug       TEXT    NOT NULL DEFAULT '',
	parent_seq INTEGER NOT NULL DEFAULT -1,
	home       INTEGER NOT NULL DEFAULT 0 CHECK (home IN (0, 1)),
	body       TEXT    NOT NULL DEFAULT '',
	seo_title  TEXT    NOT NULL DEFAULT '',
	seo_desc   TEXT    NOT NULL DEFAULT '',
	alt        TEXT    NOT NULL DEFAULT '',
	decorative INTEGER NOT NULL DEFAULT 0 CHECK (decorative IN (0, 1)),
	folder     TEXT    NOT NULL DEFAULT '',
	state      TEXT    NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'done', 'skipped', 'removed', 'kept')),
	target_id  INTEGER NOT NULL DEFAULT 0,
	target_rev INTEGER NOT NULL DEFAULT 0,
	target     TEXT    NOT NULL DEFAULT '',
	PRIMARY KEY (import_id, seq)
) WITHOUT ROWID;
