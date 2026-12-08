package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/mail"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Rechtsrahmen (Session 5.1, docs/shop/RECHTSRAHMEN-AT.md): Betreiberangaben,
// Pflichtseiten-Register und Shop-Bereitschaftsprüfung. Die Pflichtseiten sind
// Content-Seiten; der Kern kennt sie nur über LegalPages, den Shop nur über
// ShopReadiness – kein Modul beim Namen.

// Feste Texte und Pfade. Gesetzlich vorgegebene Wortlaute sind Konstanten:
// Themes können sie nicht ändern.
const (
	KeyLegalOperator = "legal.operator" // geprüfter JSON-Wert (Operator)

	PathImprint  = "/impressum"
	PathWithdraw = "/vertrag-widerrufen" // Online-Widerrufsfunktion (§ 13a FAGG, Formular ab 5.7)
	PathLegal    = "/admin/rechtliches"

	TextImprint  = "Impressum"
	TextWithdraw = "Vertrag widerrufen" // § 13a Abs. 2 FAGG

	// Gesetzlicher Gewährleistungshinweis der EU (DVO (EU) 2025/1960, R-LBL-1):
	// zentral im Footer jeder Seite, wenn ein Shop im Binary ist. Die Seite
	// liefert das Shop-Modul.
	PathGuarantee = "/shop/gewaehrleistung"
	TextGuarantee = "Ihre gesetzlichen Gewährleistungsrechte"

	// LegalDisclaimer steht auf jeder Steuer- und Rechtsseite im Admin (R-SYS-3).
	LegalDisclaimer = "Steuer- und Rechtswerte sind vom Betreiber zu prüfen; STYRIXA leistet keine Rechts- oder Steuerberatung."

	// MsgCheckoutLocked sieht der Kunde, solange die Bereitschaftsprüfung nicht
	// grün ist (R-SYS-1) – neutral, ohne interne Details.
	MsgCheckoutLocked = "Bestellungen sind derzeit nicht möglich. Bitte versuchen Sie es später erneut."
)

// ---------- Betreiberangaben ----------

// Operator sind die Betreiberangaben (§ 5 ECG, § 14 UGB, § 63 GewO,
// § 25 MedienG, § 19 AStG). Die GISA-Zahl bleibt in site.gisa (Session 4.3).
type Operator struct {
	Name          string `json:"name"`           // Name bzw. Firma
	LegalForm     string `json:"legal_form"`     // siehe LegalForms
	Street        string `json:"street"`         // Anschrift der Niederlassung
	Zip           string `json:"zip"`            //
	City          string `json:"city"`           //
	Country       string `json:"country"`        // ISO 3166-1 alpha-2, Standard AT
	Phone         string `json:"phone"`          //
	Email         string `json:"email"`          //
	RegisterNo    string `json:"register_no"`    // Firmenbuchnummer (bzw. ZVR-Zahl)
	RegisterCourt string `json:"register_court"` // Firmenbuchgericht
	VATID         string `json:"vat_id"`         // UID
	Chamber       string `json:"chamber"`        // Kammer/Berufsverband
	Authority     string `json:"authority"`      // Aufsichtsbehörde (Gewerbebehörde)
	ProfessionLaw string `json:"profession_law"` // Berufsrecht, z. B. „Gewerbeordnung: www.ris.bka.gv.at“
	Purpose       string `json:"purpose"`        // Unternehmensgegenstand
	MediaOwner    string `json:"media_owner"`    // Medieninhaber, wenn abweichend (MedienG)
	EditorialLine string `json:"editorial_line"` // grundlegende Richtung (Blattlinie)

	ADR            string `json:"adr"`             // AStG: "" (keine Angabe) | "yes" | "no"
	ADRBody        string `json:"adr_body"`        // Schlichtungsstelle bei "yes"
	ComplaintEmail string `json:"complaint_email"` // für Beschwerden; leer = Email

	SmallBusiness   bool `json:"small_business"`   // Kleinunternehmer (§ 6 Abs. 1 Z 27 UStG)
	MicroEnterprise bool `json:"micro_enterprise"` // Kleinstunternehmen (BaFG)
}

// LegalForm ist eine Rechtsform; Registered = im Firmenbuch eingetragen.
type LegalForm struct {
	ID, Label  string
	Registered bool
}

