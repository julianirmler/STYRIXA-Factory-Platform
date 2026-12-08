// Package pdf ist ein kleiner PDF-Schreiber (ADR-007) für Vertragsunterlagen
// und Rechnungen: A4-Seiten mit fließendem Text in Helvetica/Helvetica-Bold
// (Standard-14-Schriften, WinAnsiEncoding: ä ö ü ß €), einfachen Tabellen,
// Linien, klickbaren Links und JPEG-Bildern (DCTDecode, Rohdaten unverändert –
// keine Bildverarbeitung am Server, ADR-001). Nur Standardbibliothek.
package pdf

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"errors"
	"fmt"
	"image/color"
	"image/jpeg"
	"strconv"
	"strings"
	"time"
)

// Maße in Punkt (1 pt = 1/72 Zoll). A4 = 210 × 297 mm.
const (
	PageW  = 595.28
	PageH  = 841.89
	Margin = 56.69 // 2 cm
	footer = 28.0  // Platz für die Fußzeile
)

// MM rechnet Millimeter in Punkt um.
func MM(mm float64) float64 { return mm * 72 / 25.4 }

// Align ist die Ausrichtung einer Tabellenspalte.
type Align int

const (
	Left Align = iota
	Right
)

type xImage struct {
	data []byte
	w, h int
	gray bool
	name string
	obj  int
}

type link struct {
	x1, y1, x2, y2 float64
	uri            string
}

type page struct {
	buf   bytes.Buffer
	links []link
}

// Doc ist ein PDF im Aufbau. Text fließt von oben nach unten; reicht der
// Platz nicht, beginnt automatisch eine neue Seite.
type Doc struct {
	title, footerText string
	pages             []*page
	cur               *page
	y                 float64 // Grundlinie der nächsten Zeile, von oben gemessen
	bold              bool
	size              float64
	images            []*xImage
	imgBySum          map[string]*xImage
	created           time.Time
}

// New beginnt ein Dokument mit Titel (Info-Wörterbuch) und Fußzeilentext
// („Seite n von m“ wird angehängt).
func New(title, footerText string) *Doc {
	d := &Doc{title: title, footerText: footerText, size: 10, imgBySum: map[string]*xImage{}, created: time.Now()}
	d.NewPage()
	return d
}

// SetCreated setzt das Erstellungsdatum (für reproduzierbare Tests).
func (d *Doc) SetCreated(t time.Time) { d.created = t }

// ContentWidth ist die nutzbare Breite zwischen den Rändern.
func ContentWidth() float64 { return PageW - 2*Margin }

// NewPage beginnt eine neue Seite.
func (d *Doc) NewPage() {
	d.cur = &page{}
	d.pages = append(d.pages, d.cur)
	d.y = Margin
}

// Font wählt Schnitt und Größe für den folgenden Text.
func (d *Doc) Font(bold bool, size float64) { d.bold, d.size = bold, size }

// Space fügt senkrechten Abstand ein.
func (d *Doc) Space(pt float64) {
	d.y += pt
	if d.y > PageH-Margin-footer {
		d.NewPage()
	}
}

func (d *Doc) lineHeight() float64 { return d.size * 1.35 }

// ensure beginnt eine neue Seite, wenn h nicht mehr passt.
func (d *Doc) ensure(h float64) {
	if d.y+h > PageH-Margin-footer && d.y > Margin {
		d.NewPage()
	}
}

func fontIndex(bold bool) int {
	if bold {
		return 1
	}
	return 0
}

// TextWidth misst s in der Schrift (bold, size).
func TextWidth(s string, bold bool, size float64) float64 {
	return winWidth(Encode(s), bold, size)
}

func winWidth(b []byte, bold bool, size float64) float64 {
	var w int
	f := fontIndex(bold)
	for _, c := range b {
		w += int(widths[f][c])
	}
	return float64(w) * size / 1000
}

