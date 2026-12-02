package content

import (
	"reflect"
	"strings"
	"testing"
)

func doc(blocks ...string) string {
	return `{"time":1,"blocks":[` + strings.Join(blocks, ",") + `],"version":"2.31.0"}`
}

// Abnahme Session 3.1: Renderer-Test je Blocktyp.
func TestRenderBlocks(t *testing.T) {
	for _, tc := range []struct{ name, block, want string }{
		{"paragraph", `{"id":"a","type":"paragraph","data":{"text":"Hallo <b>Welt</b> &amp; mehr"}}`,
			`<p class="stx-paragraph">` + "Hallo <b>Welt</b> &amp; mehr</p>\n"},
		{"paragraph leer", `{"type":"paragraph","data":{"text":"  "}}`, ""},
		{"header h2", `{"type":"header","data":{"text":"Unsere Öffnungszeiten","level":2}}`,
			`<h2 class="stx-heading" id="unsere-oeffnungszeiten">Unsere Öffnungszeiten</h2>` + "\n"},
		{"header h4", `{"type":"header","data":{"text":"<i>Kurz</i>","level":4}}`, `<h4 class="stx-heading" id="kurz"><i>Kurz</i></h4>` + "\n"},
		{"list unordered", `{"type":"list","data":{"style":"unordered","items":[{"content":"A","items":[]},{"content":"<b>B</b>","items":[{"content":"B1","items":[]}]}]}}`,
			`<ul class="stx-list">` + "<li>A</li><li><b>B</b><ul><li>B1</li></ul></li></ul>\n"},
		{"list ordered, String-Items", `{"type":"list","data":{"style":"ordered","items":["eins","zwei"]}}`,
			`<ol class="stx-list">` + "<li>eins</li><li>zwei</li></ol>\n"},
		{"quote", `{"type":"quote","data":{"text":"Gut <script>","caption":"Kundin","alignment":"left"}}`,
			`<figure class="stx-quote">` + "<blockquote><p>Gut &lt;script&gt;</p></blockquote><figcaption>Kundin</figcaption></figure>\n"},
		{"quote ohne caption", `{"type":"quote","data":{"text":"Gut"}}`, `<blockquote class="stx-quote">` + "<p>Gut</p></blockquote>\n"},
		{"delimiter", `{"type":"delimiter","data":{}}`, `<hr class="stx-delimiter">` + "\n"},
		{"image", `{"type":"image","data":{"file":{"url":"/media/werkstatt.webp"},"caption":"Unsere <b>Werkstatt</b>","alt":"Werkstatt \"innen\""}}`,
			`<figure class="stx-image"><img src="/media/werkstatt.webp" alt="Werkstatt &#34;innen&#34;" loading="lazy" decoding="async"><figcaption>Unsere <b>Werkstatt</b></figcaption></figure>` + "\n"},
		{"image https", `{"type":"image","data":{"url":"https://cdn.example.at/a.jpg","alt":""}}`,
			`<figure class="stx-image"><img src="https://cdn.example.at/a.jpg" alt="" loading="lazy" decoding="async"></figure>` + "\n"},
		{"image aus Mediathek mit srcset", `{"type":"image","data":{"url":"/media/abc-960.webp","alt":"Hof","width":960,"height":640,"variants":[{"url":"/media/abc-480.webp","width":480},{"url":"/media/abc-960.webp","width":960},{"url":"/media/abc-1920.webp","width":1920}]}}`,
			`<figure class="stx-image"><img src="/media/abc-960.webp" srcset="/media/abc-480.webp 480w, /media/abc-960.webp 960w, /media/abc-1920.webp 1920w" sizes="(min-width: 48rem) 42rem, 100vw" width="960" height="640" alt="Hof" loading="lazy" decoding="async"></figure>` + "\n"},
		{"image eine Variante ohne srcset", `{"type":"image","data":{"url":"/media/abc-300.jpg","alt":"","width":300,"height":200,"variants":[{"url":"/media/abc-300.jpg","width":300}]}}`,
			`<figure class="stx-image"><img src="/media/abc-300.jpg" width="300" height="200" alt="" loading="lazy" decoding="async"></figure>` + "\n"},
		{"image http ausgelassen", `{"type":"image","data":{"url":"http://example.at/a.jpg"}}`, ""},
		{"image javascript ausgelassen", `{"type":"image","data":{"url":"javascript:alert(1)"}}`, ""},
		{"image data ausgelassen", `{"type":"image","data":{"url":"data:image/svg+xml,<svg onload=alert(1)>"}}`, ""},
		{"image // ausgelassen", `{"type":"image","data":{"url":"//evil.example/a.jpg"}}`, ""},
		{"raw", `{"type":"raw","data":{"html":"<iframe src=\"https://maps.example\"></iframe>"}}`,
			`<div class="stx-raw"><iframe src="https://maps.example"></iframe></div>` + "\n"},
		{"faq", `{"type":"faq","data":{"items":[{"question":"Liefern Sie?","answer":"Ja, in <b>ganz</b> Österreich."},{"question":"","answer":"leer"}]}}`,
			`<section class="faq stx-faq"><details><summary>Liefern Sie?</summary><div>Ja, in <b>ganz</b> Österreich.</div></details></section>` + "\n"},
		{"answer", `{"type":"answer","data":{"question":"Was kostet ein Tisch?","answer":"Ab 890 €.","details":"Je nach <i>Holz</i>."}}`,
			`<section class="answer stx-answer"><h2 id="was-kostet-ein-tisch">Was kostet ein Tisch?</h2><p class="answer-short">Ab 890 €.</p><div class="answer-details"><p>Je nach <i>Holz</i>.</p></div></section>` + "\n"},
		{"cta", `{"type":"cta","data":{"text":"Jetzt anfragen","label":"Kontakt <>","url":"/kontakt"}}`,
			`<p class="cta stx-cta">Jetzt anfragen <a class="cta-button" href="/kontakt">Kontakt &lt;&gt;</a></p>` + "\n"},
		{"cta extern", `{"type":"cta","data":{"text":"","label":"Termin","url":"https://cal.example.at"}}`,
			`<p class="cta stx-cta"><a class="cta-button" href="https://cal.example.at" rel="noopener">Termin</a></p>` + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Render(doc(tc.block), FormatBlocks)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Errorf("\n got:  %q\n want: %q", got, tc.want)
			}
		})
	}
}