// LegalForms in der Reihenfolge der Auswahl.
var LegalForms = []LegalForm{
	{"einzel", "Einzelunternehmen (nicht eingetragen)", false},
	{"eu", "Eingetragenes Einzelunternehmen (e.U.)", true},
	{"gmbh", "GmbH", true},
	{"flexco", "Flexible Kapitalgesellschaft (FlexCo)", true},
	{"og", "Offene Gesellschaft (OG)", true},
	{"kg", "Kommanditgesellschaft (KG)", true},
	{"ag", "Aktiengesellschaft (AG)", true},
	{"verein", "Verein", false},
	{"sonstige", "Sonstige", false},
}

func legalForm(id string) (LegalForm, bool) {
	for _, f := range LegalForms {
		if f.ID == id {
			return f, true
		}
	}
	return LegalForm{}, false
}

// LegalFormLabel liefert die Bezeichnung der Rechtsform ("" = unbekannt).
func LegalFormLabel(id string) string {
	f, _ := legalForm(id)
	return f.Label
}

// Country ist ein Land für Anschriften (EU + CH/LI).
type Country struct{ Code, Name string }

// Countries: Österreich zuerst, dann alphabetisch.
var Countries = []Country{
	{"AT", "Österreich"}, {"BE", "Belgien"}, {"BG", "Bulgarien"}, {"DK", "Dänemark"}, {"DE", "Deutschland"},
	{"EE", "Estland"}, {"FI", "Finnland"}, {"FR", "Frankreich"}, {"GR", "Griechenland"}, {"IE", "Irland"},
	{"IT", "Italien"}, {"HR", "Kroatien"}, {"LV", "Lettland"}, {"LI", "Liechtenstein"}, {"LT", "Litauen"},
	{"LU", "Luxemburg"}, {"MT", "Malta"}, {"NL", "Niederlande"}, {"PL", "Polen"}, {"PT", "Portugal"},
	{"RO", "Rumänien"}, {"SE", "Schweden"}, {"CH", "Schweiz"}, {"SK", "Slowakei"}, {"SI", "Slowenien"},
	{"ES", "Spanien"}, {"CZ", "Tschechien"}, {"HU", "Ungarn"}, {"CY", "Zypern"},
}

// CountryName liefert den deutschen Namen ("" = unbekannt).
func CountryName(code string) string {
	for _, c := range Countries {
		if c.Code == code {
			return c.Name
		}
	}
	return ""
}

// OperatorError ist ein Eingabefehler mit Feldname für das Formular.
type OperatorError struct{ Field, Msg string }

func (e *OperatorError) Error() string { return e.Msg }

