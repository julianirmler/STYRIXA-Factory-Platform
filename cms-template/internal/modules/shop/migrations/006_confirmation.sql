-- STYRIXA Shop – Bestellbestätigung auf dauerhaftem Datenträger (Session 5.6)

-- Mail-Warteschlange (CGI-tauglich): Einträge entstehen in derselben
-- Transaktion wie das Ereignis (Bestellung, Zahlung), versendet wird nach der
-- Antwort (core.Defer) oder später durch den Lazy-Job shop.mail. Die Mail wird
-- bei jedem Versuch aus dem Bestell-Snapshot neu gebaut – keine Kopie in der DB.
CREATE TABLE shop_mail_outbox (
    id          INTEGER PRIMARY KEY,
    order_id    INTEGER NOT NULL REFERENCES shop_orders(id) ON DELETE CASCADE,
    kind        TEXT NOT NULL CHECK (kind IN ('confirmation', 'downloads')),
    status      TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sending', 'sent', 'failed')),
    attempts    INTEGER NOT NULL DEFAULT 0,
    next_at     TEXT NOT NULL,              -- UTC, historyLayout
    last_error  TEXT NOT NULL DEFAULT '',   -- ohne Adressen
    sent_at     TEXT,
    created_at  TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX idx_shop_mail_outbox_due ON shop_mail_outbox(status, next_at);
CREATE INDEX idx_shop_mail_outbox_order ON shop_mail_outbox(order_id);

-- Garantielabel als JPEG für das PDF: erzeugt der Browser (Canvas, ADR-001),
-- der Server legt es inhaltsadressiert unter <data>/shop-labels/<sha256>.jpg ab.
-- label_src = Werte, aus denen das Bild entstand („Jahre|Marke|Modell“) –
-- passt er nicht mehr, ist das Bild veraltet.
ALTER TABLE shop_products ADD COLUMN label_jpeg TEXT NOT NULL DEFAULT '';
ALTER TABLE shop_products ADD COLUMN label_src TEXT NOT NULL DEFAULT '';

-- Snapshot der Position: Garantie beim Bestellen (für Label und Text im PDF)
ALTER TABLE shop_order_items ADD COLUMN warranty_months INTEGER NOT NULL DEFAULT 0;
ALTER TABLE shop_order_items ADD COLUMN warranty_brand TEXT NOT NULL DEFAULT '';
ALTER TABLE shop_order_items ADD COLUMN warranty_model TEXT NOT NULL DEFAULT '';
ALTER TABLE shop_order_items ADD COLUMN label_jpeg TEXT NOT NULL DEFAULT '';

-- Download-Berechtigungen: entstehen bei Zahlung, 30 Tage, 10 Abrufe
-- (Entscheidung 08.12.2026). Der Link trägt id + Ablauf + HMAC.
CREATE TABLE shop_download_grants (
    id             INTEGER PRIMARY KEY,
    order_id       INTEGER NOT NULL REFERENCES shop_orders(id) ON DELETE CASCADE,
    order_item_id  INTEGER NOT NULL REFERENCES shop_order_items(id) ON DELETE CASCADE,
    download_id    INTEGER NOT NULL REFERENCES shop_downloads(id) ON DELETE CASCADE,
    expires_at     INTEGER NOT NULL,       -- Unix-Sekunden (Teil der Signatur)
    max_uses       INTEGER NOT NULL DEFAULT 10,
    uses           INTEGER NOT NULL DEFAULT 0,
    created_at     TEXT NOT NULL DEFAULT (datetime('now')),
    UNIQUE (order_item_id, download_id)
);
CREATE INDEX idx_shop_download_grants_order ON shop_download_grants(order_id);
