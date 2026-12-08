package shop

import "testing"

func TestTaxFromGross(t *testing.T) {
	cases := []struct {
		gross Cents
		bp    int64
		want  Cents
	}{
		{1200, 2000, 200}, // 12,00 € @20 % → 2,00 €
		{1100, 1000, 100}, // 11,00 € @10 % → 1,00 €
		{1049, 490, 49},   // 10,49 € @4,9 % → 0,49 €
		{1190, 1900, 190}, // DE 19 %
		{500, 0, 0},
	}
	for _, c := range cases {
		if got := TaxFromGross(c.gross, c.bp); got != c.want {
			t.Errorf("TaxFromGross(%d,%d)=%d, want %d", c.gross, c.bp, got, c.want)
		}
	}
}

func TestCalculateMixedRatesWithCoupon(t *testing.T) {
	at20, at49 := TaxKey{"AT", "AT", 2000}, TaxKey{"AT", "AT", 490}
	lines := []Line{
		{SKU: "WEIN-075", Qty: 2, UnitGross: 1490, Tax: at20, Physical: true}, // 29,80 € @20 %
		{SKU: "BROT-01", Qty: 1, UnitGross: 520, Tax: at49, Physical: true},   //  5,20 € @4,9 %
	}
	tot := Calculate(lines, 590, &Coupon{Kind: "percent", Value: 1000}) // 10 %
	if tot.Subtotal != 3500 || tot.Discount != 350 || tot.Total != 3740 {
		t.Fatalf("unexpected totals %+v", tot)
	}
	var sum, gross Cents
	for _, r := range tot.Rates {
		sum += r.Tax
		gross += r.Gross
	}
	if sum != tot.Tax || gross != tot.Total {
		t.Fatalf("tax split %+v != %d / %d", tot.Rates, tot.Tax, tot.Total)
	}
	// Versand 5,90 nach Warenwert: 590·2980/3500 = 5,02 @20 %, 590·520/3500 = 0,88 @4,9 %.
	// 29,80 − 2,98 + 5,02 = 31,84 @20 % → 5,31; 5,20 − 0,52 + 0,88 = 5,56 @4,9 % → 0,26
	want := []TaxLine{{at20, 3184, 531}, {at49, 556, 26}}
	if len(tot.Rates) != 2 || tot.Rates[0] != want[0] || tot.Rates[1] != want[1] {
		t.Fatalf("Töpfe %+v, want %+v", tot.Rates, want)
	}
}

func TestFormat(t *testing.T) {
	if s := Cents(123456).Format("EUR", "de-AT"); s != "€ 1.234,56" {
		t.Error(s)
	}
	if s := Cents(123456).Format("CHF", "de-CH"); s != "CHF 1'234.56" {
		t.Error(s)
	}
	if s := Cents(990).Format("EUR", "de-DE"); s != "9,90 €" {
		t.Error(s)
	}
}

// Versand nach Entgelten (Entscheidung 08.12.2026): nur Waren tragen ihn,
// Rest auf den größten Topf, Summe immer exakt.
func TestCalculateShippingSplit(t *testing.T) {
	at20, at10, de19 := TaxKey{"AT", "AT", 2000}, TaxKey{"AT", "AT", 1000}, TaxKey{"DE", "DE", 1900}
	tests := []struct {
		name     string
		lines    []Line
		shipping Cents
		want     []TaxLine
	}{
		{"nur Download – kein Versand", []Line{{Qty: 1, UnitGross: 1000, Tax: at20}}, 590,
			[]TaxLine{{at20, 1000, 167}}},
		{"Ware + Dienstleistung gleicher Satz", []Line{{Qty: 1, UnitGross: 1000, Tax: at20, Physical: true}, {Qty: 1, UnitGross: 5000, Tax: at20}}, 600,
			[]TaxLine{{at20, 6600, 1100}}},
		{"drei gleiche Anteile mit Rest", []Line{{Qty: 1, UnitGross: 100, Tax: at20, Physical: true}, {Qty: 1, UnitGross: 100, Tax: at10, Physical: true}, {Qty: 1, UnitGross: 100, Tax: de19, Physical: true}}, 100,
			// je 33 + Rest 1 an den ersten größten (sortiert: AT 20 %, AT 10 %, DE)
			[]TaxLine{{at20, 134, 22}, {at10, 133, 12}, {de19, 133, 21}}},
		{"OSS: Ware DE, Dienstleistung AT", []Line{{Qty: 1, UnitGross: 11900, Tax: de19, Physical: true}, {Qty: 1, UnitGross: 6000, Tax: at20}}, 490,
			[]TaxLine{{at20, 6000, 1000}, {de19, 12390, 1978}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tot := Calculate(tc.lines, tc.shipping, nil)
			var gross Cents
			for _, r := range tot.Rates {
				gross += r.Gross
			}
			if gross != tot.Total {
				t.Fatalf("Summe der Töpfe %d ≠ Gesamt %d", gross, tot.Total)
			}
			if len(tot.Rates) != len(tc.want) {
				t.Fatalf("Töpfe %+v, want %+v", tot.Rates, tc.want)
			}
			for i := range tc.want {
				if tot.Rates[i] != tc.want[i] {
					t.Fatalf("Töpfe %+v, want %+v", tot.Rates, tc.want)
				}
			}
		})
	}
}
