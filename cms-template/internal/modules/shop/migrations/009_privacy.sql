-- STYRIXA Shop – Kundendaten und DSGVO (Session 5.9)

-- Anonymisiert (R-DSG-3): E-Mail und Adressen ersetzt, Beträge, Steuern und
-- Belege bleiben (7 Jahre, § 132 BAO). UTC, historyLayout.
ALTER TABLE shop_orders ADD COLUMN anonymized_at TEXT;
ALTER TABLE shop_withdrawals ADD COLUMN anonymized_at TEXT;

-- Nach Ablauf der Aufbewahrungsfrist bereinigt der Job shop.retention den
-- Empfänger im Beleg-Snapshot anonymisierter Bestellungen und löscht das PDF.
ALTER TABLE shop_invoices ADD COLUMN recipient_cleared_at TEXT;

CREATE INDEX idx_shop_orders_email ON shop_orders(customer_email COLLATE NOCASE);
