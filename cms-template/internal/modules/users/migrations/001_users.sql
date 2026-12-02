-- Users (Session 4.4): zweiter Faktor (TOTP), Wiederherstellungscodes,
-- Aktivitätsprotokoll. Zeiten als Unix-Sekunden (UTC).

-- confirmed_at NULL = Einrichtung begonnen, Code noch nicht bestätigt.
-- last_step = zuletzt angenommener Zeitschritt (verhindert Wiederverwendung).
-- secret ist der TOTP-Schlüssel (160 Bit) – Geheimnis, nie loggen.
CREATE TABLE users_totp (
	user_id      INTEGER PRIMARY KEY REFERENCES core_users(id) ON DELETE CASCADE,
	secret       BLOB    NOT NULL CHECK (length(secret) = 20),
	confirmed_at INTEGER,
	last_step    INTEGER NOT NULL DEFAULT 0,
	created_at   INTEGER NOT NULL
);

-- Wiederherstellungscodes nur als SHA-256 (hex); 50 Bit Zufall je Code.
CREATE TABLE users_recovery (
	user_id   INTEGER NOT NULL REFERENCES core_users(id) ON DELETE CASCADE,
	code_hash TEXT    NOT NULL,
	used_at   INTEGER,
	PRIMARY KEY (user_id, code_hash)
);

-- Ohne IP-Adresse. user_id bewusst ohne Fremdschlüssel: Einträge gelöschter
-- Konten bleiben bis zum Ablauf (180 Tage) lesbar.
CREATE TABLE users_activity (
	id      INTEGER PRIMARY KEY,
	at      INTEGER NOT NULL,
	user_id INTEGER NOT NULL,
	action  TEXT    NOT NULL,
	target  TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX users_activity_at ON users_activity(at);
CREATE INDEX users_activity_user ON users_activity(user_id, at);
