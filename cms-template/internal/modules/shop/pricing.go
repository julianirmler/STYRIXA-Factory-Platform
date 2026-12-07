package shop

import (
	"sort"
	"strings"
	"time"
)

// Preisangaben (Session 5.3, R-PRE-1…4). Feste Gesetzestexte sind Konstanten:
// Themes geben sie nur über den Hook stx:price aus und können sie nicht ändern.
const (
	TextInclVAT       = "inkl. USt."
	TextPlusShipping  = "zzgl. Versand"                                                      // „Versand“ verlinkt auf „Versand & Zahlung“
	TextSmallBusiness = "Umsatzsteuerbefreit – Kleinunternehmer gemäß § 6 Abs. 1 Z 27 UStG." // entschieden 07.12.2026
	TextLowest30      = "Niedrigster Preis der letzten 30 Tage"                              // § 9a PrAG
	TextBasePrice     = "Grundpreis"
)

// baseUnits: Einheit des Inhalts → Bezugsgröße des Grundpreises (1 kg, 1 l,
// 1 m, 1 m², 1 m³, 1 Stück) und Faktor (Inhalt in g/ml → kg/l).
var baseUnits = map[string]struct {
	Label  string
	Factor int64
}{
	"g": {"1 kg", 1000}, "kg": {"1 kg", 1}, "ml": {"1 l", 1000}, "l": {"1 l", 1},
	"m": {"1 m", 1}, "m2": {"1 m²", 1}, "m3": {"1 m³", 1}, "stk": {"1 Stück", 1},
}

// parseMilli liest den Inhalt („0,75“, „500“, „1.5“) in Tausendstel – ohne float.
func parseMilli(s string) (int64, bool) {
	s = strings.Replace(strings.TrimSpace(s), ",", ".", 1)
	whole, frac, _ := strings.Cut(s, ".")
	if whole == "" || len(whole) > 6 || len(frac) > 3 {
		return 0, false
	}
	frac += strings.Repeat("0", 3-len(frac))
	var n int64
	for _, c := range whole + frac {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int64(c-'0')
	}
	return n, n > 0
}

// basePrice berechnet den Grundpreis (R-PRE-2): Preis je Bezugsgröße,
// kaufmännisch auf Cent gerundet. ok = false ohne (gültigen) Inhalt.
func basePrice(price Cents, amount, unit string) (Cents, string, bool) {
	u, ok := baseUnits[unit]
	milli, ok2 := parseMilli(amount)
	if !ok || !ok2 || price < 0 {
		return 0, "", false
	}
	// Preis × Faktor × 1000 / Inhalt in Tausendstel; Grenzen: Preis ≤ 10^10,
	// Faktor·1000 ≤ 10^6 → ≤ 10^16 < 2^63.
	return Cents(divRound(int64(price)*u.Factor*1000, milli)), u.Label, true
}

// pricePoint ist ein Eintrag aus shop_price_history.
type pricePoint struct {
	Price Cents
	At    string // „YYYY-MM-DD HH:MM:SS“ (UTC, SQLite datetime('now'))
	seq   int64  // rowid: Reihenfolge bei gleicher Sekunde
}

const (
	historyLayout = "2006-01-02 15:04:05"
	lowestWindow  = 30 * 24 * time.Hour
)

// lowest30 liefert den Referenzpreis nach § 9a PrAG (R-PRE-3): den niedrigsten
// Preis, der in den 30 Tagen vor dem Beginn des aktuellen Preises galt.
//
//   - Gilt der aktuelle Preis schon 30 Tage oder länger, gab es davor keinen
//     anderen Preis im Zeitraum: Referenz = aktueller Preis.
//   - Fehlt jeder frühere Preis (neues Produkt): Referenz = aktueller Preis.
//
// hist darf unsortiert sein; current ist der Preis der Variante.
func lowest30(hist []pricePoint, current Cents, now time.Time) Cents {
	if len(hist) == 0 {
		return current
	}
	h := append([]pricePoint(nil), hist...)
	sort.SliceStable(h, func(i, j int) bool {
		if h[i].At != h[j].At {
			return h[i].At < h[j].At
		}
		return h[i].seq < h[j].seq
	})
	last := len(h) - 1
	start, err := time.ParseInLocation(historyLayout, h[last].At, time.UTC)
	if err != nil || now.Sub(start) >= lowestWindow {
		return current
	}
	from := start.Add(-lowestWindow).Format(historyLayout)
	lowest, found := Cents(0), false
	for i := 0; i < last; i++ {
		if h[i+1].At <= from || h[i+1].At == h[i].At { // endete vor dem Zeitraum oder galt nie
			continue
		}
		if !found || h[i].Price < lowest {
			lowest, found = h[i].Price, true
		}
	}
	if !found {
		return current
	}
	return lowest
}
