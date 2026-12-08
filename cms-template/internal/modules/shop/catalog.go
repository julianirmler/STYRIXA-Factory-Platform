package shop

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Produkte, Varianten und Kategorien (Session 5.2): Datentypen und Prüfung der
// Eingaben. Die Datenbank prüft zusätzlich per CHECK (003_catalog.sql).

// Produkttypen (shop_products.product_type).
const (
	TypePhysical = "physical" // Ware
	TypeDigital  = "digital"  // Download
	TypeService  = "service"  // Dienstleistung
)

// Status (shop_products.status).
const (
	StatusDraft    = "draft"
	StatusActive   = "active"
	StatusArchived = "archived"
)

// Grenzen der Eingaben.
const (
	maxTitle         = 200
	maxSummary       = 300
	maxBrand         = 100
	maxSKU           = 64
	maxVariantName   = 100
	maxDeliveryDays  = 30  // § 7a KSchG (R-LIE-1)
	maxWarrantyMonth = 600 // 50 Jahre
	labelWarrantyMin = 24  // Garantielabel erst bei mehr als 2 Jahren (R-LBL-2)
	maxStock         = 1_000_000
	maxWeightG       = 10_000_000 // 10 t
	maxPriceCents    = 100_000_000_00
)

// option ist ein Eintrag einer Auswahlliste im Admin.
type option struct{ Value, Label string }

var productTypes = []option{
	{TypePhysical, "Ware"},
	{TypeDigital, "Download"},
	{TypeService, "Dienstleistung"},
}

var productStatuses = []option{
	{StatusDraft, "Entwurf"},
	{StatusActive, "Aktiv"},
	{StatusArchived, "Archiviert"},
}

// taxClasses: Steuerklassen der Produkte (Sätze je Land in shop_tax_rates,
// gepflegt unter Shop · Steuern; „zero“ ist überall 0 %).
var taxClasses = []option{
	{"standard", "Normalsatz (AT 20 %)"},
	{"reduced", "Ermäßigt (AT 10 %)"},
	{"reduced13", "Ermäßigt (AT 13 %)"},
	{"food", "Grundnahrungsmittel (AT 4,9 %)"},
	{"zero", "Steuerfrei (0 %)"},
}

var minAges = []option{{"0", "Keine"}, {"16", "ab 16 Jahren"}, {"18", "ab 18 Jahren"}}

// contentUnits: Einheiten für den Grundpreis (Inhalt + Einheit).
var contentUnits = []option{
	{"g", "g"}, {"kg", "kg"}, {"ml", "ml"}, {"l", "l"},
	{"m", "m"}, {"m2", "m²"}, {"m3", "m³"}, {"stk", "Stück"},
}

// exclusion ist ein Grund, aus dem das Widerrufsrecht ausgeschlossen ist
// (§ 18 FAGG, Stand BGBl. I Nr. 109/2022). Downloads (Abs. 1 Z 11) und
// vollständig erbrachte Dienstleistungen (Abs. 1 Z 1) laufen über die
// Zustimmungen an der Kasse (Session 5.5), nicht über diese Liste.
type exclusion struct {
	Code, Label, Law string
	Types            []string // Produkttypen, für die der Grund passt
}

var withdrawalExclusions = []exclusion{
	{"financial", "Preis hängt von Schwankungen auf dem Finanzmarkt ab", "§ 18 Abs. 1 Z 2 FAGG", []string{TypePhysical, TypeService}},
	{"custom", "Nach Kundenspezifikation angefertigt oder auf persönliche Bedürfnisse zugeschnitten", "§ 18 Abs. 1 Z 3 FAGG", []string{TypePhysical}},
	{"perishable", "Schnell verderblich oder Verfallsdatum würde schnell überschritten", "§ 18 Abs. 1 Z 4 FAGG", []string{TypePhysical}},
	{"hygiene", "Versiegelt aus Gesundheits- oder Hygienegründen – Ausschluss nur, wenn die Versiegelung nach der Lieferung entfernt wurde", "§ 18 Abs. 1 Z 5 FAGG", []string{TypePhysical}},
	{"mixed", "Nach der Lieferung untrennbar mit anderen Gütern vermischt", "§ 18 Abs. 1 Z 6 FAGG", []string{TypePhysical}},
	{"alcohol", "Alkoholische Getränke mit marktabhängigem Preis, Lieferung frühestens 30 Tage nach Vertragsabschluss", "§ 18 Abs. 1 Z 7 FAGG", []string{TypePhysical}},
	{"sealed_media", "Ton-, Videoaufnahmen oder Software in versiegelter Packung – Ausschluss nur, wenn die Versiegelung entfernt wurde", "§ 18 Abs. 1 Z 8 FAGG", []string{TypePhysical}},
	{"press", "Zeitungen, Zeitschriften oder Illustrierte (außer Abonnements)", "§ 18 Abs. 1 Z 9 FAGG", []string{TypePhysical}},
	{"leisure_date", "Beherbergung, Beförderung, Mietwagen, Speisen und Getränke oder Freizeit mit festem Termin oder Zeitraum", "§ 18 Abs. 1 Z 10 FAGG", []string{TypeService}},
	{"urgent_repair", "Dringende Reparatur- oder Instandhaltungsarbeiten auf ausdrückliche Aufforderung", "§ 18 Abs. 2 FAGG", []string{TypeService}},
}

