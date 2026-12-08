package pdf

import (
	"bytes"
	"compress/zlib"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func testJPEG(t *testing.T, w, h int, gray bool) []byte {
	t.Helper()
	var img image.Image
	if gray {
		g := image.NewGray(image.Rect(0, 0, w, h))
		img = g
	} else {
		r := image.NewRGBA(image.Rect(0, 0, w, h))
		for x := 0; x < w; x++ {
			r.Set(x, 0, color.RGBA{0, 60, 160, 255})
		}
		img = r
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// checkStructure prüft xref-Tabelle und startxref und liefert die
// entpackten Content-Streams.
func checkStructure(t *testing.T, pdf []byte) (contents []string) {
	t.Helper()
	if !bytes.HasPrefix(pdf, []byte("%PDF-1.4\n")) || !bytes.HasSuffix(pdf, []byte("%%EOF\n")) {
		t.Fatal("Kopf/Ende fehlt")
	}
	m := regexp.MustCompile(`startxref\n(\d+)\n%%EOF\n$`).FindSubmatch(pdf)
	if m == nil {
		t.Fatal("startxref fehlt")
	}
	xref, _ := strconv.Atoi(string(m[1]))
	if !bytes.HasPrefix(pdf[xref:], []byte("xref\n0 ")) {
		t.Fatalf("startxref zeigt nicht auf xref: %q", pdf[xref:xref+10])
	}
	lines := strings.Split(string(pdf[xref:]), "\n")
	hdr := strings.Fields(lines[1])
	count, _ := strconv.Atoi(hdr[1])
	if lines[2] != "0000000000 65535 f " {
		t.Fatalf("Eintrag 0: %q", lines[2])
	}
	for i := 1; i < count; i++ {
		e := lines[2+i]
		if len(e) != 19 || !strings.HasSuffix(e, " 00000 n ") { // + \n = 20 Byte
			t.Fatalf("xref-Eintrag %d: %q", i, e)
		}
		off, _ := strconv.Atoi(e[:10])
		want := strconv.Itoa(i) + " 0 obj\n"
		if !bytes.HasPrefix(pdf[off:], []byte(want)) {
			t.Fatalf("Objekt %d: Offset %d zeigt auf %q", i, off, pdf[off:off+12])
		}
	}
	if !strings.Contains(string(pdf[xref:]), "/Size "+strconv.Itoa(count)+" ") {
		t.Error("/Size passt nicht")
	}
	// Flate-Streams entpacken
	re := regexp.MustCompile(`(?s)/Filter /FlateDecode /Length (\d+) >>\nstream\n`)
	for _, loc := range re.FindAllSubmatchIndex(pdf, -1) {
		n, _ := strconv.Atoi(string(pdf[loc[2]:loc[3]]))
		data := pdf[loc[1] : loc[1]+n]
		if !bytes.HasPrefix(pdf[loc[1]+n:], []byte("\nendstream")) {
			t.Fatal("Stream-Länge falsch")
		}
		zr, err := zlib.NewReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(zr)
		contents = append(contents, string(b))
	}
	return contents
}

func TestPDFStructureAndUmlauts(t *testing.T) {
	d := New("Vertragsunterlagen STX-2026-000001 – Grüße", "Huber GmbH")
	d.SetCreated(time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC))
	d.Font(true, 14)
	d.Para("Bestellung (STX) \\ Grüße")
	d.Font(false, 10)
	d.Para("Größe: äöü ÄÖÜ ß – € 12,90 „Zitat“ • Dvořák 😀 漢字")
	d.Table([]float64{300, 60, 120}, []Align{Left, Right, Right}, [][]string{{"Artikel", "Menge", "Summe"}, {"Grüner Veltliner", "2", "€\u00a029,80"}}, true)
	d.Link("Ihre gesetzlichen Gewährleistungsrechte", "https://europa.eu/youreurope/garantien")
	pdf, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	cs := checkStructure(t, pdf)
	if len(cs) != 1 {
		t.Fatalf("%d Streams", len(cs))
	}
	c := cs[0]
	for _, want := range []string{
		`(Bestellung \(STX\) \\ Gr` + "\xfc\xdf" + `e)`,
		"Gr\xf6\xdf" + "e: \xe4\xf6\xfc \xc4\xd6\xdc \xdf \x96 \x80 12,90 \x84Zitat\x93 \x95 Dvor\xe1k ? ??",
		"\x80\xa029,80",
		"/F2 14 Tf",
		"Seite 1 von 1",
	} {
		if !strings.Contains(c, want) {
			t.Errorf("Inhalt ohne %q:\n%q", want, c)
		}
	}
	s := string(pdf)
	for _, want := range []string{"/BaseFont /Helvetica /Encoding /WinAnsiEncoding", "/BaseFont /Helvetica-Bold", "/Subtype /Link",
		"/URI (https://europa.eu/youreurope/garantien)", "/CreationDate (D:20261208100000Z)", "/Title <FEFF0056"} {
		if !strings.Contains(s, want) {
			t.Errorf("PDF ohne %q", want)
		}
	}
}

func TestPDFMultiPage(t *testing.T) {
	d := New("Lang", "")
	for i := 0; i < 120; i++ {
		d.Para("Absatz " + strconv.Itoa(i) + ": " + strings.Repeat("Widerrufsbelehrung ", 12))
	}
	pdf, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	cs := checkStructure(t, pdf)
	n := len(d.pages)
	if n < 5 || len(cs) != n || !strings.Contains(string(pdf), "/Count "+strconv.Itoa(n)+" ") {
		t.Fatalf("Seiten %d, Streams %d", n, len(cs))
	}
	if !strings.Contains(cs[1], "Seite 2 von "+strconv.Itoa(n)) || !strings.Contains(cs[n-1], "Absatz 119") {
		t.Error("Fußzeile oder letzter Absatz fehlt")
	}
	// keine Zeile unterhalb des unteren Rands (y < Margin)
	for _, c := range cs {
		for _, m := range regexp.MustCompile(`Tf ([\d.]+) ([\d.]+) Td`).FindAllStringSubmatch(c, -1) {
			y, _ := strconv.ParseFloat(m[2], 64)
			if y < Margin-footer && !strings.Contains(c, "Seite") {
				t.Fatalf("Text unter dem Rand: %v", y)
			}
		}
	}
}

func TestPDFImages(t *testing.T) {
	rgb := testJPEG(t, 120, 60, false)
	gray := testJPEG(t, 10, 10, true)
	d := New("Bilder", "")
	if err := d.Image(rgb, MM(40)); err != nil {
		t.Fatal(err)
	}
	if err := d.ImageWithLink(rgb, MM(20), "https://example.eu"); err != nil { // gleiches Bild: ein Objekt
		t.Fatal(err)
	}
	if err := d.Image(gray, 50); err != nil {
		t.Fatal(err)
	}
	if err := d.Image([]byte("kein jpeg"), 50); err != ErrImage {
		t.Errorf("kein JPEG: %v", err)
	}
	pdf, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	checkStructure(t, pdf)
	s := string(pdf)
	if strings.Count(s, "/Subtype /Image") != 2 || !strings.Contains(s, "/Width 120 /Height 60 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length "+strconv.Itoa(len(rgb))) ||
		!strings.Contains(s, "/DeviceGray") || !bytes.Contains(pdf, rgb) {
		t.Errorf("Bilder falsch eingebettet")
	}
	// Seitenverhältnis: 40 mm breit → 20 mm hoch
	cs := checkStructure(t, pdf)
	if !strings.Contains(cs[0], num(MM(40))+" 0 0 "+num(MM(20))+" ") {
		t.Errorf("Bildgröße: %q", cs[0])
	}
}

func TestPDFRejectsCMYK(t *testing.T) {
	var b bytes.Buffer
	img := image.NewCMYK(image.Rect(0, 0, 4, 4))
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	cfg, _ := jpeg.DecodeConfig(bytes.NewReader(b.Bytes()))
	if cfg.ColorModel != color.CMYKModel {
		t.Skip("Encoder schreibt kein CMYK-JPEG") // image/jpeg kodiert CMYK als YCbCr
	}
	if err := New("x", "").Image(b.Bytes(), 10); err != ErrImage {
		t.Errorf("CMYK: %v", err)
	}
}

func TestEncodeAndWrap(t *testing.T) {
	for in, want := range map[string]string{
		"Grüße":          "Gr\xfc\xdfe",
		"Łódź Dvořák":    "L\xf3dz Dvor\xe1k",
		"Ţară Șase":      "Tara Sase",
		"a\u0301":        "a", // kombinierende Zeichen fallen weg
		"x\x00y\x07z":    "xyz",
		"日本 😀":           "?? ?",
		"\u202f€":        " \x80",
		"tab\tdanach":    "tab danach",
		"Zeile\nZeile 2": "Zeile\nZeile 2",
	} {
		if got := string(Encode(in)); got != want {
			t.Errorf("Encode(%q) = %q, will %q", in, got, want)
		}
	}
	if widths[0][0xA0] == 0 || widths[0][0x80] != 556 || widths[1]['W'] != 944 || widths[0]['i'] != 222 {
		t.Error("Breitentabelle unplausibel")
	}
	text := strings.Repeat("Verbraucherinnen und Verbraucher können ihre Rechte geltend machen. ", 6) + strings.Repeat("X", 200)
	for _, bold := range []bool{false, true} {
		lines := Wrap(text, bold, 10, 200)
		if len(lines) < 6 {
			t.Fatalf("zu wenige Zeilen: %d", len(lines))
		}
		for _, l := range lines {
			if winWidth(l, bold, 10) > 200 {
				t.Errorf("Zeile zu breit: %q", l)
			}
		}
	}
	if got := Wrap("a\n\nb", false, 10, 100); len(got) != 3 || got[1] != nil {
		t.Errorf("Leerzeile: %q", got)
	}
	if got := Wrap("€\u00a012,90 Summe", false, 10, 40); string(got[0]) != "\x80\xa012,90" {
		t.Errorf("NBSP trennt: %q", got)
	}
}

func TestHTMLText(t *testing.T) {
	src := `<h2>§ 1 Geltung</h2><p>Diese AGB gelten f&uuml;r <b>alle</b>
	Bestellungen.<br>Zweite Zeile</p><!-- <p>versteckt</p> --><ul><li>erstens</li><li>zweitens &amp; drittens</li></ul>
	<script>alert(1)</script><table><tr><td>A</td><td>B</td></tr></table><p></p>`
	got := HTMLText(src)
	want := []Block{{"§ 1 Geltung", true}, {"Diese AGB gelten für alle Bestellungen.\nZweite Zeile", false},
		{"• erstens", false}, {"• zweitens & drittens", false}, {"A  B", false}}
	if len(got) != len(want) {
		t.Fatalf("%d Blöcke: %#v", len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Block %d: %#v, will %#v", i, got[i], want[i])
		}
	}
}
