-- Content (Session 4.4): Eigentümer einer Seite für die Rolle „Autor“
-- (nur eigene Seiten). Bestand: Autor der ersten Revision.
ALTER TABLE content_pages ADD COLUMN owner_id INTEGER REFERENCES core_users(id) ON DELETE SET NULL;
UPDATE content_pages SET owner_id = (
	SELECT author_id FROM content_revisions r WHERE r.page_id = content_pages.id ORDER BY r.id LIMIT 1);
CREATE INDEX content_pages_owner ON content_pages(owner_id);