func validOption(opts []option, v string) bool {
	for _, o := range opts {
		if o.Value == v {
			return true
		}
	}
	return false
}

func exclusionFor(code string) (exclusion, bool) {
	for _, e := range withdrawalExclusions {
		if e.Code == code {
			return e, true
		}
	}
	return exclusion{}, false
}

func (e exclusion) fits(productType string) bool {
	for _, t := range e.Types {
		if t == productType {
			return true
		}
	}
	return false
}

// inputError ist ein Eingabefehler mit Meldung für den Admin.
type inputError string

func (e inputError) Error() string       { return string(e) }
func (e inputError) UserMessage() string { return string(e) }

func badf(format string, a ...any) error { return inputError(fmt.Sprintf(format, a...)) }

// Product ist ein Produkt mit allen im Admin pflegbaren Feldern.
type Product struct {
	ID          int64
	Slug        string
	Title       string
	Summary     string
	Body        string // Editor.js-JSON, "" = leer
	Brand       string
	Status      string
	TaxClass    string
	Type        string
	DeliveryDay int
	MinAge      int
	Warranty    int // Monate kostenlose Herstellergarantie, 0 = keine
	WarrantyBr  string
	WarrantyMod string
	Freight     bool
	ReturnCost  *Cents // nur bei Speditionsware
	Exclusion   string
	Electronic  bool // nur Dienstleistungen: elektronisch erbracht → Steuer nach Wohnsitz des Kunden (5.4)
	Categories  []int64
	Media       []int64
	UpdatedAt   string
	LabelJPEG   string // SHA-256 des Garantielabel-JPEGs aus dem Browser (5.6), "" = keins
	LabelSrc    string // Werte, aus denen das JPEG entstand (labelSource)
}

// WarrantyLabel: Garantielabel nur bei kostenloser Herstellergarantie > 2 Jahre (R-LBL-2).
func (p Product) WarrantyLabel() bool { return p.Warranty > labelWarrantyMin }