// textAt setzt eine Zeile ab x auf der aktuellen Grundlinie.
func (d *Doc) textAt(x float64, enc []byte) {
	fmt.Fprintf(&d.cur.buf, "BT /F%d %s Tf %s %s Td (%s) Tj ET\n", fontIndex(d.bold)+1, num(d.size), num(x), num(PageH-d.y), escape(enc))
}

// Para setzt einen Absatz mit Umbruch auf die Breite zwischen den Rändern
// (abzüglich indent). Zeilenumbrüche im Text bleiben erhalten.
func (d *Doc) Para(text string) { d.ParaIndent(text, 0) }

// ParaIndent wie Para, eingerückt um indent Punkt.
func (d *Doc) ParaIndent(text string, indent float64) {
	for _, line := range Wrap(text, d.bold, d.size, ContentWidth()-indent) {
		d.ensure(d.lineHeight())
		d.y += d.size
		d.textAt(Margin+indent, line)
		d.y += d.lineHeight() - d.size
	}
}

// Link setzt einen klickbaren Text (eine Zeile; zu lange Texte werden
// umbrochen, jede Zeile verweist auf uri).
func (d *Doc) Link(text, uri string) {
	for _, line := range Wrap(text, d.bold, d.size, ContentWidth()) {
		d.ensure(d.lineHeight())
		d.y += d.size
		fmt.Fprintf(&d.cur.buf, "0 0.2 0.6 rg\n")
		d.textAt(Margin, line)
		fmt.Fprintf(&d.cur.buf, "0 g\n")
		w := winWidth(line, d.bold, d.size)
		base := PageH - d.y
		d.cur.links = append(d.cur.links, link{Margin, base - d.size*0.25, Margin + w, base + d.size*0.85, uri})
		d.y += d.lineHeight() - d.size
	}
}

// Rule zieht eine waagrechte Linie über die Inhaltsbreite.
func (d *Doc) Rule() {
	d.ensure(8)
	d.y += 4
	fmt.Fprintf(&d.cur.buf, "0.5 w 0.6 G %s %s m %s %s l S 0 G\n", num(Margin), num(PageH-d.y), num(PageW-Margin), num(PageH-d.y))
	d.y += 4
}

// Table setzt Zeilen mit festen Spaltenbreiten (Summe ≤ ContentWidth). Zellen
// werden umbrochen; header = erste Zeile fett, mit Linie darunter.
func (d *Doc) Table(cols []float64, align []Align, rows [][]string, header bool) {
	bold := d.bold
	for ri, row := range rows {
		d.bold = bold || (header && ri == 0)
		cells := make([][][]byte, len(cols))
		lines := 1
		for i := range cols {
			if i < len(row) {
				cells[i] = Wrap(row[i], d.bold, d.size, cols[i]-6)
			}
			lines = max(lines, len(cells[i]))
		}
		d.ensure(float64(lines) * d.lineHeight())
		for l := 0; l < lines; l++ {
			d.y += d.size
			x := Margin
			for i, w := range cols {
				if l < len(cells[i]) {
					tx := x
					if i < len(align) && align[i] == Right {
						tx = x + w - 6 - winWidth(cells[i][l], d.bold, d.size)
					}
					d.textAt(tx, cells[i][l])
				}
				x += w
			}
			d.y += d.lineHeight() - d.size
		}
		if header && ri == 0 {
			fmt.Fprintf(&d.cur.buf, "0.5 w 0.6 G %s %s m %s %s l S 0 G\n", num(Margin), num(PageH-d.y+2), num(Margin+sum(cols)), num(PageH-d.y+2))
			d.y += 2
		}
	}
	d.bold = bold
}

func sum(a []float64) (s float64) {
	for _, v := range a {
		s += v
	}
	return
}

// ErrImage: kein verwendbares JPEG (kein JPEG, CMYK oder beschädigt).
var ErrImage = errors.New("pdf: Bild ist kein RGB- oder Graustufen-JPEG")

