-- Pflichtseiten-Register (Session 5.1): Art → Content-Seite. Eine Seite darf
-- mehrere Arten tragen (z. B. Widerrufsbelehrung samt Formular).
CREATE TABLE content_legal (
	kind    TEXT    PRIMARY KEY,
	page_id INTEGER NOT NULL REFERENCES content_pages(id) ON DELETE RESTRICT
);
CREATE INDEX content_legal_page ON content_legal(page_id);

-- Jede veröffentlichte Fassung einer Pflichtseite (R-SYS-2). Bestellungen
-- verweisen ab 5.5 auf revision_id; diese Revisionen werden nie aufgeräumt,
-- nie per Auto-Save überschrieben und nie gelöscht.
CREATE TABLE content_legal_versions (
	revision_id  INTEGER NOT NULL REFERENCES content_revisions(id) ON DELETE RESTRICT,
	kind         TEXT    NOT NULL,
	page_id      INTEGER NOT NULL,
	published_at INTEGER NOT NULL,
	PRIMARY KEY (revision_id, kind)
);
CREATE INDEX content_legal_versions_page ON content_legal_versions(page_id);