// validate prüft und normalisiert die Produktfelder (ohne Slug-Eindeutigkeit
// und Varianten – das prüft der Store).
func (p *Product) validate() error {
	p.Title = cleanLine(p.Title)
	p.Summary = cleanLine(p.Summary)
	p.Brand = cleanLine(p.Brand)
	p.WarrantyBr = cleanLine(p.WarrantyBr)
	p.WarrantyMod = cleanLine(p.WarrantyMod)
	switch {
	case p.Title == "":
		return badf("Bitte einen Produktnamen angeben.")
	case utf8.RuneCountInString(p.Title) > maxTitle:
		return badf("Der Produktname ist zu lang (höchstens %d Zeichen).", maxTitle)
	case utf8.RuneCountInString(p.Summary) > maxSummary:
		return badf("Die Kurzbeschreibung ist zu lang (höchstens %d Zeichen).", maxSummary)
	case utf8.RuneCountInString(p.Brand) > maxBrand:
		return badf("Die Marke ist zu lang (höchstens %d Zeichen).", maxBrand)
	case !validOption(productTypes, p.Type):
		return badf("Bitte einen Produkttyp wählen.")
	case !validOption(productStatuses, p.Status):
		return badf("Unbekannter Status.")
	case !validOption(taxClasses, p.TaxClass):
		return badf("Bitte eine Steuerklasse wählen.")
	case p.MinAge != 0 && p.MinAge != 16 && p.MinAge != 18:
		return badf("Die Altersgrenze ist 16, 18 oder keine.")
	}
	if p.Slug != "" {
		if !slugRE.MatchString(p.Slug) {
			return badf("Die Adresse darf nur Kleinbuchstaben, Ziffern und Bindestriche enthalten (z. B. „rotwein-reserve“).")
		}
		if reservedProductSlug(p.Slug) {
			return badf("Die Adresse „%s“ ist für den Shop reserviert – bitte eine andere wählen.", p.Slug)
		}
	}

	// Ort der Leistung (5.4): „elektronisch erbracht“ gibt es nur bei Dienstleistungen.
	if p.Electronic && p.Type != TypeService {
		return badf("„Elektronisch erbracht“ gilt nur für Dienstleistungen – Downloads werden ohnehin nach dem Wohnsitz des Kunden besteuert.")
	}

	// Lieferzeit (R-LIE-1): nur für Waren, ohne Vereinbarung höchstens 30 Tage.
	if p.Type == TypePhysical {
		if p.DeliveryDay < 1 || p.DeliveryDay > maxDeliveryDays {
			return badf("Die Lieferzeit muss zwischen 1 und %d Tagen liegen – länger nur mit ausdrücklicher Vereinbarung (§ 7a KSchG).", maxDeliveryDays)
		}
	} else if p.DeliveryDay < 1 || p.DeliveryDay > maxDeliveryDays {
		p.DeliveryDay = 1 // ohne Bedeutung, aber innerhalb der DB-Grenzen
	}

	// Herstellergarantie (R-LBL-2): Label nur > 24 Monate, in Halbjahresschritten,
	// dann mit Marke und Modell.
	switch {
	case p.Warranty < 0 || p.Warranty > maxWarrantyMonth:
		return badf("Die Herstellergarantie muss zwischen 0 und %d Monaten liegen.", maxWarrantyMonth)
	case p.Warranty > labelWarrantyMin && p.Warranty%6 != 0:
		return badf("Garantien über 2 Jahre bitte in Halbjahresschritten angeben (z. B. 30, 36 oder 60 Monate) – so verlangt es das EU-Garantielabel.")
	case p.Warranty > labelWarrantyMin && (p.WarrantyBr == "" || p.WarrantyMod == ""):
		return badf("Für das Garantielabel (Garantie über 2 Jahre) bitte Marke und Modell angeben.")
	case utf8.RuneCountInString(p.WarrantyBr) > maxBrand || utf8.RuneCountInString(p.WarrantyMod) > maxBrand:
		return badf("Marke und Modell dürfen höchstens %d Zeichen lang sein.", maxBrand)
	}
	if p.Warranty == 0 {
		p.WarrantyBr, p.WarrantyMod = "", ""
	}
	if p.Type != TypePhysical && p.Warranty != 0 {
		return badf("Eine Herstellergarantie gibt es nur für Waren.")
	}

	// Speditionsware (R-INF-5): Rücksendekosten angeben.
	if p.Freight {
		if p.Type != TypePhysical {
			return badf("Speditionsware gibt es nur bei Waren.")
		}
		if p.ReturnCost == nil {
			return badf("Bei Speditionsware bitte die Rücksendekosten angeben (sie stehen in der Widerrufsbelehrung).")
		}
	} else {
		p.ReturnCost = nil
	}
	if p.Exclusion != "" {
		e, ok := exclusionFor(p.Exclusion)
		if !ok {
			return badf("Unbekannter Grund für den Ausschluss des Widerrufsrechts.")
		}
		if !e.fits(p.Type) {
			return badf("Der Ausschlussgrund „%s“ passt nicht zu diesem Produkttyp.", e.Label)
		}
	}
	return nil
}

// Variant ist eine Variante (Artikel mit eigener SKU und eigenem Preis).
type Variant struct {
	ID            int64
	ProductID     int64
	SKU           string
	GTIN          string
	Name          string
	Price         Cents
	CompareAt     *Cents // Streichpreis
	Stock         int
	TrackStock    bool
	WeightG       int
	ContentAmount string // Dezimalzahl mit Komma, z. B. „0,75“; "" = kein Grundpreis
	ContentUnit   string
	Position      int
}

var skuRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)

// amountRE: Inhalt für den Grundpreis, höchstens 3 Nachkommastellen.
var amountRE = regexp.MustCompile(`^[0-9]{1,6}([.,][0-9]{1,3})?$`)

