-- SEO (Session 4.2): Meta-Felder je Seite und eigene Weiterleitungen.
-- Zeiten als Unix-Sekunden (UTC).

-- page_id = ID der Seite im Modul, das sie liefert (core.PageMeta). Bewusst
-- ohne Fremdschlüssel (Modulgrenze); verwaiste Zeilen räumt seo.prune_meta auf.
CREATE TABLE seo_page_meta (
	page_id     INTEGER PRIMARY KEY,
	title       TEXT    NOT NULL DEFAULT '',
	description TEXT    NOT NULL DEFAULT '',
	noindex     INTEGER NOT NULL DEFAULT 0 CHECK (noindex IN (0, 1)),
	updated_at  INTEGER NOT NULL
);

-- from_path: dekodierter Pfad mit führendem, ohne abschließenden „/“.
-- to_path: eigener Pfad („/…“) oder https-Adresse. Keine Ketten (Code prüft).
CREATE TABLE seo_redirects (
	from_path  TEXT    PRIMARY KEY COLLATE NOCASE,
	to_path    TEXT    NOT NULL,
	created_at INTEGER NOT NULL,
	hits       INTEGER NOT NULL DEFAULT 0
);
