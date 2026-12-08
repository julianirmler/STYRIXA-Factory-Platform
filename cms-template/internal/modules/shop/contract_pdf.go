package shop

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/julianirmler/styrixa-cms/internal/core"
	"github.com/julianirmler/styrixa-cms/internal/pdf"
)

// Vertragsunterlagen als PDF (Session 5.6, R-BEST-1…3, R-LBL-3, R-IMP-3):
// Bestellung mit Firmenangaben, abgegebene Erklärungen mit Zeitstempel, AGB,
// Widerrufsbelehrung und Muster-Formular in der Fassung der Bestellung,
// EU-Gewährleistungshinweis und Garantielabels farbig.

const (
	labelPDFWidth  = 296.0 // pt; QR-Code des Labels ≈ 23 mm (Pflicht ≥ 20 mm)
	labelDir       = "shop-labels"
	pathNoticeJPEG = "assets/eu-label/gewaehrleistung-de.jpg"

	textContractTitle   = "Vertragsunterlagen"
	textLegalVersion    = "Fassung zum Zeitpunkt Ihrer Bestellung"
	textServiceNotEarly = "Sie haben nicht verlangt, dass wir mit der Dienstleistung vor Ablauf der Widerrufsfrist beginnen. Wir beginnen daher erst nach Ablauf der Frist."
	textLabelMissing    = "Das Garantielabel liegt nicht als Bild vor. Angaben laut Hersteller:"
)

// contractLegal sind die Rechtstexte im PDF in dieser Reihenfolge.
var contractLegal = []core.LegalKind{core.LegalTerms, core.LegalWithdrawal, core.LegalWithdrawalForm}

