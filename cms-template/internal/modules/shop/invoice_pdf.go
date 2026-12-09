package shop

import (
	"strings"

	"github.com/julianirmler/styrixa-cms/internal/core"
	"github.com/julianirmler/styrixa-cms/internal/pdf"
)

// Rechnung und Rechnungskorrektur als PDF (R-RE-1) mit den Pflichtangaben
// nach § 11 Abs. 1 UStG: Aussteller mit Anschrift und UID, Empfänger,
// Ausstellungsdatum, fortlaufende Nummer, Menge und Bezeichnung, Tag der
// Lieferung bzw. Leistung je Position, Entgelt je Steuersatz, Steuersatz und
// Steuerbetrag – bzw. der Kleinunternehmer-Hinweis. Mit OSS: Ort der Leistung
// und das Land, dessen Umsatzsteuer gilt. Nur aus dem Snapshot, nie aus
// aktuellen Daten.

const textOSSNote = "Ort der Leistung in einem anderen EU-Mitgliedstaat: Die Umsatzsteuer wird nach dem Satz dieses Landes berechnet und über den One-Stop-Shop (OSS) erklärt."

func invoicePDF(d invoiceDoc) ([]byte, error) {
	title := d.title()
	doc := pdf.New(title+" "+d.Number, title+" "+d.Number+" · "+d.SellerName)
	doc.SetCreated(d.Issued)
	cw := pdf.ContentWidth()
	neg := ""
	if d.Kind == kindCreditNote {
		neg = "-"
	}
	money := func(c Cents) string {
		if c == 0 {
			return d.money(0)
		}
		return neg + d.money(c)
	}

	doc.Font(true, 16)
	doc.Para(title)
	doc.Font(false, 10)
	prefix := "Rechnungs"
	if d.Kind == kindCreditNote {
		prefix = "Korrektur"
	}
	head := [][]string{
		{prefix + "nummer", d.Number},
		{prefix + "datum", localDate(d.Issued)},
		{"Bestellung", d.OrderNumber + " vom " + localDate(d.OrderDate)},
	}
	if d.Kind == kindCreditNote {
		head = append(head, []string{"Zu Rechnung", d.RefNumber + " vom " + localDate(d.RefDate)})
	}
	doc.Table([]float64{130, cw - 130}, []pdf.Align{pdf.Left, pdf.Left}, head, false)
	doc.Space(10)

	doc.Font(true, 11)
	doc.Para("Rechnungsaussteller")
	doc.Font(false, 10)
	doc.Para(d.Seller)
	doc.Space(6)
	doc.Font(true, 11)
	doc.Para("Rechnungsempfänger")
	doc.Font(false, 10)
	doc.Para(customerBlock(d.Customer))
	doc.Space(10)

	// Positionen
	doc.Font(true, 11)
	if d.Kind == kindCreditNote {
		doc.Para("Erstattete Leistungen")
	} else {
		doc.Para("Leistungen")
	}
	doc.Font(false, 9.5)
	cols := []float64{40, cw - 245, 45, 75, 85}
	align := []pdf.Align{pdf.Right, pdf.Left, pdf.Right, pdf.Right, pdf.Right}
	rows := [][]string{{"Menge", "Bezeichnung", "USt.", "Einzelpreis", "Betrag"}}
	for _, l := range d.Lines {
		name := l.Name
		if l.SKU != "" {
			name += "\nArt.-Nr. " + l.SKU
		}
		if l.Date != "" {
			name += "\n" + l.Date
		}
		rows = append(rows, []string{itoa(l.Qty), name, d.rateCell(l.RateBP), d.money(l.Unit), money(l.Gross)})
	}
	if d.Shipping > 0 {
		name := "Versand"
		if d.ShipMethod != "" {
			name += " (" + d.ShipMethod + ")"
		}
		rows = append(rows, []string{"1", name, "", d.money(d.Shipping), money(d.Shipping)})
	}
	doc.Table(cols, align, rows, true)
	doc.Rule()
	sumCols := []float64{cw - 85, 85}
	sumAlign := []pdf.Align{pdf.Right, pdf.Right}
	if d.Discount > 0 {
		doc.Table(sumCols, sumAlign, [][]string{{"Rabatt", "-" + d.money(d.Discount)}}, false)
	}
	doc.Font(true, 10)
	label := "Gesamtbetrag"
	if d.Kind == kindCreditNote {
		label = "Erstattungsbetrag"
	}
	doc.Table(sumCols, sumAlign, [][]string{{label, money(d.Total)}}, false)
	doc.Space(6)

	// Umsatzsteuer je Satz
	doc.Font(false, 9.5)
	if d.SmallBusiness && d.Tax == 0 {
		doc.Para(TextSmallBusiness)
	} else {
		doc.Font(true, 10)
		doc.Para("Umsatzsteuer")
		doc.Font(false, 9.5)
		tcols := []float64{cw - 255, 85, 85, 85}
		talign := []pdf.Align{pdf.Left, pdf.Right, pdf.Right, pdf.Right}
		trows := [][]string{{"Steuersatz", "Entgelt netto", "Umsatzsteuer", "Brutto"}}
		oss := false
		for _, t := range d.Taxes {
			name := rateText(t.RateBP) + " % USt. " + core.CountryName(t.Country)
			if t.Supply != t.Country || t.Country != d.ShopCountry {
				name += "\nOrt der Leistung: " + core.CountryName(t.Supply)
				oss = oss || t.Country != d.ShopCountry
			}
			trows = append(trows, []string{name, money(t.Net()), money(t.Tax), money(t.Gross)})
		}
		trows = append(trows, []string{"Summe", money(d.Total - d.Tax), money(d.Tax), money(d.Total)})
		doc.Table(tcols, talign, trows, true)
		if oss {
			doc.Space(4)
			doc.Para(textOSSNote)
		}
	}
	doc.Space(8)

	doc.Font(true, 10)
	doc.Para("Zahlung")
	doc.Font(false, 10)
	doc.Para(d.Payment)
	if d.Reason != "" {
		doc.Para("Grund: " + d.Reason)
	}
	return doc.Bytes()
}

func (d invoiceDoc) rateCell(bp int64) string {
	if d.SmallBusiness && d.Tax == 0 {
		return "–"
	}
	return rateText(bp) + " %"
}

func customerBlock(a address) string {
	var b strings.Builder
	b.WriteString(a.Name)
	if a.Company != "" {
		b.WriteString("\n" + a.Company)
	}
	b.WriteString("\n" + a.Street + "\n" + strings.TrimSpace(a.Zip+" "+a.City) + "\n" + core.CountryName(a.Country))
	return b.String()
}
