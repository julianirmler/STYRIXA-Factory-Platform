-- STYRIXA Shop – Widerrufsbutton (§ 13a FAGG, Session 5.7)

-- Eingegangene Widerrufserklärungen. Jede Erklärung wird gespeichert – auch
-- wenn Bestellnummer und E-Mail nicht zusammenpassen (order_id NULL) und auch
-- über dem Rate-Limit (dann ohne Bestätigungsmail, mail_skipped = 1).
-- received_at ist der Eingangszeitpunkt der Erklärung (UTC, Sekunden).
CREATE TABLE shop_withdrawals (
    id            INTEGER PRIMARY KEY,
    received_at   TEXT NOT NULL,                          -- UTC, historyLayout
    name          TEXT NOT NULL,
    order_ref     TEXT NOT NULL,                          -- Bestellnummer wie eingegeben (normalisiert)
    email         TEXT NOT NULL,
    items_text    TEXT NOT NULL DEFAULT '',               -- Teilwiderruf (Freitext), leer = ganzer Vertrag
    reason        TEXT NOT NULL DEFAULT '',               -- freiwillig
    order_id      INTEGER REFERENCES shop_orders(id) ON DELETE SET NULL,
    status        TEXT NOT NULL DEFAULT 'received'
                  CHECK (status IN ('received', 'checked', 'goods_received', 'refunded', 'rejected')),
    status_note   TEXT NOT NULL DEFAULT '',               -- Begründung bei „abgelehnt“
    ip_hash       TEXT NOT NULL DEFAULT '',               -- HMAC der IP, nur für das Rate-Limit
    mail_skipped  INTEGER NOT NULL DEFAULT 0,             -- Rate-Limit: keine Bestätigungsmail
    updated_at    TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX idx_shop_withdrawals_status ON shop_withdrawals(status);
CREATE INDEX idx_shop_withdrawals_order ON shop_withdrawals(order_id);
CREATE INDEX idx_shop_withdrawals_email ON shop_withdrawals(email, received_at);
CREATE INDEX idx_shop_withdrawals_ip ON shop_withdrawals(ip_hash, received_at);

-- Mitteilungen des Betreibers an den Kunden (Text bleibt für den Nachweis).
CREATE TABLE shop_withdrawal_messages (
    id            INTEGER PRIMARY KEY,
    withdrawal_id INTEGER NOT NULL REFERENCES shop_withdrawals(id) ON DELETE CASCADE,
    body          TEXT NOT NULL,
    created_at    TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX idx_shop_withdrawal_messages_w ON shop_withdrawal_messages(withdrawal_id);

-- Verlauf je Widerruf (Status, Mails, Zuordnung).
CREATE TABLE shop_withdrawal_events (
    id            INTEGER PRIMARY KEY,
    withdrawal_id INTEGER NOT NULL REFERENCES shop_withdrawals(id) ON DELETE CASCADE,
    at            TEXT NOT NULL DEFAULT (datetime('now')),
    data          TEXT NOT NULL
);
CREATE INDEX idx_shop_withdrawal_events_w ON shop_withdrawal_events(withdrawal_id);

-- Mail-Warteschlange erweitern: Widerrufsmails haben nicht immer eine
-- Bestellung. SQLite kann Spalten-Bedingungen nicht ändern – Tabelle neu
-- anlegen und Inhalt übernehmen (keine andere Tabelle verweist auf sie).
CREATE TABLE shop_mail_outbox_new (
    id            INTEGER PRIMARY KEY,
    order_id      INTEGER REFERENCES shop_orders(id) ON DELETE CASCADE,
    withdrawal_id INTEGER REFERENCES shop_withdrawals(id) ON DELETE CASCADE,
    message_id    INTEGER REFERENCES shop_withdrawal_messages(id) ON DELETE CASCADE,
    kind          TEXT NOT NULL CHECK (kind IN ('confirmation', 'downloads',
                  'withdrawal_receipt', 'withdrawal_operator', 'withdrawal_message')),
    status        TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sending', 'sent', 'failed')),
    attempts      INTEGER NOT NULL DEFAULT 0,
    next_at       TEXT NOT NULL,
    last_error    TEXT NOT NULL DEFAULT '',
    sent_at       TEXT,
    created_at    TEXT NOT NULL DEFAULT (datetime('now')),
    CHECK (order_id IS NOT NULL OR withdrawal_id IS NOT NULL)
);
INSERT INTO shop_mail_outbox_new (id, order_id, kind, status, attempts, next_at, last_error, sent_at, created_at)
    SELECT id, order_id, kind, status, attempts, next_at, last_error, sent_at, created_at FROM shop_mail_outbox;
DROP TABLE shop_mail_outbox;
ALTER TABLE shop_mail_outbox_new RENAME TO shop_mail_outbox;
CREATE INDEX idx_shop_mail_outbox_due ON shop_mail_outbox(status, next_at);
CREATE INDEX idx_shop_mail_outbox_order ON shop_mail_outbox(order_id);
CREATE INDEX idx_shop_mail_outbox_withdrawal ON shop_mail_outbox(withdrawal_id);
