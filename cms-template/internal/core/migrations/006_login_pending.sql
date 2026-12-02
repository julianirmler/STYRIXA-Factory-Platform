-- Kern: Anmeldung mit zweitem Faktor (Session 4.4). Nach richtigem Passwort,
-- aber vor dem Code gibt es noch keine Session, nur diese ausstehende Anmeldung.
-- Token nur als SHA-256 (hex), Zeiten als Unix-Sekunden.
CREATE TABLE core_login_pending (
	token_hash TEXT PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES core_users(id) ON DELETE CASCADE,
	expires_at INTEGER NOT NULL,
	attempts   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX core_login_pending_expires ON core_login_pending(expires_at);
