package shop

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Steuern EU/OSS (Session 5.4, R-STE-1). Bruttopreise sind in allen Ländern
// gleich (ADR-007); die USt wird je Position mit dem Satz des Steuerlands
// herausgerechnet.

var (
	// ErrNoTaxRate: kein Satz für Land/Klasse/Datum hinterlegt.
	ErrNoTaxRate = errors.New("shop: kein Steuersatz hinterlegt")
	// ErrCountryNotEU: v1 verkauft nur innerhalb der EU (entschieden 08.12.2026).
	ErrCountryNotEU = errors.New("shop: Land außerhalb der EU wird nicht beliefert")
	// ErrSmallBusinessOSS: Kleinunternehmer und OSS schließen sich aus (entschieden 08.12.2026).
	ErrSmallBusinessOSS = errors.New("shop: Kleinunternehmerregelung und OSS gleichzeitig aktiv")
)

// OSSThreshold ist die EU-weite Lieferschwelle für Fernverkäufe und
// elektronische Dienstleistungen (Art. 59c MwStSystRL): 10.000 € netto.
const OSSThreshold Cents = 1_000_000

// TaxRate liest den am Stichtag gültigen Satz in Basispunkten aus shop_tax_rates.
// Klasse „zero“ ist überall 0 %.
func TaxRate(ctx context.Context, db *sql.DB, country, class string, at time.Time) (int64, error) {
	if class == "zero" {
		return 0, nil
	}
	day := at.Format("2006-01-02")
	var bp int64
	err := db.QueryRowContext(ctx, `
		SELECT rate_bp FROM shop_tax_rates
		WHERE country = ? AND tax_class = ? AND valid_from <= ?
		  AND (valid_to IS NULL OR valid_to >= ?)
		ORDER BY valid_from DESC LIMIT 1`, country, class, day, day).Scan(&bp)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNoTaxRate
	}
	return bp, err
}

// TaxFromGross rechnet die enthaltene USt aus einem Bruttobetrag heraus.
// 12,00 € brutto bei 20 % → 2,00 € USt.
func TaxFromGross(gross Cents, rateBP int64) Cents {
	if rateBP == 0 {
		return 0
	}
	net := divRound(int64(gross)*10000, 10000+rateBP)
	return gross - Cents(net)
}

// TaxRule sind die steuerlichen Einstellungen des Shops.
type TaxRule struct {
	ShopCountry   string // Sitz (Betreiberangaben), Standard AT
	OSS           bool   // Besteuerung im Bestimmungsland (Setting shop.oss)
	SmallBusiness bool   // Kleinunternehmer (§ 6 Abs. 1 Z 27 UStG): 0 %, kein Ausweis
}

// TaxKey ordnet einen Betrag einem Steuertopf zu.
type TaxKey struct {
	Supply  string // Ort der Leistung (Land)
	Country string // Land, dessen USt gilt
	RateBP  int64
}

// SupplyCountry bestimmt das Land des Leistungsorts (B2C):
//   - Waren: Lieferland (Fernverkauf, § 3 Abs. 8a UStG),
//   - Downloads und elektronisch erbrachte Dienstleistungen: Wohnsitz des
//     Kunden, belegt durch das Rechnungsland (§ 3a Abs. 13 UStG),
//   - andere Dienstleistungen: Sitz des Shops (§ 3a Abs. 7 UStG). Sonderfälle
//     (Grundstück, Veranstaltung, Beförderung) sind Betreiberpflicht.
func SupplyCountry(shopCountry, productType string, electronic bool, shipTo, billTo string) string {
	switch {
	case productType == TypePhysical:
		return shipTo
	case productType == TypeDigital, electronic:
		return billTo
	default:
		return shopCountry
	}
}

// Check meldet unzulässige Kombinationen der Einstellungen.
func (r TaxRule) Check() error {
	switch {
	case !isEU(r.ShopCountry):
		return ErrCountryNotEU
	case r.SmallBusiness && r.OSS:
		return ErrSmallBusinessOSS
	}
	return nil
}

// TaxCountry: Ohne OSS gilt der Satz des Shop-Sitzes, mit OSS der des
// Leistungsorts. Kleinunternehmer versteuern nichts (Ort ist immer der Sitz,
// OSS ist ausgeschlossen).
func (r TaxRule) TaxCountry(supply string) string {
	if r.OSS && !r.SmallBusiness {
		return supply
	}
	return r.ShopCountry
}

// Key ermittelt den Steuertopf einer Position mit Leistungsort supply und
// Steuerklasse class am Stichtag at.
func (r TaxRule) Key(ctx context.Context, db *sql.DB, supply, class string, at time.Time) (TaxKey, error) {
	if err := r.Check(); err != nil {
		return TaxKey{}, err
	}
	if !isEU(supply) {
		return TaxKey{}, ErrCountryNotEU
	}
	k := TaxKey{Supply: supply, Country: r.TaxCountry(supply)}
	if r.SmallBusiness {
		return k, nil
	}
	bp, err := TaxRate(ctx, db, k.Country, class, at)
	k.RateBP = bp
	return k, err
}

// taxRule liest die Einstellungen aus Betreiberangaben und Settings.
func (m *module) taxRule(ctx context.Context) (TaxRule, error) {
	r := TaxRule{ShopCountry: "AT"}
	if m.d.Settings == nil {
		return r, nil
	}
	op, err := core.LoadOperator(ctx, m.d.Settings)
	if err != nil {
		return r, err
	}
	if op.Country != "" {
		r.ShopCountry = op.Country
	}
	r.SmallBusiness = op.SmallBusiness
	oss, err := m.d.Settings.Get(ctx, core.KeyShopOSS)
	r.OSS = oss == "1"
	return r, err
}

// euCountries in der Reihenfolge der ISO-Codes.
var euCountries = []string{"AT", "BE", "BG", "CY", "CZ", "DE", "DK", "EE", "ES", "FI", "FR", "GR", "HR", "HU",
	"IE", "IT", "LT", "LU", "LV", "MT", "NL", "PL", "PT", "RO", "SE", "SI", "SK"}

func isEU(c string) bool {
	for _, x := range euCountries {
		if c == x {
			return true
		}
	}
	return false
}
