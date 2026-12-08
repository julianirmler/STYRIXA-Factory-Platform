package shop

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// placeOrder legt über die echte Kasse eine Vorkasse-Bestellung an.
func (e *coEnv) placeOrder(variant int64, qty string, consents ...string) string {
	e.t.Helper()
	s := e.shopper()
	s.add(variant, qty)
	if w := s.order(s.review(input(nil)), consents...); w.Code != http.StatusSeeOther {
		e.t.Fatalf("Bestellung: %d %s", w.Code, w.Body)
	}
	return e.one(`SELECT number FROM shop_orders ORDER BY id DESC LIMIT 1`)
}

func TestOrdersAdmin(t *testing.T) {
	e := newCheckoutEnv(t)
	a := e.placeOrder(e.wine, "4", consentTerms, consentAge)
	b := e.placeOrder(e.wine, "3", consentTerms, consentAge)
	admin := newTaxEnv(t, e.db)

	// Liste: beide offen, Suche nach Nummer
	w := admin.do("GET", "/admin/shop/orders?status=pending", nil)
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, a) || !strings.Contains(body, b) || !strings.Contains(body, core.LegalDisclaimer) {
		t.Fatalf("Liste: %d\n%s", w.Code, body)
	}
	if body = admin.do("GET", "/admin/shop/orders?q="+url.QueryEscape(a), nil).Body.String(); !strings.Contains(body, a) || strings.Contains(body, b) {
		t.Errorf("Suche nach %s:\n%s", a, body)
	}
	if body = admin.do("GET", "/admin/shop/orders?q=%25", nil).Body.String(); strings.Contains(body, a) {
		t.Error("„%“ in der Suche wirkt als Platzhalter")
	}

	// Detail: Snapshots sichtbar, Aktionen angeboten
	body = admin.do("GET", "/admin/shop/orders/"+a, nil).Body.String()
	for _, want := range []string{"Zahlung eingegangen", "Stornieren", "Altersbeschränkt (ab 18", fmt.Sprintf(textAgeConfirm, 18), "AGB: Fassung", "Wien", "Österreich"} {
		if !strings.Contains(body, want) {
			t.Errorf("Detail ohne %q", want)
		}
	}
	if w := admin.do("GET", "/admin/shop/orders/STX-1999-000001", nil); w.Code != http.StatusNotFound {
		t.Errorf("unbekannte Bestellung: %d", w.Code)
	}

	// Zahlung eingegangen: bezahlt, paid_at, Lager sinkt
	if w := admin.do("POST", "/admin/shop/orders/"+a+"/paid", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("bezahlt: %d %s", w.Code, w.Body)
	}
	if e.one(`SELECT status || payment_status || (paid_at IS NOT NULL) FROM shop_orders WHERE number = ?`, a) != "paidpaid1" ||
		e.one(`SELECT stock FROM shop_variants WHERE id = ?`, e.wine) != "1" {
		t.Error("Zahlungseingang nicht verbucht")
	}
	// zweimal → Konflikt, kein zweiter Lagerabgang; Stornieren geht nicht mehr
	if w := admin.do("POST", "/admin/shop/orders/"+a+"/paid", url.Values{}); w.Code != http.StatusConflict {
		t.Errorf("doppelt bezahlt: %d", w.Code)
	}
	if w := admin.do("POST", "/admin/shop/orders/"+a+"/cancel", url.Values{}); w.Code != http.StatusConflict {
		t.Errorf("bezahlte Bestellung storniert: %d", w.Code)
	}
	if e.one(`SELECT stock FROM shop_variants WHERE id = ?`, e.wine) != "1" {
		t.Error("Lager doppelt reduziert")
	}

	// Stornieren mit Grund, Lager bleibt
	if w := admin.do("POST", "/admin/shop/orders/"+b+"/cancel", url.Values{"reason": {"Kunde meldet sich nicht"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("storno: %d %s", w.Code, w.Body)
	}
	if e.one(`SELECT status FROM shop_orders WHERE number = ?`, b) != "cancelled" ||
		!strings.Contains(e.one(`SELECT group_concat(data) FROM shop_order_events WHERE order_id = (SELECT id FROM shop_orders WHERE number = ?)`, b), "Kunde meldet sich nicht") {
		t.Error("Storno nicht verbucht")
	}
	if w := admin.do("POST", "/admin/shop/orders/"+b+"/paid", url.Values{}); w.Code != http.StatusConflict {
		t.Errorf("stornierte Bestellung bezahlt: %d", w.Code)
	}
}

func TestOrderTasks(t *testing.T) {
	e := newCheckoutEnv(t)
	m := &module{d: core.Deps{DB: e.db}}
	ctx := context.Background()
	now := time.Now()
	tasks := func(at time.Time) string {
		ts, err := m.orderTasks(ctx, at)
		if err != nil {
			t.Fatal(err)
		}
		var s []string
		for _, x := range ts {
			s = append(s, x.Title+": "+x.Text)
		}
		return strings.Join(s, "\n")
	}
	if got := tasks(now); got != "" {
		t.Fatalf("ohne Bestellungen: %q", got)
	}
	a := e.placeOrder(e.wine, "4", consentTerms, consentAge)
	e.placeOrder(e.wine, "3", consentTerms, consentAge)
	for _, tc := range []struct {
		name  string
		at    time.Time
		setup string
		want  []string
		not   []string
	}{
		{"frisch", now, "", nil, []string{"Vorkasse", "Überverkauf"}},
		{"nach 15 Tagen", now.Add(15 * 24 * time.Hour), "", []string{"Vorkasse offen seit über 14 Tagen: 2 Bestellungen warten"}, []string{"Überverkauf"}},
		{"Überverkauf", now, `UPDATE shop_orders SET status = 'paid', payment_status = 'paid', oversold = 1 WHERE number = '` + a + `'`,
			[]string{"Überverkauf prüfen: 1 bezahlte Bestellung braucht"}, []string{"Vorkasse"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.setup != "" {
				e.exec(tc.setup)
			}
			got := tasks(tc.at)
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("fehlt %q in\n%s", w, got)
				}
			}
			for _, n := range tc.not {
				if strings.Contains(got, n) {
					t.Errorf("unerwartet %q in\n%s", n, got)
				}
			}
		})
	}
}
