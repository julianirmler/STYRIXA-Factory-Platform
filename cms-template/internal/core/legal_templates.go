package core

import (
	"encoding/json"
	"html"
	"strings"
)

// Vorlagen für Pflichtseiten als Editor.js-Blöcke (Session 5.1). Die
// Widerrufsbelehrung und das Muster-Widerrufsformular folgen wörtlich FAGG
// Anhang I Teil A und B in der Fassung BGBl. I Nr. 59/2026, gültig ab
// 01.10.2026 (RIS NOR40279264, abgerufen 03.12.2026). Die Gestaltungshinweise
// werden nach den gewählten Produktarten eingesetzt. Die Seiten entstehen als
// Entwurf; der Betreiber prüft und veröffentlicht (R-INF-4).

// TemplateOptions steuern die Vorlage.
type TemplateOptions struct {
	Goods, Digital, Service bool   // Produktarten im Shop
	CustomerPaysReturn      bool   // Rücksendekosten trägt der Kunde (Gestaltungshinweis 5 b)
	WithdrawURL             string // Adresse der Online-Widerrufsfunktion (absolut oder Pfad)
}

type tplBlock struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

type tplDoc []tplBlock

func (d *tplDoc) h(text string) {
	*d = append(*d, tplBlock{"header", map[string]any{"text": html.EscapeString(text), "level": 2}})
}

// p hängt einen Absatz an; text ist bereits Inline-HTML (escaped).
func (d *tplDoc) p(inline string) {
	*d = append(*d, tplBlock{"paragraph", map[string]any{"text": inline}})
}

func (d *tplDoc) list(items ...string) {
	li := make([]map[string]any, len(items))
	for i, s := range items {
		li[i] = map[string]any{"content": s, "items": []any{}}
	}
	*d = append(*d, tplBlock{"list", map[string]any{"style": "unordered", "items": li}})
}

func (d tplDoc) json() string {
	b, _ := json.Marshal(map[string]any{"blocks": []tplBlock(d)})
	return string(b)
}

func esc(s string) string { return html.EscapeString(s) }

func link(url string) string {
	return `<a href="` + esc(url) + `">` + esc(url) + `</a>`
}

// Bausteine aus Gestaltungshinweis 1.
const (
	possessGoods = "an dem Sie oder ein von Ihnen benannter Dritter, der nicht der Beförderer ist, die Waren in Besitz genommen haben bzw. hat"
	possessLast  = "an dem Sie oder ein von Ihnen benannter Dritter, der nicht der Beförderer ist, die letzte Ware in Besitz genommen haben bzw. hat"
)

// operatorContact: Name, Anschrift, Telefon und E-Mail (Gestaltungshinweis 2).
func operatorContact(op Operator) string {
	parts := []string{}
	for _, v := range []string{op.Name, op.Address()} {
		if v != "" {
			parts = append(parts, v)
		}
	}
	if op.Phone != "" {
		parts = append(parts, "Telefon "+op.Phone)
	}
	if op.Email != "" {
		parts = append(parts, "E-Mail "+op.Email)
	}
	if len(parts) == 0 {
		return "[Name, Anschrift, Telefonnummer und E-Mail-Adresse]"
	}
	return strings.Join(parts, ", ")
}

