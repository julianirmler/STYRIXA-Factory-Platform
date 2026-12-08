-- STYRIXA Shop – Steuern EU/OSS (Session 5.4, R-STE-1/2)
--
-- Startwerte der Steuersätze aller EU-Länder (Stand 08.12.2026, abgeglichen mit
-- EuroCompta und Eurofiscalis). STARTWERTE – vom Betreiber bzw. der
-- Steuerberatung zu prüfen und im Admin (Shop · Steuern) zu pflegen.
--
-- Steuerklassen sind eine Vereinfachung, kein Gesetzesbegriff:
--   standard  = Normalsatz
--   reduced   = allgemeiner ermäßigter Satz (in AT 10 %; anderswo der niedrigste
--               reguläre ermäßigte Satz – welche Waren darunterfallen, regelt
--               jedes Land selbst)
--   reduced13 = AT 13 % (andere Länder: vom Betreiber anzulegen, falls benötigt)
--   food      = Grundnahrungsmittel (in AT 4,9 % nach Anlage 3 UStG; anderswo
--               der Satz für Grundnahrungsmittel wie Brot, Milch, Obst)
--   zero      = 0 % in allen Ländern (ohne Eintrag in dieser Tabelle)
-- Fehlt für ein Land eine benötigte Klasse, meldet die Bereitschaftsprüfung das
-- und die Kasse bleibt gesperrt – es wird nie auf einen anderen Satz ausgewichen.

INSERT INTO shop_tax_rates (country, tax_class, rate_bp, valid_from) VALUES
    ('BE','standard',2100,'2025-01-01'), ('BE','reduced', 600,'2025-01-01'), ('BE','food', 600,'2025-01-01'),
    ('BG','standard',2000,'2025-01-01'), ('BG','reduced', 900,'2025-01-01'), ('BG','food',2000,'2025-01-01'),
    ('CY','standard',1900,'2025-01-01'), ('CY','reduced', 500,'2025-01-01'), ('CY','food', 500,'2025-01-01'),
    ('CZ','standard',2100,'2025-01-01'), ('CZ','reduced',1200,'2025-01-01'), ('CZ','food',1200,'2025-01-01'),
    ('DK','standard',2500,'2025-01-01'), ('DK','reduced',2500,'2025-01-01'), ('DK','food',2500,'2025-01-01'),
    ('EE','standard',2200,'2025-01-01'), ('EE','reduced', 900,'2025-01-01'), ('EE','food',2200,'2025-01-01'),
    ('EE','standard',2400,'2025-07-01'), ('EE','food',2400,'2025-07-01'),
    ('FI','standard',2550,'2025-01-01'), ('FI','reduced',1400,'2025-01-01'), ('FI','food',1400,'2025-01-01'),
    ('FI','reduced',1350,'2026-01-01'), ('FI','food',1350,'2026-01-01'),
    ('FR','standard',2000,'2025-01-01'), ('FR','reduced', 550,'2025-01-01'), ('FR','food', 550,'2025-01-01'),
    ('GR','standard',2400,'2025-01-01'), ('GR','reduced', 600,'2025-01-01'), ('GR','food',1300,'2025-01-01'),
    ('HR','standard',2500,'2025-01-01'), ('HR','reduced', 500,'2025-01-01'), ('HR','food', 500,'2025-01-01'),
    ('HU','standard',2700,'2025-01-01'), ('HU','reduced', 500,'2025-01-01'), ('HU','food', 500,'2025-01-01'),
    ('IE','standard',2300,'2025-01-01'), ('IE','reduced', 900,'2025-01-01'), ('IE','food',   0,'2025-01-01'),
    ('IT','standard',2200,'2025-01-01'), ('IT','reduced', 500,'2025-01-01'), ('IT','food', 400,'2025-01-01'),
    ('LT','standard',2100,'2025-01-01'), ('LT','reduced', 500,'2025-01-01'), ('LT','food',2100,'2025-01-01'),
    ('LU','standard',1700,'2025-01-01'), ('LU','reduced', 800,'2025-01-01'), ('LU','food', 300,'2025-01-01'),
    ('LV','standard',2100,'2025-01-01'), ('LV','reduced', 500,'2025-01-01'), ('LV','food',2100,'2025-01-01'),
    ('LV','food',1200,'2026-07-01'),
    ('MT','standard',1800,'2025-01-01'), ('MT','reduced', 500,'2025-01-01'), ('MT','food',   0,'2025-01-01'),
    ('NL','standard',2100,'2025-01-01'), ('NL','reduced', 900,'2025-01-01'), ('NL','food', 900,'2025-01-01'),
    ('PL','standard',2300,'2025-01-01'), ('PL','reduced', 500,'2025-01-01'), ('PL','food', 500,'2025-01-01'),
    ('PT','standard',2300,'2025-01-01'), ('PT','reduced', 600,'2025-01-01'), ('PT','food', 600,'2025-01-01'),
    ('RO','standard',1900,'2025-01-01'), ('RO','reduced', 900,'2025-01-01'), ('RO','food', 900,'2025-01-01'),
    ('RO','standard',2100,'2025-08-01'), ('RO','reduced',1100,'2025-08-01'), ('RO','food',1100,'2025-08-01'),
    ('SE','standard',2500,'2025-01-01'), ('SE','reduced', 600,'2025-01-01'), ('SE','food',1200,'2025-01-01'),
    ('SE','food', 600,'2026-04-01'),
    ('SI','standard',2200,'2025-01-01'), ('SI','reduced', 950,'2025-01-01'), ('SI','food', 950,'2025-01-01'),
    ('SK','standard',2300,'2025-01-01'), ('SK','reduced', 500,'2025-01-01'), ('SK','food', 500,'2025-01-01'),
    ('ES','standard',2100,'2025-01-01'), ('ES','reduced',1000,'2025-01-01'), ('ES','food', 400,'2025-01-01');