var (
	reZip        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 -]{2,9}$`)
	rePhone      = regexp.MustCompile(`^\+?[0-9 ()/-]{6,30}$`)
	reFN         = regexp.MustCompile(`^FN [0-9]{1,6}[a-z]$`)
	reUIDAT      = regexp.MustCompile(`^ATU[0-9]{8}$`)
	reUIDEU      = regexp.MustCompile(`^(?:AT|BE|BG|CY|CZ|DE|DK|EE|EL|ES|FI|FR|HR|HU|IE|IT|LT|LU|LV|MT|NL|PL|PT|RO|SE|SI|SK|XI|CHE)[0-9A-Z+*.]{2,12}$`)
	premiumPhone = []string{"900", "930", "939"} // Mehrwertnummern (AT), § 6b KSchG
)

// field prüft Länge und Steuerzeichen eines Textfelds (getrimmt).
func field(name, label, v string, max int, multiline bool) (string, error) {
	v = strings.TrimSpace(v)
	if utf8.RuneCountInString(v) > max {
		return "", &OperatorError{name, fmt.Sprintf("%s: höchstens %d Zeichen.", label, max)}
	}
	if !utf8.ValidString(v) || strings.ContainsFunc(v, func(r rune) bool {
		return unicode.IsControl(r) && !(multiline && (r == '\n' || r == '\r'))
	}) {
		return "", &OperatorError{name, label + ": unzulässige Zeichen."}
	}
	return v, nil
}

// CheckEmail prüft eine nackte E-Mail-Adresse („name@example.at“).
func CheckEmail(v string) bool {
	a, err := mail.ParseAddress(v)
	return err == nil && a.Address == v && a.Name == "" && strings.Contains(v[strings.LastIndexByte(v, '@'):], ".")
}

// IsPremiumPhone erkennt österreichische Mehrwertnummern (0900, 0930, 0939),
// auch international geschrieben (+43 900 …, 0043 900 …) – R-BST-9.
func IsPremiumPhone(v string) bool {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, v)
	plus := strings.HasPrefix(strings.TrimSpace(v), "+")
	var national string
	switch {
	case plus && strings.HasPrefix(digits, "43"):
		national = digits[2:]
	case strings.HasPrefix(digits, "0043"):
		national = digits[4:]
	case strings.HasPrefix(digits, "0"):
		national = digits[1:]
	default:
		return false
	}
	for _, p := range premiumPhone {
		if strings.HasPrefix(national, p) {
			return true
		}
	}
	return false
}

// CheckOperator prüft Format und Länge aller Felder und liefert die
// normalisierten Angaben. Fehlende Pflichtangaben sind kein Fehler – die
// meldet OperatorGaps (Speichern in mehreren Schritten bleibt möglich).
func CheckOperator(in Operator) (Operator, error) {
	var err error
	out := Operator{SmallBusiness: in.SmallBusiness, MicroEnterprise: in.MicroEnterprise}
	texts := []struct {
		dst              *string
		src, name, label string
		max              int
		multi            bool
	}{
		{&out.Name, in.Name, "name", "Name bzw. Firma", 200, false},
		{&out.Street, in.Street, "street", "Straße und Hausnummer", 200, false},
		{&out.City, in.City, "city", "Ort", 100, false},
		{&out.RegisterCourt, in.RegisterCourt, "register_court", "Firmenbuchgericht", 100, false},
		{&out.Chamber, in.Chamber, "chamber", "Kammer/Berufsverband", 200, false},
		{&out.Authority, in.Authority, "authority", "Aufsichtsbehörde", 200, false},
		{&out.ProfessionLaw, in.ProfessionLaw, "profession_law", "Berufsrecht", 300, false},
		{&out.Purpose, in.Purpose, "purpose", "Unternehmensgegenstand", 300, false},
		{&out.MediaOwner, in.MediaOwner, "media_owner", "Medieninhaber", 300, false},
		{&out.EditorialLine, in.EditorialLine, "editorial_line", "Grundlegende Richtung", 1000, true},
		{&out.ADRBody, in.ADRBody, "adr_body", "Schlichtungsstelle", 300, false},
	}
	for _, f := range texts {
		if *f.dst, err = field(f.name, f.label, f.src, f.max, f.multi); err != nil {
			return Operator{}, err
		}
	}
	if in.LegalForm != "" {
		if _, ok := legalForm(in.LegalForm); !ok {
			return Operator{}, &OperatorError{"legal_form", "Bitte eine Rechtsform aus der Liste wählen."}
		}
		out.LegalForm = in.LegalForm
	}
	out.Country = strings.ToUpper(strings.TrimSpace(in.Country))
	if out.Country == "" {
		out.Country = "AT"
	}
	if CountryName(out.Country) == "" {
		return Operator{}, &OperatorError{"country", "Bitte ein Land aus der Liste wählen."}
	}
	if out.Zip = strings.TrimSpace(in.Zip); out.Zip != "" && !reZip.MatchString(out.Zip) {
		return Operator{}, &OperatorError{"zip", "Die Postleitzahl ist ungültig."}
	}
	if out.Phone = strings.TrimSpace(in.Phone); out.Phone != "" {
		if !rePhone.MatchString(out.Phone) || len(strings.Map(keepDigit, out.Phone)) < 6 {
			return Operator{}, &OperatorError{"phone", "Die Telefonnummer ist ungültig (nur Ziffern, Leerzeichen, + ( ) / -)."}
		}
		if IsPremiumPhone(out.Phone) {
			return Operator{}, &OperatorError{"phone", "Mehrwertnummern (0900, 0930, 0939) sind für Kundenkontakt nicht zulässig (§ 6b KSchG)."}
		}
	}
	for _, e := range []struct {
		dst        *string
		src, name  string
		label, msg string
	}{
		{&out.Email, in.Email, "email", "E-Mail", "Die E-Mail-Adresse ist ungültig."},
		{&out.ComplaintEmail, in.ComplaintEmail, "complaint_email", "E-Mail für Beschwerden", "Die E-Mail-Adresse für Beschwerden ist ungültig."},
	} {
		if *e.dst = strings.TrimSpace(e.src); *e.dst != "" && (len(*e.dst) > 254 || !CheckEmail(*e.dst)) {
			return Operator{}, &OperatorError{e.name, e.msg}
		}
	}
	reg := strings.TrimSpace(in.RegisterNo)
	if f, _ := legalForm(out.LegalForm); f.Registered && reg != "" {
		n := "FN " + strings.TrimPrefix(strings.ToLower(strings.ReplaceAll(reg, " ", "")), "fn")
		if !reFN.MatchString(n) {
			return Operator{}, &OperatorError{"register_no", "Die Firmenbuchnummer hat die Form „FN 123456a“."}
		}
		reg = n
	} else if reg, err = field("register_no", "Firmenbuch-/ZVR-Nummer", reg, 40, false); err != nil {
		return Operator{}, err
	}
	out.RegisterNo = reg
	if v := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(in.VATID), " ", "")); v != "" {
		if (strings.HasPrefix(v, "AT") && !reUIDAT.MatchString(v)) || !reUIDEU.MatchString(v) {
			return Operator{}, &OperatorError{"vat_id", "Die UID ist ungültig (österreichisch: „ATU12345678“)."}
		}
		out.VATID = v
	}
	switch in.ADR {
	case "", "yes", "no":
		out.ADR = in.ADR
	default:
		return Operator{}, &OperatorError{"adr", "Bitte angeben, ob Sie an Verfahren der alternativen Streitbeilegung teilnehmen."}
	}
	if out.ADR != "yes" {
		out.ADRBody = ""
	}
	return out, nil
}

func keepDigit(r rune) rune {
	if r >= '0' && r <= '9' {
		return r
	}
	return -1
}

// LoadOperator liest die Betreiberangaben (leer, wenn noch nichts gespeichert
// ist). Ein ungültiger gespeicherter Wert ist ein Fehler.
func LoadOperator(ctx context.Context, s Settings) (Operator, error) {
	var op Operator
	raw, err := s.Get(ctx, KeyLegalOperator)
	if err != nil || raw == "" {
		return op, err
	}
	if err := json.Unmarshal([]byte(raw), &op); err != nil {
		return Operator{}, fmt.Errorf("legal.operator: %w", err)
	}
	if op.Country == "" {
		op.Country = "AT"
	}
	return op, nil
}

// SaveOperator prüft und speichert die Betreiberangaben atomar.
func SaveOperator(ctx context.Context, s Settings, in Operator) (Operator, error) {
	op, err := CheckOperator(in)
	if err != nil {
		return Operator{}, err
	}
	b, err := json.Marshal(op)
	if err != nil {
		return Operator{}, err
	}
	return op, s.Set(ctx, KeyLegalOperator, string(b))
}

// HasImprint: genug Angaben für ein Impressum (sonst 404 statt halber Seite).
func (op Operator) HasImprint() bool { return op.Name != "" }

// Address liefert die Anschrift in einer Zeile („Straße, PLZ Ort, Land“).
func (op Operator) Address() string {
	var parts []string
	if op.Street != "" {
		parts = append(parts, op.Street)
	}
	if c := strings.TrimSpace(op.Zip + " " + op.City); c != "" {
		parts = append(parts, c)
	}
	if n := CountryName(op.Country); n != "" {
		parts = append(parts, n)
	}
	return strings.Join(parts, ", ")
}

// ComplaintAddress: E-Mail für Beschwerden (R-IMP-5), sonst die allgemeine.
func (op Operator) ComplaintAddress() string {
	if op.ComplaintEmail != "" {
		return op.ComplaintEmail
	}
	return op.Email
}

// ImprintData ist .Data des Templates impressum.html (Theme-überschreibbar).
// Leere Felder lässt das Template weg.
type ImprintData struct {
	Name, LegalForm, Address, City, Phone, Email            string
	Purpose, RegisterNo, RegisterCourt, VATID, GISA         string
	Chamber, Authority, ProfessionLaw                       string
	MediaOwner, EditorialLine, ADR, ADRBody, ComplaintEmail string
	Registered, SmallBusiness                               bool
}

// Imprint baut die Daten des Impressums (R-IMP-1, R-IMP-5).
func (op Operator) Imprint(gisa string) ImprintData {
	f, _ := legalForm(op.LegalForm)
	d := ImprintData{Name: op.Name, Address: op.Address(), City: op.City, Phone: op.Phone, Email: op.Email,
		Purpose: op.Purpose, RegisterNo: op.RegisterNo, VATID: op.VATID, GISA: gisa,
		Chamber: op.Chamber, Authority: op.Authority, ProfessionLaw: op.ProfessionLaw,
		MediaOwner: op.MediaOwner, EditorialLine: op.EditorialLine, ADR: op.ADR, ADRBody: op.ADRBody,
		Registered: f.Registered, SmallBusiness: op.SmallBusiness}
	// Rechtsform nicht doppelt: „Huber GmbH“ braucht kein zweites „GmbH“.
	if abbr := f.Label; op.LegalForm != "sonstige" {
		if i, j := strings.Index(abbr, "("), strings.LastIndex(abbr, ")"); i >= 0 && j > i {
			abbr = abbr[i+1 : j]
		}
		if !strings.Contains(op.Name, abbr) {
			d.LegalForm = f.Label
		}
	}
	if f.Registered {
		d.RegisterCourt = op.RegisterCourt
	}
	if d.MediaOwner == "" {
		d.MediaOwner = op.Name
	}
	if op.ADR != "" {
		d.ComplaintEmail = op.ComplaintAddress()
	}
	return d
}

// ReadinessIssue ist ein fehlender Punkt der Bereitschaftsprüfung mit Link zur
// Behebung (Admin-Pfad).
type ReadinessIssue struct {
	Text, Link string
}

// OperatorGaps nennt fehlende Pflichtangaben. shop = Verkauf an Verbraucher
// (strengere Pflichten: Telefon, UID, Gewerbe, AStG).
func OperatorGaps(op Operator, shop bool) []ReadinessIssue {
	var out []ReadinessIssue
	need := func(cond bool, what string) {
		if cond {
			out = append(out, ReadinessIssue{Text: "Betreiberangaben: " + what + " fehlt.", Link: PathLegal + "#betreiber"})
		}
	}
	need(op.Name == "", "Name bzw. Firma")
	need(op.LegalForm == "", "Rechtsform")
	need(op.Street == "" || op.Zip == "" || op.City == "", "Anschrift")
	need(op.Email == "", "E-Mail-Adresse")
	need(op.Purpose == "", "Unternehmensgegenstand")
	if f, _ := legalForm(op.LegalForm); f.Registered {
		need(op.RegisterNo == "", "Firmenbuchnummer")
		need(op.RegisterCourt == "", "Firmenbuchgericht")
	}
	if shop {
		need(op.Phone == "", "Telefonnummer")
		need(op.VATID == "" && !op.SmallBusiness, "UID (oder Schalter „Kleinunternehmer“)")
		need(op.Chamber == "", "Kammer/Berufsverband")
		need(op.Authority == "", "Aufsichtsbehörde")
		need(op.ADR == "", "Angabe zur alternativen Streitbeilegung")
		need(op.ADR == "yes" && op.ADRBody == "", "Schlichtungsstelle")
	}
	return out
}

// OperatorFooter ist der Firmenblock für geschäftliche E-Mails (§ 14 UGB,
// R-IMP-3) als reiner Text; leer ohne Namen.
func OperatorFooter(op Operator, gisa string) string {
	if !op.HasImprint() {
		return ""
	}
	lines := []string{"-- ", op.Name}
	// Rechtsform nur ergänzen, wenn sie nicht schon im Namen steht („Huber GmbH“).
	if l := LegalFormLabel(op.LegalForm); l != "" && op.LegalForm != "sonstige" && !strings.Contains(strings.ToLower(op.Name), strings.ToLower(l)) {
		lines[1] += " (" + l + ")"
	}
	add := func(label, v string) {
		if v != "" {
			lines = append(lines, label+v)
		}
	}
	add("", op.Address())
	add("Telefon: ", op.Phone)
	add("E-Mail: ", op.Email)
	if f, _ := legalForm(op.LegalForm); f.Registered {
		add("Firmenbuch: ", strings.TrimSpace(op.RegisterNo+", "+op.RegisterCourt))
	}
	add("UID: ", op.VATID)
	add("GISA-Zahl: ", gisa)
	return strings.Join(lines, "\n") + "\n"
}

// ---------- Pflichtseiten-Register ----------

// LegalKind ist eine Art von Pflichtseite. Das Impressum ist keine Art: Es
// wird aus den Betreiberangaben erzeugt (PathImprint).
type LegalKind string

const (
	LegalPrivacy        LegalKind = "datenschutz"
	LegalTerms          LegalKind = "agb"
	LegalWithdrawal     LegalKind = "widerrufsbelehrung"
	LegalWithdrawalForm LegalKind = "widerrufsformular"
	LegalShipping       LegalKind = "versand-zahlung"
	LegalAccessibility  LegalKind = "barrierefreiheit"
)

// LegalKindInfo beschreibt eine Art. Shop = nur mit einem Shop (ShopReadiness)
// Pflicht und in .Site.Legal; Template = vorbefüllter gesetzlicher Text.
type LegalKindInfo struct {
	Kind     LegalKind
	Title    string // Standardtitel der Seite und Linktext
	Shop     bool
	Template bool
}

// LegalKinds in der Reihenfolge von Register und Footer.
var LegalKinds = []LegalKindInfo{
	{LegalPrivacy, "Datenschutzerklärung", false, false},
	{LegalTerms, "AGB", true, false},
	{LegalWithdrawal, "Widerrufsbelehrung", true, true},
	{LegalWithdrawalForm, "Muster-Widerrufsformular", true, true},
	{LegalShipping, "Versand & Zahlung", true, false},
	{LegalAccessibility, "Barrierefreiheitserklärung", true, true},
}

// LegalKindByID liefert die Beschreibung einer Art.
func LegalKindByID(id string) (LegalKindInfo, bool) {
	for _, k := range LegalKinds {
		if string(k.Kind) == id {
			return k, true
		}
	}
	return LegalKindInfo{}, false
}

// LegalText ist eine zugeordnete Pflichtseite. RevisionID ist die ID der
// veröffentlichten Revision (0 = nicht veröffentlicht) – sie identifiziert die
// Fassung, die ein Kunde gesehen hat (Snapshots ab Session 5.5, R-SYS-2).
type LegalText struct {
	Kind       LegalKind
	PageID     int64
	RevisionID int64
	Title      string
	Path       string        // öffentlicher Pfad mit führendem „/“
	Body       template.HTML // gerenderter Inhalt der veröffentlichten Revision (nur Current)
}

// PageOption ist eine Seite zur Auswahl im Register.
type PageOption struct {
	ID        int64
	Title     string
	Path      string
	Published bool
}

// ErrLegalInUse: Die Seite ist zugeordnet oder hat Rechtstext-Fassungen.
var ErrLegalInUse = errors.New("Pflichtseite")

// LegalPages implementiert das Modul mit den Seiten (Content). Alle Methoden
// lesen pro Aufruf aus der DB (CGI).
type LegalPages interface {
	// LegalPage: zugeordnete Seite (RevisionID = veröffentlichte, 0 = Entwurf).
	LegalPage(ctx context.Context, kind LegalKind) (LegalText, bool, error)
	// Current: veröffentlichte Fassung samt Text; ok = false ohne Zuordnung
	// oder wenn die Seite nicht veröffentlicht ist.
	Current(ctx context.Context, kind LegalKind) (LegalText, bool, error)
	// Revision: eine bestimmte, als Rechtstext veröffentlichte Fassung samt
	// Text (Snapshot-ID einer Bestellung); ok = false, wenn es sie nicht gibt.
	Revision(ctx context.Context, revisionID int64) (LegalText, bool, error)
	// AssignLegal ordnet pageID der Art zu (0 = Zuordnung lösen).
	AssignLegal(ctx context.Context, kind LegalKind, pageID int64) error
	// CreateLegal legt eine Seite mit Editor.js-Blöcken als Entwurf an und
	// ordnet sie zu.
	CreateLegal(ctx context.Context, kind LegalKind, title, blocksJSON string, author int64) (pageID int64, err error)
	// LegalLinks: alle zugeordneten, veröffentlichten Seiten (ohne Body) in
	// einer Abfrage – für .Site.Legal auf jeder Seite.
	LegalLinks(ctx context.Context) ([]LegalText, error)
	// LegalCandidates: Seiten zur Auswahl.
	LegalCandidates(ctx context.Context) ([]PageOption, error)
	// HasPage meldet, ob unter path (ohne führenden „/“) eine veröffentlichte
	// Seite liegt (Vorrang einer eigenen Seite vor dem erzeugten Impressum).
	HasPage(ctx context.Context, path string) (bool, error)
}

// ShopReadiness implementiert ein Modul, das an Verbraucher verkauft (Shop).
// Es meldet eigene fehlende Punkte (Liefergebiete, Steuern, Zahlungsart).
// Ist ein solches Modul im Binary, gelten die Shop-Pflichtseiten.
type ShopReadiness interface {
	ShopReadiness(ctx context.Context) ([]ReadinessIssue, error)
}

// ShopActive: ein Modul im Binary verkauft an Verbraucher.
func ShopActive(mods []Module) bool {
	for _, m := range mods {
		if _, ok := m.(ShopReadiness); ok {
			return true
		}
	}
	return false
}

// FindLegalPages liefert das Modul mit den Pflichtseiten (nil = keines).
func FindLegalPages(mods []Module) LegalPages {
	for _, m := range mods {
		if lp, ok := m.(LegalPages); ok {
			return lp
		}
	}
	return nil
}

// LegalGaps nennt fehlende bzw. unveröffentlichte Pflichtseiten. Ohne Shop
// zählt nur die Datenschutzerklärung – und auch sie nur für die Anzeige.
func LegalGaps(ctx context.Context, lp LegalPages, shop bool) ([]ReadinessIssue, error) {
	var out []ReadinessIssue
	for _, k := range LegalKinds {
		if k.Shop && !shop {
			continue
		}
		if lp == nil {
			out = append(out, ReadinessIssue{Text: "Pflichtseite „" + k.Title + "“ fehlt.", Link: PathLegal + "#register"})
			continue
		}
		t, ok, err := lp.LegalPage(ctx, k.Kind)
		if err != nil {
			return nil, err
		}
		switch {
		case !ok:
			out = append(out, ReadinessIssue{Text: "Pflichtseite „" + k.Title + "“ ist nicht zugeordnet.", Link: PathLegal + "#register"})
		case t.RevisionID == 0:
			out = append(out, ReadinessIssue{Text: "Pflichtseite „" + k.Title + "“ ist nicht veröffentlicht.",
				Link: fmt.Sprintf("/admin/content/pages/%d", t.PageID)})
		}
	}
	return out, nil
}

// Readiness ist die Shop-Bereitschaftsprüfung (R-SYS-1): Betreiberangaben,
// Pflichtseiten (zugeordnet und veröffentlicht) und die Punkte der
// ShopReadiness-Module. shop = false: kein Shop im Binary, issues leer.
// Leere Liste = Kasse frei. Fehler = Kasse gesperrt (sicherer Zustand).
func Readiness(ctx context.Context, d Deps) (shop bool, issues []ReadinessIssue, err error) {
	if !ShopActive(d.Modules) {
		return false, nil, nil
	}
	if d.Settings == nil {
		return true, nil, errors.New("readiness: keine Settings")
	}
	op, err := LoadOperator(ctx, d.Settings)
	if err != nil {
		return true, nil, err
	}
	issues = OperatorGaps(op, true)
	gaps, err := LegalGaps(ctx, FindLegalPages(d.Modules), true)
	if err != nil {
		return true, nil, err
	}
	issues = append(issues, gaps...)
	for _, m := range d.Modules {
		sr, ok := m.(ShopReadiness)
		if !ok {
			continue
		}
		more, err := sr.ShopReadiness(ctx)
		if err != nil {
			return true, nil, err
		}
		issues = append(issues, more...)
	}
	return true, issues, nil
}
