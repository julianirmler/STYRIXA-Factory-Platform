package shop

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Abnahme Session 5.10: jede R-…-ID aus docs/shop/RECHTSRAHMEN-AT.md ist einem
// Test zugeordnet oder begründet als Betreiberpflicht markiert.

// ---------- R-INF-2: Gesamtpreis inkl. Steuern und aller Nebenkosten ----------

func TestR_INF_2_TotalPriceAllCosts(t *testing.T) {
	e := newCheckoutEnv(t)
	s := e.shopper()
	s.add(e.wine, "2") // 29,80
	// Versandkosten stehen schon im Warenkorb, vor der Kasse.
	cart := s.do("GET", pathCart, nil).Body.String()
	for _, want := range []string{"€ 29,80", "Post: € 5,90", textNoPaymentFees} {
		if !strings.Contains(cart, want) {
			t.Errorf("Warenkorb ohne %q", want)
		}
	}
	// Gesamtpreis = Waren + Versand, USt enthalten, keine weiteren Kosten.
	m := summaryButtonRE.FindStringSubmatch(s.review(input(nil)))
	if m == nil {
		t.Fatal("keine Zusammenfassung")
	}
	sum := m[0]
	for _, want := range []string{"€ 29,80", "Versand (Post)", "€ 5,90", "€ 35,70", "Im Gesamtbetrag enthalten:", "20 % USt."} {
		if !strings.Contains(sum, want) {
			t.Errorf("Zusammenfassung ohne %q", want)
		}
	}
	for _, bad := range []string{"Gebühr", "Aufschlag", "Bearbeitung"} {
		if strings.Contains(sum, bad) {
			t.Errorf("Zusammenfassung mit Nebenkosten %q", bad)
		}
	}
}

// ---------- R-INF-3: Liefer- und Zahlungsbedingungen, Lieferfrist ----------

// shippingMissing: alle Pflichtseiten veröffentlicht außer „Versand & Zahlung“.
type shippingMissing struct{ legalPages }

func (shippingMissing) LegalPage(ctx context.Context, k core.LegalKind) (core.LegalText, bool, error) {
	t, ok, err := legalPages{published: k != core.LegalShipping}.LegalPage(ctx, k)
	return t, ok, err
}

func TestR_INF_3_TermsAndDeliveryTime(t *testing.T) {
	// Ohne veröffentlichte Seite „Versand & Zahlung“ bleibt die Kasse gesperrt.
	gaps, err := core.LegalGaps(context.Background(), shippingMissing{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(gaps) != 1 || !strings.Contains(gaps[0].Text, "Versand & Zahlung") {
		t.Errorf("Bereitschaft ohne Versand & Zahlung: %v", gaps)
	}

	e := newCheckoutEnv(t)
	s := e.shopper()
	// Lieferfrist auf der Produktseite und in der Zusammenfassung vor dem Button.
	if b := s.do("GET", "/shop/wein", nil).Body.String(); !strings.Contains(b, "Lieferzeit: 3 Tage") ||
		!strings.Contains(b, `href="/versand-zahlung"`) {
		t.Error("Produktseite ohne Lieferzeit oder Link auf „Versand & Zahlung“")
	}
	s.add(e.wine, "1")
	if m := summaryButtonRE.FindStringSubmatch(s.review(input(nil))); m == nil || !strings.Contains(m[0], "Lieferzeit: 3 Tage") {
		t.Error("Zusammenfassung ohne Lieferzeit")
	}
}

// ---------- Zuordnung Katalog ↔ Tests ----------

var (
	catalogueRowRE = regexp.MustCompile(`(?m)^\| (R-[A-Z]+-\d+) \|(.*)\|\s*$`)
	testFuncRE     = regexp.MustCompile(`(?m)^func (Test\w+)\(t \*testing\.T\)`)
	rTestRE        = regexp.MustCompile(`^TestR_([A-Z]+)_(\d+)(_|$)`)
	namedTestRE    = regexp.MustCompile("`(Test\\w+)`")
	seeRE          = regexp.MustCompile(`siehe (R-[A-Z]+-\d+)`)
)

// TestComplianceCatalogue prüft: (1) jede ID hat einen Test TestR_<BEREICH>_<NR>_…
// und ist mit ✅ markiert, oder sie ist ohne Software-Anteil begründet als
// **Betreiberpflicht** markiert bzw. verweist mit „siehe R-…“ auf abgedeckte
// IDs; (2) jeder im Katalog genannte Test existiert; (3) jeder TestR_-Test
// gehört zu einer ID des Katalogs; (4) jeder TestR_-Test einer ID steht in
// ihrer Zeile.
func TestComplianceCatalogue(t *testing.T) {
	root := filepath.Join("..", "..", "..") // cms-template
	raw, err := os.ReadFile(filepath.Join(root, "..", "docs", "shop", "RECHTSRAHMEN-AT.md"))
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string]bool{}
	byID := map[string][]string{}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, "_test.go") {
			return err
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range testFuncRE.FindAllStringSubmatch(string(src), -1) {
			tests[m[1]] = true
			if r := rTestRE.FindStringSubmatch(m[1]); r != nil {
				id := "R-" + r[1] + "-" + r[2]
				byID[id] = append(byID[id], m[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	rows := map[string]string{}
	var order []string
	for _, m := range catalogueRowRE.FindAllStringSubmatch(string(raw), -1) {
		if _, dup := rows[m[1]]; dup {
			t.Errorf("%s doppelt im Katalog", m[1])
		}
		rows[m[1]] = m[2]
		order = append(order, m[1])
	}
	if len(rows) < 50 {
		t.Fatalf("nur %d IDs im Katalog gefunden – Tabellenformat geändert?", len(rows))
	}

	covered := func(id string) bool { return len(byID[id]) > 0 }
	for _, id := range order {
		row := rows[id]
		for _, m := range namedTestRE.FindAllStringSubmatch(row, -1) {
			if !tests[m[1]] {
				t.Errorf("%s nennt %s – Test existiert nicht", id, m[1])
			}
		}
		if covered(id) {
			if !strings.Contains(row, "✅") {
				t.Errorf("%s hat Tests, aber kein ✅ im Katalog", id)
			}
			for _, name := range byID[id] {
				if !strings.Contains(row, "`"+name+"`") {
					t.Errorf("%s: Test %s fehlt in der Katalogzeile", id, name)
				}
			}
			continue
		}
		if see := seeRE.FindAllStringSubmatch(row, -1); len(see) > 0 {
			for _, s := range see {
				if !covered(s[1]) {
					t.Errorf("%s verweist auf %s ohne Test", id, s[1])
				}
			}
			continue
		}
		if !strings.Contains(row, "**Betreiberpflicht") {
			t.Errorf("%s: kein Test und nicht als Betreiberpflicht markiert", id)
		}
	}
	var unknown []string
	for id := range byID {
		if _, ok := rows[id]; !ok {
			unknown = append(unknown, id)
		}
	}
	sort.Strings(unknown)
	for _, id := range unknown {
		t.Errorf("Tests %v zu %s, aber die ID steht nicht im Katalog", byID[id], id)
	}
}