// WithdrawalTemplate: Widerrufsbelehrung nach Anhang I Teil A.
func WithdrawalTemplate(op Operator, o TemplateOptions) string {
	var d tplDoc
	d.h("Widerrufsrecht")
	d.p("Sie haben das Recht, binnen vierzehn Tagen ohne Angabe von Gründen diesen Vertrag zu widerrufen.")

	// [1] Fristbeginn
	var starts []string
	if o.Goods {
		starts = append(starts,
			"bei Verträgen über Waren ab dem Tag, "+possessGoods+";",
			"bei Verträgen über mehrere Waren, die Sie im Rahmen einer einheitlichen Bestellung bestellt haben und die getrennt geliefert werden, ab dem Tag, "+possessLast+";")
	}
	switch {
	case o.Service && o.Digital:
		starts = append(starts, "bei Verträgen über Dienstleistungen und über digitale Inhalte, die nicht auf einem körperlichen Datenträger geliefert werden, ab dem Tag des Vertragsabschlusses.")
	case o.Service:
		starts = append(starts, "bei Verträgen über Dienstleistungen ab dem Tag des Vertragsabschlusses.")
	case o.Digital:
		starts = append(starts, "bei Verträgen über digitale Inhalte, die nicht auf einem körperlichen Datenträger geliefert werden, ab dem Tag des Vertragsabschlusses.")
	}
	switch {
	case !o.Goods:
		d.p(esc("Die Widerrufsfrist beträgt vierzehn Tage ab dem Tag des Vertragsabschlusses."))
	default:
		d.p(esc("Die Widerrufsfrist beträgt vierzehn Tage"))
		last := len(starts) - 1
		starts[last] = strings.TrimSuffix(starts[last], ";")
		if !strings.HasSuffix(starts[last], ".") {
			starts[last] += "."
		}
		for i := range starts {
			starts[i] = esc(starts[i])
		}
		d.list(starts...)
	}

	// [2] Kontakt, [3] Online-Widerrufsfunktion (§ 13a FAGG)
	d.p(esc("Um Ihr Widerrufsrecht auszuüben, müssen Sie uns ("+operatorContact(op)+") mittels einer eindeutigen Erklärung (z. B. mit der Post versandter Brief oder E-Mail) über Ihren Entschluss, diesen Vertrag zu widerrufen, informieren. Sie können dafür das beigefügte Muster-Widerrufsformular verwenden, das jedoch nicht vorgeschrieben ist.") + " " +
		esc("Sie können Ihr Widerrufsrecht auch online unter ") + link(o.WithdrawURL) +
		esc(" („"+TextWithdraw+"“) ausüben. Wenn Sie diese Online-Funktion nutzen, übermitteln wir Ihnen auf einem dauerhaften Datenträger (z. B. durch eine E-Mail) unverzüglich eine Eingangsbestätigung mit Informationen zum Inhalt der Widerrufserklärung sowie dem Datum und der Uhrzeit ihres Eingangs."))
	d.p(esc("Zur Wahrung der Widerrufsfrist reicht es aus, dass Sie die Mitteilung über die Ausübung des Widerrufsrechts vor Ablauf der Widerrufsfrist absenden."))

	d.h("Folgen des Widerrufs")
	refund := "Wenn Sie diesen Vertrag widerrufen, haben wir Ihnen alle Zahlungen, die wir von Ihnen erhalten haben, einschließlich der Lieferkosten (mit Ausnahme der zusätzlichen Kosten, die sich daraus ergeben, dass Sie eine andere Art der Lieferung als die von uns angebotene, günstigste Standardlieferung gewählt haben), unverzüglich und spätestens binnen vierzehn Tagen ab dem Tag zurückzuzahlen, an dem die Mitteilung über Ihren Widerruf dieses Vertrags bei uns eingegangen ist. Für diese Rückzahlung verwenden wir dasselbe Zahlungsmittel, das Sie bei der ursprünglichen Transaktion eingesetzt haben, es sei denn, mit Ihnen wurde ausdrücklich etwas anderes vereinbart; in keinem Fall werden Ihnen wegen dieser Rückzahlung Entgelte berechnet."
	if o.Goods { // [4] – Abholung bietet das CMS nicht an
		refund += " Wir können die Rückzahlung verweigern, bis wir die Waren wieder zurückerhalten haben oder bis Sie den Nachweis erbracht haben, dass Sie die Waren zurückgesandt haben, je nachdem, welches der frühere Zeitpunkt ist."
	}
	d.p(esc(refund))
	if o.Goods { // [5]
		ret := "Sie haben die Waren unverzüglich und in jedem Fall spätestens binnen vierzehn Tagen ab dem Tag, an dem Sie uns über den Widerruf dieses Vertrags unterrichten, an uns zurückzusenden oder zu übergeben. Die Frist ist gewahrt, wenn Sie die Waren vor Ablauf der Frist von vierzehn Tagen absenden."
		if o.CustomerPaysReturn {
			ret += " Sie tragen die unmittelbaren Kosten der Rücksendung der Waren."
		} else {
			ret += " Wir tragen die Kosten der Rücksendung der Waren."
		}
		d.p(esc(ret))
		d.p(esc("Sie müssen für einen etwaigen Wertverlust der Waren nur aufkommen, wenn dieser Wertverlust auf einen zur Prüfung der Beschaffenheit, Eigenschaften und Funktionsweise der Waren nicht notwendigen Umgang mit ihnen zurückzuführen ist."))
	}
	if o.Service { // [6]
		d.p(esc("Haben Sie verlangt, dass die Dienstleistungen während der Widerrufsfrist beginnen soll, so haben Sie uns einen angemessenen Betrag zu zahlen, der dem Anteil der bis zu dem Zeitpunkt, zu dem Sie uns von der Ausübung des Widerrufsrechts hinsichtlich dieses Vertrags unterrichten, bereits erbrachten Dienstleistungen im Vergleich zum Gesamtumfang der im Vertrag vorgesehenen Dienstleistungen entspricht."))
	}
	return d.json()
}