func (d *Doc) addImage(data []byte) (*xImage, error) {
	sum := sha256.Sum256(data)
	key := string(sum[:])
	if im, ok := d.imgBySum[key]; ok {
		return im, nil
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, ErrImage
	}
	im := &xImage{data: data, w: cfg.Width, h: cfg.Height, name: "Im" + strconv.Itoa(len(d.images)+1)}
	switch cfg.ColorModel {
	case color.GrayModel:
		im.gray = true
	case color.YCbCrModel, color.RGBAModel, color.NRGBAModel:
	default:
		return nil, ErrImage
	}
	d.images = append(d.images, im)
	d.imgBySum[key] = im
	return im, nil
}

// Image setzt ein JPEG in der Breite w (Punkt) linksbündig an die aktuelle
// Position; die Höhe folgt dem Seitenverhältnis. Passt es nicht mehr auf die
// Seite, beginnt eine neue. Ist es höher als eine Seite, wird es verkleinert.
func (d *Doc) Image(data []byte, w float64) error {
	im, err := d.addImage(data)
	if err != nil {
		return err
	}
	h := w * float64(im.h) / float64(im.w)
	maxH := PageH - 2*Margin - footer
	if h > maxH {
		w, h = w*maxH/h, maxH
	}
	d.ensure(h)
	fmt.Fprintf(&d.cur.buf, "q %s 0 0 %s %s %s cm /%s Do Q\n", num(w), num(h), num(Margin), num(PageH-d.y-h), im.name)
	d.y += h
	return nil
}

// linkArea macht eine Fläche (von oben gemessen) zum Link auf uri.
func (d *Doc) linkArea(x, top, w, h float64, uri string) {
	d.cur.links = append(d.cur.links, link{x, PageH - top - h, x + w, PageH - top, uri})
}

// ImageWithLink wie Image, das ganze Bild ist zusätzlich ein Link auf uri.
func (d *Doc) ImageWithLink(data []byte, w float64, uri string) error {
	im, err := d.addImage(data)
	if err != nil {
		return err
	}
	h := w * float64(im.h) / float64(im.w)
	maxH := PageH - 2*Margin - footer
	if h > maxH {
		w, h = w*maxH/h, maxH
	}
	d.ensure(h)
	top := d.y
	if err := d.Image(data, w); err != nil {
		return err
	}
	d.linkArea(Margin, top, w, h, uri)
	return nil
}

