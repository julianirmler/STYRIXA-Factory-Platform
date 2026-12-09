-- STYRIXA Shop – Rechnungen, Rechnungskorrekturen, Erstattungen (Session 5.8)

-- Belege aus 001 waren unbenutzt (keine Daten). Neu, weil je Bestellung eine
-- Rechnung und beliebig viele Korrekturen entstehen. data_json ist der
-- vollständige, unveränderliche Snapshot (Betreiber, Kunde, Zeilen, Steuern);
-- das PDF liegt unter <data>/shop-invoices/<number>.pdf und lässt sich daraus
-- neu erzeugen. Belege werden nie gelöscht (R-RE-2, 7 Jahre BAO).
DROP TABLE shop_invoices;
DROP TABLE shop_invoice_counter;

CREATE TABLE shop_invoice_counter (
    kind  TEXT NOT NULL CHECK (kind IN ('invoice', 'credit_note')),
    year  INTEGER NOT NULL,
    last  INTEGER NOT NULL,
    PRIMARY KEY (kind, year)
);

-- Erstattungen: requested → (Stripe) → done | failed. attempt_key ist der
-- Idempotenzschlüssel bei Stripe – ein erneuter Versuch erstattet nie doppelt.
CREATE TABLE shop_refunds (
    id               INTEGER PRIMARY KEY,
    order_id         INTEGER NOT NULL REFERENCES shop_orders(id) ON DELETE RESTRICT,
    status           TEXT NOT NULL DEFAULT 'requested' CHECK (status IN ('requested', 'done', 'failed')),
    mode             TEXT NOT NULL CHECK (mode IN ('stripe', 'record')), -- record = außerhalb erstattet, nur erfassen
    amount_cents     INTEGER NOT NULL CHECK (amount_cents > 0),
    shipping_cents   INTEGER NOT NULL DEFAULT 0,
    reason           TEXT NOT NULL DEFAULT '',
    provider_ref     TEXT NOT NULL DEFAULT '',  -- z. B. Stripe re_…
    error            TEXT NOT NULL DEFAULT '',
    created_at       TEXT NOT NULL DEFAULT (datetime('now')),
    done_at          TEXT
);
CREATE INDEX idx_shop_refunds_order ON shop_refunds(order_id);
CREATE INDEX idx_shop_refunds_done ON shop_refunds(status, done_at);

CREATE TABLE shop_refund_items (
    refund_id      INTEGER NOT NULL REFERENCES shop_refunds(id) ON DELETE CASCADE,
    order_item_id  INTEGER NOT NULL REFERENCES shop_order_items(id) ON DELETE RESTRICT,
    qty            INTEGER NOT NULL CHECK (qty > 0),
    gross_cents    INTEGER NOT NULL,
    tax_cents      INTEGER NOT NULL,
    PRIMARY KEY (refund_id, order_item_id)
);

-- Steuertöpfe der Erstattung (Gegenstück zu shop_order_taxes) für OSS und Schwelle.
CREATE TABLE shop_refund_taxes (
    refund_id      INTEGER NOT NULL REFERENCES shop_refunds(id) ON DELETE CASCADE,
    supply_country TEXT NOT NULL,
    tax_country    TEXT NOT NULL,
    rate_bp        INTEGER NOT NULL,
    gross_cents    INTEGER NOT NULL,
    tax_cents      INTEGER NOT NULL,
    PRIMARY KEY (refund_id, supply_country, tax_country, rate_bp)
);