// WithdrawalFormTemplate: Muster-Widerrufsformular nach Anhang I Teil B.
func WithdrawalFormTemplate(op Operator) string {
	var d tplDoc
	to := []string{}
	for _, v := range []string{op.Name, op.Address(), op.Email} {
		if v != "" {
			to = append(to, v)
		}
	}
	addr := strings.Join(to, ", ")
	if addr == "" {
		addr = "[Name, Anschrift und E-Mail-Adresse des Unternehmers]"
	}
	d.p(esc("(Wenn Sie den Vertrag widerrufen wollen, dann füllen Sie bitte dieses Formular aus und senden Sie es zurück)"))
	d.list(
		esc("An "+addr+":"),
		esc("Hiermit widerrufe(n) ich/wir (*) den von mir/uns (*) abgeschlossenen Vertrag über den Kauf der folgenden Waren (*)/die Erbringung der folgenden Dienstleistung (*)"),
		esc("Bestellt am (*)/erhalten am (*)"),
		esc("Name des/der Verbraucher(s)"),
		esc("Anschrift des/der Verbraucher(s)"),
		esc("Unterschrift des/der Verbraucher(s) (nur bei Mitteilung auf Papier)"),
		esc("Datum"),
	)
	d.p(esc("(*) Unzutreffendes streichen."))
	return d.json()
}

// AccessibilityTemplate: Gerüst der Barrierefreiheitserklärung (BaFG). Den
// Inhalt verantwortet der Betreiber.
func AccessibilityTemplate(op Operator) string {
	var d tplDoc
	name := op.Name
	if name == "" {
		name = "[Name des Unternehmens]"
	}
	d.p(esc(name + " ist bemüht, diese Website und den Online-Shop im Einklang mit dem Barrierefreiheitsgesetz (BaFG) barrierefrei zugänglich zu machen."))
	d.h("Stand der Vereinbarkeit")
	d.p(esc("[Bitte ergänzen: Wie und wann wurde die Barrierefreiheit geprüft? Welche Inhalte sind noch nicht barrierefrei und warum?]"))
	d.h("Feedback und Kontakt")
	contact := "Barrieren auf dieser Website können Sie uns melden"
	if op.Email != "" {
		contact += " per E-Mail an " + op.Email
	}
	d.p(esc(contact + "."))
	d.h("Durchsetzungsverfahren")
	d.p(esc("[Bitte ergänzen: zuständige Marktüberwachungsbehörde und wie Verbraucherinnen und Verbraucher sich an sie wenden können.]"))
	return d.json()
}

// OperatorContentTemplate: leere Seite mit Hinweis für Texte, die der
// Betreiber selbst liefert (AGB, Datenschutz, Versand & Zahlung).
func OperatorContentTemplate(kind LegalKind) string {
	var d tplDoc
	d.p(esc("[Bitte hier den Text einfügen. Den Inhalt verantwortet der Betreiber; STYRIXA stellt keine Rechtstexte bereit.]"))
	if kind == LegalShipping {
		d.list(esc("Liefergebiete und Lieferfristen (höchstens 30 Tage ohne Vereinbarung)"),
			esc("Versandkosten je Gebiet"), esc("Akzeptierte Zahlungsarten (ohne Zahlungsmittel-Aufschläge)"),
			esc("Rücksendekosten bzw. Kosten für Speditionsware"))
	}
	return d.json()
}

// LegalTemplate liefert die Vorlage einer Art.
func LegalTemplate(kind LegalKind, op Operator, o TemplateOptions) string {
	switch kind {
	case LegalWithdrawal:
		return WithdrawalTemplate(op, o)
	case LegalWithdrawalForm:
		return WithdrawalFormTemplate(op)
	case LegalAccessibility:
		return AccessibilityTemplate(op)
	}
	return OperatorContentTemplate(kind)
}