// Bytes schreibt das fertige PDF.
func (d *Doc) Bytes() ([]byte, error) {
	var out bytes.Buffer
	var offsets []int
	obj := func(body func()) int {
		offsets = append(offsets, out.Len())
		n := len(offsets)
		fmt.Fprintf(&out, "%d 0 obj\n", n)
		body()
		out.WriteString("\nendobj\n")
		return n
	}
	stream := func(dict string, data []byte) {
		fmt.Fprintf(&out, "<< %s /Length %d >>\nstream\n", dict, len(data))
		out.Write(data)
		out.WriteString("\nendstream")
	}
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")

	// Feste Nummern: 1 Katalog, 2 Seitenbaum, 3/4 Schriften, 5 Info.
	// Seiten folgen danach; der Seitenbaum braucht ihre Nummern, deshalb
	// werden sie vorab berechnet.
	nImg := len(d.images)
	firstImg := 6
	firstPage := firstImg + nImg
	pageNums := make([]int, len(d.pages))
	n := firstPage
	for i, p := range d.pages {
		pageNums[i] = n
		n += 2 + len(p.links) // Seite, Inhalt, Link-Annotationen
	}

	obj(func() { out.WriteString("<< /Type /Catalog /Pages 2 0 R >>") })
	obj(func() {
		kids := make([]string, len(pageNums))
		for i, p := range pageNums {
			kids[i] = strconv.Itoa(p) + " 0 R"
		}
		fmt.Fprintf(&out, "<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(pageNums))
	})
	obj(func() {
		out.WriteString("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	})
	obj(func() {
		out.WriteString("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")
	})
	obj(func() {
		fmt.Fprintf(&out, "<< /Title %s /Producer (STYRIXA CMS) /CreationDate (D:%s) >>", pdfText(d.title), d.created.UTC().Format("20060102150405Z"))
	})
	for _, im := range d.images {
		cs := "/DeviceRGB"
		if im.gray {
			cs = "/DeviceGray"
		}
		im.obj = obj(func() {
			stream(fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace %s /BitsPerComponent 8 /Filter /DCTDecode", im.w, im.h, cs), im.data)
		})
	}
	var xobj strings.Builder
	for _, im := range d.images {
		fmt.Fprintf(&xobj, "/%s %d 0 R ", im.name, im.obj)
	}
	for i, p := range d.pages {
		var annots []string
		for j := range p.links {
			annots = append(annots, strconv.Itoa(pageNums[i]+2+j)+" 0 R")
		}
		obj(func() {
			fmt.Fprintf(&out, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %s %s] /Resources << /Font << /F1 3 0 R /F2 4 0 R >>", num(PageW), num(PageH))
			if xobj.Len() > 0 {
				fmt.Fprintf(&out, " /XObject << %s>>", xobj.String())
			}
			fmt.Fprintf(&out, " >> /Contents %d 0 R", pageNums[i]+1)
			if len(annots) > 0 {
				fmt.Fprintf(&out, " /Annots [%s]", strings.Join(annots, " "))
			}
			out.WriteString(" >>")
		})
		content := p.buf.Bytes()
		if d.footerText != "" || len(d.pages) > 1 {
			var f bytes.Buffer
			label := Encode(strings.TrimSpace(d.footerText + "  ·  Seite " + strconv.Itoa(i+1) + " von " + strconv.Itoa(len(d.pages))))
			fmt.Fprintf(&f, "0.4 g BT /F1 8 Tf %s %s Td (%s) Tj ET 0 g\n", num(Margin), num(Margin-footer+12), escape(label))
			content = append(append([]byte{}, content...), f.Bytes()...)
		}
		var z bytes.Buffer
		zw := zlib.NewWriter(&z)
		if _, err := zw.Write(content); err != nil {
			return nil, err
		}
		if err := zw.Close(); err != nil {
			return nil, err
		}
		obj(func() { stream("/Filter /FlateDecode", z.Bytes()) })
		for _, l := range p.links {
			obj(func() {
				fmt.Fprintf(&out, "<< /Type /Annot /Subtype /Link /Rect [%s %s %s %s] /Border [0 0 0] /A << /S /URI /URI %s >> >>",
					num(l.x1), num(l.y1), num(l.x2), num(l.y2), pdfASCII(l.uri))
			})
		}
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /Info 5 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return out.Bytes(), nil
}

// num formatiert eine Zahl mit höchstens zwei Nachkommastellen.
func num(f float64) string {
	s := strconv.FormatFloat(f, 'f', 2, 64)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "" || s == "-0" {
		return "0"
	}
	return s
}

// escape maskiert \ ( ) in einem Literal-String; andere Bytes bleiben.
func escape(b []byte) string {
	var s strings.Builder
	for _, c := range b {
		switch c {
		case '\\', '(', ')':
			s.WriteByte('\\')
			s.WriteByte(c)
		case '\r':
			s.WriteString(`\r`)
		case '\n':
			s.WriteString(`\n`)
		default:
			s.WriteByte(c)
		}
	}
	return s.String()
}

// pdfText kodiert Text für das Info-Wörterbuch als UTF-16BE mit BOM.
func pdfText(s string) string {
	var b strings.Builder
	b.WriteString("<FEFF")
	for _, r := range s {
		if r > 0xFFFF {
			r = '?'
		}
		fmt.Fprintf(&b, "%04X", r)
	}
	b.WriteString(">")
	return b.String()
}

// pdfASCII schreibt eine URI als Literal-String (nur druckbares ASCII).
func pdfASCII(s string) string {
	var b []byte
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 0x20 && c < 0x7f {
			b = append(b, c)
		}
	}
	return "(" + escape(b) + ")"
}