func (m *module) contractPDF(ctx context.Context, o orderDoc, me mailEnv) ([]byte, error) {
	d := pdf.New(textContractTitle+" "+o.Number, textContractTitle+" "+o.Number+" · "+me.op.Name)
	d.SetCreated(o.Created)
	cw := pdf.ContentWidth()

	d.Font(true, 16)
	d.Para(textContractTitle)
	d.Font(false, 10)
	d.Para("Bestellung " + o.Number + " vom " + o.Created.Format("02.01.2006, 15:04") + " Uhr (UTC)")
	d.Space(10)

	// Verkäufer (R-IMP-3) und Kunde
	d.Font(true, 11)
	d.Para("Verkäufer")
	d.Font(false, 10)
	d.Para(strings.TrimPrefix(core.OperatorFooter(me.op, me.gisa), "-- \n"))
	d.Space(6)
	d.Font(true, 11)
	d.Para("Kunde")
	d.Font(false, 10)
	d.Para("Rechnungsadresse: " + addressLine(o.Billing) + "\nE-Mail: " + o.Email)
	if o.HasPhysical {
		d.Para("Lieferadresse: " + addressLine(o.deliveryAddress()))
	}
	d.Space(10)

	// Positionen
	d.Font(true, 11)
	d.Para("Bestellte Artikel")
	d.Font(false, 9.5)
	cols := []float64{cw - 250, 40, 75, 50, 85}
	align := []pdf.Align{pdf.Left, pdf.Right, pdf.Right, pdf.Right, pdf.Right}
	rows := [][]string{{"Artikel", "Menge", "Einzelpreis", "USt.", "Summe"}}
	for _, it := range o.Items {
		name := it.Name()
		if it.SKU != "" {
			name += "\nArt.-Nr. " + it.SKU
		}
		switch it.Type {
		case TypePhysical:
			if it.DeliveryDays > 0 {
				name += "\nLieferzeit: " + deliveryText(it.DeliveryDays)
			}
		case TypeDigital:
			name += "\nDownload"
		case TypeService:
			name += "\nDienstleistung"
		}
		rate := rateText(it.RateBP) + " %"
		if me.smallBusiness && o.Tax == 0 {
			rate = "–"
		}
		rows = append(rows, []string{name, itoa(it.Qty), me.money(it.Unit), rate, me.money(it.Line)})
	}
	d.Table(cols, align, rows, true)
	d.Rule()
	sumCols := []float64{cw - 85, 85}
	sumAlign := []pdf.Align{pdf.Right, pdf.Right}
	sums := [][]string{{"Zwischensumme", me.money(o.Subtotal)}}
	if o.Discount > 0 {
		sums = append(sums, []string{"Rabatt", "-" + me.money(o.Discount)})
	}
	if o.HasShipping {
		sums = append(sums, []string{"Versand (" + o.ShipMethod + ")", me.money(o.ShippingCost)})
	}
	d.Table(sumCols, sumAlign, sums, false)
	d.Font(true, 10)
	d.Table(sumCols, sumAlign, [][]string{{"Gesamtbetrag " + TextInclVAT, me.money(o.Total)}}, false)
	d.Font(false, 9.5)
	if me.smallBusiness && o.Tax == 0 {
		d.Para(TextSmallBusiness)
	} else {
		var tax [][]string
		for _, t := range o.Taxes {
			tax = append(tax, []string{"darin " + rateText(t.RateBP) + " % USt. (" + core.CountryName(t.Country) + ")", me.money(t.Tax)})
		}
		d.Table(sumCols, sumAlign, tax, false)
	}
	d.Space(8)

	// Zahlung
	d.Font(true, 11)
	d.Para("Zahlung")
	d.Font(false, 10)
	switch {
	case o.PayStatus == PayPaid:
		d.Para(providerLabels[o.Provider] + " – bezahlt.")
	case o.Provider == "prepayment":
		lines := []string{"Vorkasse: Bitte überweisen Sie " + me.money(o.Total) + " auf folgendes Konto.",
			"Kontoinhaber: " + me.bank.Holder, "IBAN: " + me.bank.IBANText()}
		if me.bank.BIC != "" {
			lines = append(lines, "BIC: "+me.bank.BIC)
		}
		if me.bank.Bank != "" {
			lines = append(lines, "Bank: "+me.bank.Bank)
		}
		lines = append(lines, "Verwendungszweck: "+o.Number, "Wir versenden bzw. liefern nach Zahlungseingang.")
		d.Para(strings.Join(lines, "\n"))
	default:
		d.Para(providerLabels[o.Provider])
	}
	if o.MinAge > 0 {
		d.Space(4)
		d.Para("Altersbeschränkte Ware: Lieferung nur an Personen ab " + itoa(int64(o.MinAge)) + " Jahren.")
	}
	d.Space(8)

	// Abgegebene Erklärungen (R-BEST-2)
	d.Font(true, 11)
	d.Para("Ihre Erklärungen bei der Bestellung")
	d.Font(false, 10)
	for _, c := range o.Consents {
		d.ParaIndent("• "+c.Text, 0)
		d.Font(false, 8.5)
		d.ParaIndent("abgegeben am "+consentTime(c.At), 10)
		d.Font(false, 10)
		d.Space(2)
	}
	if o.HasService && !o.ServiceEarly {
		d.Para(textServiceNotEarly)
	}
	d.Space(8)

	// Widerruf und Links
	d.Font(true, 11)
	d.Para("Widerruf")
	d.Font(false, 10)
	d.Para("Widerrufsbelehrung und Muster-Widerrufsformular folgen in diesem Dokument. Online widerrufen:")
	d.Link(core.TextWithdraw+": "+me.base+core.PathWithdraw, me.base+core.PathWithdraw)

	// Rechtstexte in der Fassung der Bestellung (R-BEST-1)
	lp := core.FindLegalPages(m.d.Modules)
	for _, k := range contractLegal {
		info, _ := core.LegalKindByID(string(k))
		d.NewPage()
		d.Font(true, 14)
		var t core.LegalText
		ok := false
		if rev := o.Legal[string(k)]; rev != 0 && lp != nil {
			var err error
			if t, ok, err = lp.Revision(ctx, rev); err != nil {
				return nil, err
			}
		}
		if !ok {
			d.Para(info.Title)
			d.Font(false, 10)
			d.Para("Dieser Text lag zum Zeitpunkt der Bestellung nicht vor.")
			slog.Warn("shop: Rechtstext fehlt in Vertragsunterlagen", "order", o.Number, "kind", string(k))
			continue
		}
		d.Para(t.Title)
		d.Font(false, 8.5)
		d.Para(textLegalVersion)
		d.Space(6)
		for _, b := range pdf.HTMLText(string(t.Body)) {
			if b.Heading {
				d.Space(4)
				d.Font(true, 11)
			} else {
				d.Font(false, 10)
			}
			d.Para(b.Text)
			d.Space(3)
		}
	}

	// EU-Gewährleistungshinweis (nur Waren) und Garantielabels (R-BEST-3, R-LBL-3)
	if o.HasPhysical {
		notice, err := publicAssets.ReadFile(pathNoticeJPEG)
		if err != nil {
			return nil, err
		}
		d.NewPage()
		if err := d.ImageWithLink(notice, cw, urlGuaranteeInfo); err != nil {
			return nil, err
		}
		d.Font(false, 10)
		d.Link(textGuaranteeLink+": "+urlGuaranteeInfo, urlGuaranteeInfo)
	}
	first := true
	for _, it := range o.Items {
		if !it.HasLabel() {
			continue
		}
		if first {
			d.NewPage()
			first = false
		}
		years, _ := labelYears(it.Warranty)
		d.Font(true, 11)
		d.Para("EU-Garantielabel: " + it.Name())
		d.Space(4)
		img := m.labelJPEG(it.LabelJPG)
		if img == nil || d.ImageWithLink(img, labelPDFWidth, urlCommercialGuara) != nil {
			d.Font(false, 10)
			d.Para(textLabelMissing)
			d.Para(labelAlt(years, it.Brand, it.Model))
		}
		d.Font(false, 10)
		d.Link(textCommercialLink+": "+urlCommercialGuara, urlCommercialGuara)
		d.Space(14)
	}
	return d.Bytes()
}

// labelJPEG liest ein gespeichertes Garantielabel-Bild (nil = fehlt).
func (m *module) labelJPEG(sum string) []byte {
	if !validLabelSum(sum) || m.d.DataDir == "" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(m.d.DataDir, labelDir, sum+".jpg"))
	if err != nil {
		return nil
	}
	return b
}

// validLabelSum: 64 Hex-Zeichen (SHA-256) – nie ein Pfad.
func validLabelSum(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
