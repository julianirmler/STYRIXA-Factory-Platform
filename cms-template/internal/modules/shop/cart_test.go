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
		{SKU: "WEIN-075", Qty: 2, UnitGross: 1490, Tax: at20}, // 29,80 € @20 %
		{SKU: "BROT-01", Qty: 1, UnitGross: 520, Tax: at49},   //  5,20 € @4,9 %
	}
	tot := Calculate(lines, 590, at20, &Coupon{Kind: "percent", Value: 1000}) // 10 %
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
	// 29,80 − 2,98 + 5,90 = 32,72 @20 %; 5,20 − 0,52 = 4,68 @4,9 %
	want := []TaxLine{{at20, 3272, 545}, {at49, 468, 22}}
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