-- Abgelöste Sätze schließen (die Abfrage nimmt ohnehin den jüngsten gültigen
-- Eintrag; valid_to dient der Nachvollziehbarkeit im Admin).
UPDATE shop_tax_rates SET valid_to = (
    SELECT date(MIN(n.valid_from), '-1 day') FROM shop_tax_rates n
    WHERE n.country = shop_tax_rates.country AND n.tax_class = shop_tax_rates.tax_class
      AND n.valid_from > shop_tax_rates.valid_from)
WHERE valid_to IS NULL AND EXISTS (
    SELECT 1 FROM shop_tax_rates n
    WHERE n.country = shop_tax_rates.country AND n.tax_class = shop_tax_rates.tax_class
      AND n.valid_from > shop_tax_rates.valid_from);

-- Ort der Leistung: Dienstleistungen werden am Sitz des Shops besteuert
-- (§ 3a Abs. 7 UStG), elektronisch erbrachte wie Downloads am Wohnsitz des
-- Kunden (§ 3a Abs. 13 UStG). Entschieden 08.12.2026: Schalter je Produkt.
ALTER TABLE shop_products ADD COLUMN electronic INTEGER NOT NULL DEFAULT 0 CHECK (electronic IN (0, 1));

-- Zahlungseingang: bestimmt das Quartal der OSS-Meldung und die Schwelle.
ALTER TABLE shop_orders ADD COLUMN paid_at TEXT;
CREATE INDEX idx_shop_orders_paid_at ON shop_orders(paid_at);

-- Steuer je Bestellung, aufgeteilt nach Leistungsort, Steuerland und Satz
-- (inkl. Versand und anteiligem Rabatt) – Snapshot für Rechnung (5.8),
-- OSS-Export und Schwelle. Geschrieben vom Checkout (5.5).
CREATE TABLE shop_order_taxes (
    order_id       INTEGER NOT NULL REFERENCES shop_orders(id) ON DELETE CASCADE,
    supply_country TEXT NOT NULL,   -- Ort der Leistung (Lieferland bzw. Wohnsitz/Sitz)
    tax_country    TEXT NOT NULL,   -- Land, dessen USt gilt (mit OSS = Ort der Leistung)
    rate_bp        INTEGER NOT NULL CHECK (rate_bp BETWEEN 0 AND 10000),
    gross_cents    INTEGER NOT NULL,
    tax_cents      INTEGER NOT NULL,
    PRIMARY KEY (order_id, supply_country, tax_country, rate_bp)
);
