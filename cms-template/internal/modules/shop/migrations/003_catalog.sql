-- STYRIXA Shop – Produkt- und Kategorie-Admin (Session 5.2)
-- Pflichtangaben je Produkt (RECHTSRAHMEN-AT.md): Lieferzeit (R-LIE-1),
-- Altersgrenze, Herstellergarantie (R-LBL-2), Speditionsware (R-INF-5),
-- Widerrufsausschluss (§ 18 Abs. 1 FAGG, R-INF-6), private Download-Dateien.

-- Produkttext ist ab jetzt Editor.js-JSON (wie Content-Seiten); body_html war
-- bisher ungenutzt (Admin war Platzhalter).
ALTER TABLE shop_products DROP COLUMN body_html;
ALTER TABLE shop_products ADD COLUMN body TEXT NOT NULL DEFAULT '';

-- Lieferzeit in Tagen; ohne Vereinbarung höchstens 30 (§ 7a KSchG)
ALTER TABLE shop_products ADD COLUMN delivery_days INTEGER NOT NULL DEFAULT 3
    CHECK (delivery_days BETWEEN 1 AND 30);
-- Altersgrenze: 0 = keine, 16, 18 (Altersbestätigung an der Kasse ab 5.5)
ALTER TABLE shop_products ADD COLUMN min_age INTEGER NOT NULL DEFAULT 0
    CHECK (min_age IN (0, 16, 18));
-- Kostenlose Herstellergarantie; Garantielabel nur bei > 24 Monaten (R-LBL-2)
ALTER TABLE shop_products ADD COLUMN warranty_months INTEGER NOT NULL DEFAULT 0
    CHECK (warranty_months BETWEEN 0 AND 600);
ALTER TABLE shop_products ADD COLUMN warranty_brand TEXT NOT NULL DEFAULT '';
ALTER TABLE shop_products ADD COLUMN warranty_model TEXT NOT NULL DEFAULT '';
-- Speditionsware: nicht per Post rücksendbar, Rücksendekosten in Cent (R-INF-5)
ALTER TABLE shop_products ADD COLUMN freight INTEGER NOT NULL DEFAULT 0 CHECK (freight IN (0, 1));
ALTER TABLE shop_products ADD COLUMN return_cost_cents INTEGER CHECK (return_cost_cents >= 0);
-- Grund für den Ausschluss des Widerrufsrechts (Code aus withdrawalExclusions, '' = keiner)
ALTER TABLE shop_products ADD COLUMN withdrawal_exclusion TEXT NOT NULL DEFAULT '';

-- Private Download-Dateien: liegen unter <data>/shop-downloads/<file_key>
-- (0600), es gibt keine öffentliche Route. Auslieferung erst nach Zahlung über
-- signierte Links (Session 5.6).
CREATE TABLE shop_downloads (
    id          INTEGER PRIMARY KEY,
    product_id  INTEGER NOT NULL REFERENCES shop_products(id) ON DELETE CASCADE,
    variant_id  INTEGER REFERENCES shop_variants(id) ON DELETE CASCADE, -- NULL = alle Varianten
    file_key    TEXT NOT NULL UNIQUE,   -- Zufallsname im Datenordner
    name        TEXT NOT NULL,          -- Dateiname für den Kunden
    size_bytes  INTEGER NOT NULL CHECK (size_bytes > 0),
    sha256      TEXT NOT NULL,
    created_at  TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX idx_shop_downloads_product ON shop_downloads(product_id);

CREATE INDEX idx_shop_price_history_variant ON shop_price_history(variant_id, changed_at);
