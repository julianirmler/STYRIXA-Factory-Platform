-- STYRIXA Shop – Warenkorb und Checkout (Session 5.5, FAGG § 8)

-- Versandart mit dem Hinweis „Zustellung nur an Erwachsene“ (Entscheidung
-- 03.12.2026; die Altersprüfung bei der Zustellung ist Betreiberpflicht).
-- shop_shipping_methods.tax_class wird nicht mehr genutzt: Versandkosten
-- folgen den Waren und werden nach Entgelten aufgeteilt (Entscheidung 08.12.2026).
ALTER TABLE shop_shipping_methods ADD COLUMN adult_only INTEGER NOT NULL DEFAULT 0 CHECK (adult_only IN (0, 1));

-- Bestellung: Zugang zur Danke-Seite ohne Login, Überverkauf bei Zahlung,
-- Altersgrenze (Vermerk Lieferschein), Länder für Steuer und Lieferung.
ALTER TABLE shop_orders ADD COLUMN public_token TEXT;
CREATE UNIQUE INDEX idx_shop_orders_public_token ON shop_orders(public_token);
ALTER TABLE shop_orders ADD COLUMN oversold INTEGER NOT NULL DEFAULT 0 CHECK (oversold IN (0, 1));
ALTER TABLE shop_orders ADD COLUMN min_age INTEGER NOT NULL DEFAULT 0;
ALTER TABLE shop_orders ADD COLUMN billing_country TEXT NOT NULL DEFAULT '';
ALTER TABLE shop_orders ADD COLUMN ship_country TEXT NOT NULL DEFAULT '';
-- Dienstleistungen: Beginn vor Ablauf der Widerrufsfrist verlangt (R-BST-7)
ALTER TABLE shop_orders ADD COLUMN service_early INTEGER NOT NULL DEFAULT 0 CHECK (service_early IN (0, 1));

-- Positionen: Snapshot dessen, was beim Bestellen galt (R-SYS-2)
ALTER TABLE shop_order_items ADD COLUMN product_id INTEGER;
ALTER TABLE shop_order_items ADD COLUMN product_type TEXT NOT NULL DEFAULT 'physical';
ALTER TABLE shop_order_items ADD COLUMN variant_name TEXT NOT NULL DEFAULT '';
ALTER TABLE shop_order_items ADD COLUMN delivery_days INTEGER NOT NULL DEFAULT 0;
ALTER TABLE shop_order_items ADD COLUMN supply_country TEXT NOT NULL DEFAULT '';
ALTER TABLE shop_order_items ADD COLUMN tax_country TEXT NOT NULL DEFAULT '';
ALTER TABLE shop_order_items ADD COLUMN track_stock INTEGER NOT NULL DEFAULT 0;

-- Abgegebene Zustimmungen mit dem exakt angezeigten Wortlaut und Zeitstempel
-- (R-INF-8, R-BST-6/7/8).
CREATE TABLE shop_order_consents (
    order_id  INTEGER NOT NULL REFERENCES shop_orders(id) ON DELETE CASCADE,
    kind      TEXT NOT NULL,   -- terms | digital_start | digital_loss | service_start | service_ack | age
    text      TEXT NOT NULL,
    given_at  TEXT NOT NULL,   -- UTC, RFC 3339
    PRIMARY KEY (order_id, kind)
);

-- Fassungen der Rechtstexte zum Zeitpunkt der Bestellung (R-SYS-2):
-- revision_id aus content_legal_versions (LegalPages.Current).
CREATE TABLE shop_order_legal (
    order_id     INTEGER NOT NULL REFERENCES shop_orders(id) ON DELETE CASCADE,
    kind         TEXT NOT NULL,   -- agb | widerrufsbelehrung | widerrufsformular | datenschutz
    revision_id  INTEGER NOT NULL,
    PRIMARY KEY (order_id, kind)
);