func (v *Variant) validate() error {
	v.SKU = strings.TrimSpace(v.SKU)
	v.GTIN = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '-' {
			return -1
		}
		return r
	}, v.GTIN)
	v.Name = cleanLine(v.Name)
	v.ContentAmount = strings.TrimSpace(v.ContentAmount)
	switch {
	case v.SKU == "":
		return badf("Bitte eine Artikelnummer (SKU) angeben.")
	case len(v.SKU) > maxSKU || !skuRE.MatchString(v.SKU):
		return badf("Die Artikelnummer darf nur Buchstaben, Ziffern und . _ / - enthalten (höchstens %d Zeichen).", maxSKU)
	case v.GTIN != "" && !validGTIN(v.GTIN):
		return badf("Die GTIN/EAN %q ist ungültig (8, 12, 13 oder 14 Ziffern mit richtiger Prüfziffer).", v.GTIN)
	case utf8.RuneCountInString(v.Name) > maxVariantName:
		return badf("Der Variantenname ist zu lang (höchstens %d Zeichen).", maxVariantName)
	case v.Price < 0 || v.Price > maxPriceCents:
		return badf("Bitte einen gültigen Preis angeben.")
	case v.CompareAt != nil && *v.CompareAt <= v.Price:
		return badf("Der Streichpreis muss höher sein als der Preis.")
	case v.CompareAt != nil && *v.CompareAt > maxPriceCents:
		return badf("Der Streichpreis ist zu hoch.")
	case v.Stock < 0 || v.Stock > maxStock:
		return badf("Der Lagerbestand muss zwischen 0 und %d liegen.", maxStock)
	case v.WeightG < 0 || v.WeightG > maxWeightG:
		return badf("Bitte ein gültiges Gewicht in Gramm angeben.")
	case (v.ContentAmount == "") != (v.ContentUnit == ""):
		return badf("Für den Grundpreis bitte Inhalt und Einheit angeben – oder beides leer lassen.")
	case v.ContentAmount != "" && !amountRE.MatchString(v.ContentAmount):
		return badf("Der Inhalt ist keine gültige Zahl (z. B. 0,75).")
	case v.ContentUnit != "" && !validOption(contentUnits, v.ContentUnit):
		return badf("Unbekannte Einheit für den Grundpreis.")
	}
	if v.ContentAmount != "" {
		if f, _ := strconv.ParseFloat(strings.Replace(v.ContentAmount, ",", ".", 1), 64); f <= 0 {
			return badf("Der Inhalt muss größer als 0 sein.")
		}
	}
	return nil
}

// validGTIN prüft Länge und Prüfziffer (GS1, Modulo 10).
func validGTIN(s string) bool {
	switch len(s) {
	case 8, 12, 13, 14:
	default:
		return false
	}
	sum := 0
	for i := 0; i < len(s); i++ {
		c := s[len(s)-1-i]
		if c < '0' || c > '9' {
			return false
		}
		d := int(c - '0')
		if i > 0 && i%2 == 1 {
			d *= 3
		}
		if i > 0 {
			sum += d
		}
	}
	return (10-sum%10)%10 == int(s[len(s)-1]-'0')
}

// Category ist eine Produktkategorie (Baum über ParentID).
type Category struct {
	ID       int64
	ParentID int64 // 0 = oberste Ebene
	Slug     string
	Title    string
	Position int
	Depth    int // nur Anzeige
}

func (c *Category) validate() error {
	c.Title = cleanLine(c.Title)
	switch {
	case c.Title == "":
		return badf("Bitte einen Namen für die Kategorie angeben.")
	case utf8.RuneCountInString(c.Title) > maxTitle:
		return badf("Der Kategoriename ist zu lang (höchstens %d Zeichen).", maxTitle)
	case c.Slug != "" && !slugRE.MatchString(c.Slug):
		return badf("Die Adresse darf nur Kleinbuchstaben, Ziffern und Bindestriche enthalten.")
	case c.ParentID != 0 && c.ParentID == c.ID:
		return badf("Eine Kategorie kann nicht unter sich selbst liegen.")
	}
	return nil
}

var slugRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// slugify macht aus einem Titel eine Adresse: „Grüner Veltliner 0,75 l“ → „gruener-veltliner-0-75-l“.
func slugify(s string) string {
	repl := strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "Ä", "ae", "Ö", "oe", "Ü", "ue",
		"é", "e", "è", "e", "ê", "e", "á", "a", "à", "a", "â", "a", "ó", "o", "ò", "o", "ô", "o",
		"í", "i", "ì", "i", "î", "i", "ú", "u", "ù", "u", "û", "u", "ç", "c", "ñ", "n", "č", "c", "š", "s", "ž", "z")
	s = strings.ToLower(repl.Replace(s))
	var b strings.Builder
	dash := false
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.TrimSuffix(b.String(), "-")
	if len(out) > 80 {
		out = strings.TrimRight(out[:80], "-")
	}
	if out == "" {
		out = "produkt"
	}
	return out
}

// cleanLine entfernt Steuerzeichen und überzählige Leerzeichen.
func cleanLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}
