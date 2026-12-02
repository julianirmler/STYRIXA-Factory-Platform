package content

import (
	"strings"
	"testing"
)

func TestBlockedScripts(t *testing.T) {
	for _, tc := range []struct {
		html    string
		blocked bool
	}{
		{`<p>Hallo</p>`, false},
		{`<iframe src="https://www.youtube-nocookie.com/embed/x"></iframe>`, false},
		{`<p style="color:red">rot</p>`, false},
		{`<script type="application/ld+json">{"@type":"Thing"}</script>`, false},
		{`<script type='application/json'>{}</script>`, false},
		{`<script src="/eigene.js"></script>`, false},
		{`<p>Das Wort onload= im Text</p>`, false},
		{`<script>alert(1)</script>`, true},
		{`<SCRIPT>alert(1)</SCRIPT>`, true},
		{`<script src="https://example.com/widget.js"></script>`, true},
		{`<script src="//example.com/widget.js"></script>`, true},
		{`<script type="module">x()</script>`, true},
		{`<img src="/a.jpg" onerror="x()">`, true},
		{`<button ONCLICK = "x()">`, true},
		{`<a href="javascript:x()">x</a>`, true},
		{`<a href=' JavaScript:x()'>x</a>`, true},
	} {
		if got := blockedScripts(tc.html); got != tc.blocked {
			t.Errorf("blockedScripts(%q) = %v", tc.html, got)
		}
	}
}

func TestScriptNotice(t *testing.T) {
	blocks := func(raw string) string {
		return `{"blocks":[{"type":"paragraph","data":{"text":"<script>nur Text</script>"}},{"type":"raw","data":{"html":` + raw + `}}]}`
	}
	if n := scriptNotice(blocks(`"<p>ok</p>"`), FormatBlocks); n != "" {
		t.Errorf("ohne Skript: %q", n)
	}
	if n := scriptNotice(blocks(`"<script>x()</script>"`), FormatBlocks); !strings.Contains(n, "Skripte") {
		t.Errorf("Raw-Block mit Skript: %q", n)
	}
	if n := scriptNotice(`<div onclick="x()"></div>`, FormatHTML); n == "" {
		t.Error("HTML-Modus mit on…-Attribut ohne Hinweis")
	}
	if n := joinNotices("A.", "", "B."); n != "A. B." {
		t.Errorf("joinNotices = %q", n)
	}
}
