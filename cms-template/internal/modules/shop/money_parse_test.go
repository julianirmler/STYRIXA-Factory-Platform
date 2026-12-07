package shop

import "testing"

func TestParseCents(t *testing.T) {
	tests := []struct {
		in   string
		want Cents
		ok   bool
	}{
		{"12", 1200, true},
		{"12,9", 1290, true},
		{"12,90", 1290, true},
		{"12.90", 1290, true},
		{"0,05", 5, true},
		{"1.234,56", 123456, true},
		{"1,234.56", 123456, true},
		{"1.234", 123400, true},
		{"1.234.567,89", 123456789, true},
		{"€ 12,90", 1290, true},
		{"12,90 EUR", 1290, true},
		{" 7 ", 700, true},
		{"", 0, false},
		{"abc", 0, false},
		{"-5", 0, false},
		{"12,999", 0, false},
		{"12,", 0, false},
		{",50", 0, false},
		{"1.23.4", 0, false},
		{"12,34,56", 0, false},
		{"1e3", 0, false},
		{"9999999999999", 0, false},
	}
	for _, tc := range tests {
		got, ok := ParseCents(tc.in)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("ParseCents(%q) = %d, %v; want %d, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
	for _, c := range []Cents{0, 5, 1290, 123456} {
		if got, ok := ParseCents(c.Input()); !ok || got != c {
			t.Errorf("Input/ParseCents %d → %q → %d", c, c.Input(), got)
		}
	}
}
