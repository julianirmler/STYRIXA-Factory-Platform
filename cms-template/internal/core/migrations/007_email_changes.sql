-- Kern: E-Mail-Adresse eines Kundenkontos ändern (Session 5.9). Die neue
-- Adresse gilt erst nach dem Klick auf den Link, der an sie geht.
-- Tokens nur als SHA-256 (hex), Zeiten als Unix-Sekunden.
CREATE TABLE core_email_changes (
	token_hash TEXT PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES core_users(id) ON DELETE CASCADE,
	new_email  TEXT NOT NULL,
	expires_at INTEGER NOT NULL
);
CREATE INDEX core_email_changes_user ON core_email_changes(user_id);
