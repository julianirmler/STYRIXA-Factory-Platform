package shop

import "sort"

// Line ist eine Warenkorb-Position mit bereits ermitteltem Steuertopf
// (TaxRule.Key).
type Line struct {
	SKU       string
	Title     string
	Qty       int64
	UnitGross Cents
	Tax       TaxKey
	Physical  bool // Ware: trägt anteilig die Versandkosten
}

// Coupon (vereinfachte Sicht auf shop_coupons).
type Coupon struct {
	Code          string
	Kind          string // percent | fixed | free_shipping
	Value         int64
	MinOrderCents Cents
}

// TaxLine ist ein Steuertopf: Brutto und enthaltene USt je Leistungsort,
// Steuerland und Satz – so in shop_order_taxes gespeichert.
type TaxLine struct {
	TaxKey
	Gross Cents
	Tax   Cents
}

// Totals ist das Ergebnis der Berechnung – wird 1:1 in shop_orders geschrieben.
type Totals struct {
	Subtotal Cents
	Discount Cents
	Shipping Cents
	Tax      Cents
	Total    Cents
	Rates    []TaxLine // sortiert; für Rechnung (USt je Satz), OSS-Export und Schwelle
}

// Calculate berechnet Summen. Rabatte werden anteilig auf die Steuertöpfe
// verteilt, damit die ausgewiesene USt je Satz korrekt bleibt. Versandkosten
// sind eine Nebenleistung der gelieferten Waren: Sie werden im Verhältnis der
// Warenwerte (brutto) auf die Töpfe der physischen Positionen aufgeteilt
// (Entscheidung 08.12.2026, „nach Entgelten“). Ohne Ware gibt es keinen Versand.
func Calculate(lines []Line, shipping Cents, c *Coupon) Totals {
	var t Totals
	gross := map[TaxKey]Cents{}
	goods := map[TaxKey]Cents{} // Warenwert je Topf: Schlüssel für den Versand
	var goodsTotal Cents
	for _, l := range lines {
		g := l.UnitGross * Cents(l.Qty)
		t.Subtotal += g
		gross[l.Tax] += g
		if l.Physical {
			goods[l.Tax] += g
			goodsTotal += g
		}
	}
	if goodsTotal == 0 {
		shipping = 0
	}

	if c != nil && t.Subtotal >= c.MinOrderCents {
		switch c.Kind {
		case "percent":
			t.Discount = Cents(divRound(int64(t.Subtotal)*c.Value, 10000))
		case "fixed":
			t.Discount = min(Cents(c.Value), t.Subtotal)
		case "free_shipping":
			shipping = 0
		}
	}

	// Rabatt proportional auf die Töpfe verteilen; Rundungsrest auf den größten
	// Topf (bei Gleichstand der erste in fester Reihenfolge).
	if t.Discount > 0 && t.Subtotal > 0 {
		keys := sortedKeys(gross)
		biggest := keys[0]
		for _, k := range keys {
			if gross[k] > gross[biggest] {
				biggest = k
			}
		}
		var given Cents
		for _, k := range keys {
			g := gross[k]
			share := Cents(divRound(int64(t.Discount)*int64(g), int64(t.Subtotal)))
			gross[k] = g - share
			given += share
		}
		gross[biggest] -= t.Discount - given
	}

	if shipping > 0 {
		for k, v := range distribute(shipping, goods, goodsTotal) {
			gross[k] += v
		}
	}
	t.Shipping = shipping

	for _, k := range sortedKeys(gross) {
		g := gross[k]
		tax := TaxFromGross(g, k.RateBP)
		t.Rates = append(t.Rates, TaxLine{TaxKey: k, Gross: g, Tax: tax})
		t.Tax += tax
	}
	t.Total = t.Subtotal - t.Discount + t.Shipping
	return t
}

// distribute teilt amount im Verhältnis weights (Summe total) auf, kaufmännisch
// gerundet; der Rundungsrest geht auf das größte Gewicht (bei Gleichstand das
// erste in fester Reihenfolge). Die Summe der Anteile ist immer amount.
func distribute(amount Cents, weights map[TaxKey]Cents, total Cents) map[TaxKey]Cents {
	out := map[TaxKey]Cents{}
	if total <= 0 || len(weights) == 0 {
		return out
	}
	keys := sortedKeys(weights)
	biggest := keys[0]
	var given Cents
	for _, k := range keys {
		if weights[k] > weights[biggest] {
			biggest = k
		}
		share := Cents(divRound(int64(amount)*int64(weights[k]), int64(total)))
		out[k] = share
		given += share
	}
	out[biggest] += amount - given
	return out
}

func sortedKeys(m map[TaxKey]Cents) []TaxKey {
	keys := make([]TaxKey, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.Country != b.Country {
			return a.Country < b.Country
		}
		if a.Supply != b.Supply {
			return a.Supply < b.Supply
		}
		return a.RateBP > b.RateBP
	})
	return keys
}