func TestRenderAnchorsAndFAQ(t *testing.T) {
	r, err := RenderPage(doc(
		`{"type":"header","data":{"text":"Preise","level":2}}`,
		`{"type":"header","data":{"text":"Preise","level":3}}`,
		`{"type":"header","data":{"text":"Preise-2","level":3}}`,
		`{"type":"header","data":{"text":"!!!","level":2}}`,
		`{"type":"faq","data":{"items":[{"question":"<b>Wann?</b>","answer":"Mo&ndash;Fr"}]}}`,
		`{"type":"answer","data":{"question":"Wo?","answer":"In <a href=\"/graz\">Graz</a>."}}`,
	), FormatBlocks)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<h2 class="stx-heading" id="preise">`, `<h3 class="stx-heading" id="preise-2">Preise</h3>`, `<h3 class="stx-heading" id="preise-2-2">Preise-2</h3>`, `<h2 class="stx-heading" id="abschnitt">`} {
		if !strings.Contains(string(r.HTML), want) {
			t.Errorf("fehlt %s in\n%s", want, r.HTML)
		}
	}
	want := []FAQItem{{"Wann?", "Mo–Fr"}, {"Wo?", "In Graz."}}
	if !reflect.DeepEqual(r.FAQ, want) {
		t.Errorf("FAQ = %#v", r.FAQ)
	}
}

func TestRenderHTMLMode(t *testing.T) {
	got, err := Render(`<section><script src="/a.js"></script></section>`, FormatHTML)
	if err != nil || string(got) != `<section><script src="/a.js"></script></section>` {
		t.Errorf("HTML-Modus muss ungefiltert sein: %q %v", got, err)
	}
	if _, err := Render(doc(`{"type":"embed","data":{}}`), FormatBlocks); err == nil {
		t.Error("unbekannter Typ beim Rendern")
	}
}