CREATE TABLE shop_invoices (
    id              INTEGER PRIMARY KEY,
    order_id        INTEGER NOT NULL REFERENCES shop_orders(id) ON DELETE RESTRICT,
    kind            TEXT NOT NULL CHECK (kind IN ('invoice', 'credit_note')),
    number          TEXT NOT NULL UNIQUE,
    issued_at       TEXT NOT NULL,            -- UTC, historyLayout
    ref_invoice_id  INTEGER REFERENCES shop_invoices(id) ON DELETE RESTRICT,
    refund_id       INTEGER REFERENCES shop_refunds(id) ON DELETE RESTRICT,
    total_cents     INTEGER NOT NULL,
    tax_cents       INTEGER NOT NULL,
    data_json       TEXT NOT NULL,
    pdf_sha256      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_shop_invoices_order ON shop_invoices(order_id);
CREATE UNIQUE INDEX idx_shop_invoices_one_per_order ON shop_invoices(order_id) WHERE kind = 'invoice';
CREATE UNIQUE INDEX idx_shop_invoices_refund ON shop_invoices(refund_id) WHERE refund_id IS NOT NULL;

ALTER TABLE shop_orders ADD COLUMN shipped_at TEXT;
-- Bestellungen, die vor 5.8 schon geliefert bzw. abgeschlossen waren, bekommen
-- nachträglich keine Rechnung (wurde ggf. außerhalb des CMS ausgestellt).
ALTER TABLE shop_orders ADD COLUMN invoice_skip INTEGER NOT NULL DEFAULT 0;
UPDATE shop_orders SET invoice_skip = 1
    WHERE status IN ('shipped', 'completed', 'cancelled', 'refunded')
       OR (payment_status IN ('paid', 'partially_refunded', 'refunded') AND NOT EXISTS (SELECT 1 FROM shop_order_items i WHERE i.order_id = shop_orders.id AND i.product_type = 'physical'));
-- Laut Zahlungsanbieter insgesamt erstattet (Webhook) – liegt der Wert über den
-- erfassten Erstattungen, wurde außerhalb des Shops erstattet (Aufgabe).
ALTER TABLE shop_orders ADD COLUMN provider_refunded_cents INTEGER NOT NULL DEFAULT 0;

-- Mail-Warteschlange um Belege und Erstattungen erweitern (Neuanlage wie in 007).
CREATE TABLE shop_mail_outbox_new (
    id            INTEGER PRIMARY KEY,
    order_id      INTEGER REFERENCES shop_orders(id) ON DELETE CASCADE,
    withdrawal_id INTEGER REFERENCES shop_withdrawals(id) ON DELETE CASCADE,
    message_id    INTEGER REFERENCES shop_withdrawal_messages(id) ON DELETE CASCADE,
    invoice_id    INTEGER REFERENCES shop_invoices(id) ON DELETE CASCADE,
    refund_id     INTEGER REFERENCES shop_refunds(id) ON DELETE CASCADE,
    kind          TEXT NOT NULL CHECK (kind IN ('confirmation', 'downloads',
                  'withdrawal_receipt', 'withdrawal_operator', 'withdrawal_message',
                  'invoice', 'credit_note', 'refund')),
    status        TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sending', 'sent', 'failed')),
    attempts      INTEGER NOT NULL DEFAULT 0,
    next_at       TEXT NOT NULL,
    last_error    TEXT NOT NULL DEFAULT '',
    sent_at       TEXT,
    created_at    TEXT NOT NULL DEFAULT (datetime('now')),
    CHECK (order_id IS NOT NULL OR withdrawal_id IS NOT NULL)
);
INSERT INTO shop_mail_outbox_new (id, order_id, withdrawal_id, message_id, kind, status, attempts, next_at, last_error, sent_at, created_at)
    SELECT id, order_id, withdrawal_id, message_id, kind, status, attempts, next_at, last_error, sent_at, created_at FROM shop_mail_outbox;
DROP TABLE shop_mail_outbox;
ALTER TABLE shop_mail_outbox_new RENAME TO shop_mail_outbox;
CREATE INDEX idx_shop_mail_outbox_due ON shop_mail_outbox(status, next_at);
CREATE INDEX idx_shop_mail_outbox_order ON shop_mail_outbox(order_id);
CREATE INDEX idx_shop_mail_outbox_withdrawal ON shop_mail_outbox(withdrawal_id);
