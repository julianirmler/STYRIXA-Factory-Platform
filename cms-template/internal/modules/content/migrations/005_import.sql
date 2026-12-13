-- Content-Import (Session T.1): Vermerk an der Revision („Importiert aus
-- ‹Paket› ‹Version›“) und Markierung „Import“ in der Seitenliste.
ALTER TABLE content_revisions ADD COLUMN note TEXT NOT NULL DEFAULT '';
ALTER TABLE content_pages ADD COLUMN imported INTEGER NOT NULL DEFAULT 0 CHECK (imported IN (0, 1));
