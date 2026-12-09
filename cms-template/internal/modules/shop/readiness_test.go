package shop

import (
	"context"
	"encoding/json"
	"html/template"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Abnahme Session 5.1: Kasse gesperrt, solange Pflichtangaben fehlen (R-SYS-1),
// Hinweis im Shop-Admin (R-SYS-3).

// legalPages: alle Pflichtseiten veröffentlicht (Content ist hier nicht im Test).
// rev ist die aktuelle Fassung (0 = 1); Revision liefert zu jeder ID einen
// Text, der Art und Fassung nennt.
type legalPages struct {
	published bool
	rev       int64
}

func (legalPages) ID() string                      { return "content" }
func (legalPages) Requires() []string              { return nil }
func (legalPages) Migrations() fs.FS               { return nil }
func (legalPages) Mount(*http.ServeMux, core.Deps) {}
func (legalPages) AdminNav() []core.NavItem        { return nil }
func (l legalPages) LegalPage(_ context.Context, k core.LegalKind) (core.LegalText, bool, error) {
	t := core.LegalText{Kind: k, PageID: 1, Title: string(k), Path: "/" + string(k)}
	if l.published {
		t.RevisionID = max(l.rev, 1)
	}
	return t, true, nil
}
func (l legalPages) Revision(_ context.Context, id int64) (core.LegalText, bool, error) {
	return core.LegalText{RevisionID: id, Title: "Rechtstext", Body: template.HTML("<h2>Fassung " + strconv.FormatInt(id, 10) + "</h2><p>Text der Fassung " + strconv.FormatInt(id, 10) + " &amp; Gültigkeit</p>")}, true, nil
}
func (l legalPages) Current(ctx context.Context, k core.LegalKind) (core.LegalText, bool, error) {
	return l.LegalPage(ctx, k)
}
func (legalPages) AssignLegal(context.Context, core.LegalKind, int64) error { return nil }
func (legalPages) CreateLegal(context.Context, core.LegalKind, string, string, int64) (int64, error) {
	return 0, nil
}
func (legalPages) LegalLinks(context.Context) ([]core.LegalText, error)       { return nil, nil }
func (legalPages) LegalCandidates(context.Context) ([]core.PageOption, error) { return nil, nil }
func (legalPages) HasPage(context.Context, string) (bool, error)              { return false, nil }

func TestR_SYS_1_CheckoutLocked(t *testing.T) {
	db := newShopDB(t)
	ctx := context.Background()
	st := core.SettingsStore{DB: db}
	m := &module{}
	lp := &legalPages{}
	mods := []core.Module{lp, m}
	public, err := core.NewPublic(st, mods)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := core.NewAdmin(nil, st, mods)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	public.Mount(mux)
	m.Mount(mux, core.Deps{DB: db, Settings: st, Admin: admin, Site: public, Modules: mods})
	do := func(method, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		r = r.WithContext(core.WithUser(r.Context(), 1, core.RoleAdmin))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}

	// Nichts eingerichtet: gesperrt, neutrale Meldung im öffentlichen Layout.
	w := do("POST", "/shop/kasse")
	b := w.Body.String()
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(b, core.MsgCheckoutLocked) ||
		!strings.Contains(b, `href="/impressum"`) || !strings.Contains(b, `content="noindex"`) {
		t.Fatalf("gesperrt: %d\n%s", w.Code, b)
	}
	for _, leak := range []string{"Versandart", "Betreiberangaben", "Pflichtseite", "/admin"} {
		if strings.Contains(b, leak) {
			t.Errorf("Kundenseite verrät %q", leak)
		}
	}
	// Admin: Banner mit offenen Punkten und Rechtshinweis.
	b = do("GET", "/admin/shop/orders").Body.String()
	for _, want := range []string{core.LegalDisclaimer, "Die Kasse ist gesperrt", "keine aktive Versandart", "keine Zahlungsart", "Betreiberangaben: Name",
		"E-Mail-Versand einrichten", "Website-Adresse fehlt"} {
		if !strings.Contains(b, want) {
			t.Errorf("Shop-Admin ohne %q", want)
		}
	}

	// Alles bis auf eine Pflichtseite (Entwurf) → weiter gesperrt.
	op, _ := json.Marshal(core.Operator{Name: "Huber GmbH", LegalForm: "gmbh", Street: "Hauptplatz 1", Zip: "8010", City: "Graz",
		Country: "AT", Phone: "+43 316 1234", Email: "office@huber.example", RegisterNo: "FN 1a", RegisterCourt: "LG Graz",
		VATID: "ATU12345678", Chamber: "WKO", Authority: "Magistrat Graz", Purpose: "Handel", ADR: "no"})
	_ = st.Set(ctx, core.KeyLegalOperator, string(op))
	_ = st.Set(ctx, core.KeyStripeSecretKey, "sk_test_x")
	_ = st.Set(ctx, core.KeyStripeWebhookSecret, "whsec_x")
	if _, err := db.Exec(`INSERT INTO shop_shipping_methods (name, countries, price_cents) VALUES ('Post', 'AT', 590)`); err != nil {
		t.Fatal(err)
	}
	if w := do("POST", "/shop/kasse"); w.Code != http.StatusServiceUnavailable {
		t.Errorf("Pflichtseiten nur Entwurf: %d", w.Code)
	}
	lp.published = true
	// Ohne Mailversand keine Bestätigung (5.6) → weiter gesperrt.
	_ = st.Set(ctx, core.KeySiteURL, "https://huber.example")
	if w := do("POST", "/shop/kasse"); w.Code != http.StatusServiceUnavailable {
		t.Errorf("ohne Mailversand: %d", w.Code)
	}
	_ = st.Set(ctx, core.KeySMTPHost, "smtp.example")
	_ = st.Set(ctx, core.KeyMailFrom, "shop@huber.example")
	if w := do("POST", "/shop/kasse"); w.Code == http.StatusServiceUnavailable {
		t.Errorf("vollständig, aber gesperrt: %s", w.Body)
	}
	if b := do("GET", "/admin/shop/orders").Body.String(); strings.Contains(b, "Die Kasse ist gesperrt") || !strings.Contains(b, core.LegalDisclaimer) {
		t.Error("Banner trotz Bereitschaft oder ohne Rechtshinweis")
	}
	// Ohne Steuersatz für ein aktives Produkt wieder gesperrt.
	if _, err := db.Exec(`INSERT INTO shop_products (slug, title, status) VALUES ('p', 'P', 'active')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM shop_tax_rates WHERE country = 'AT' AND tax_class = 'standard'`); err != nil {
		t.Fatal(err)
	}
	if w := do("POST", "/shop/kasse"); w.Code != http.StatusServiceUnavailable {
		t.Errorf("ohne Steuersatz: %d", w.Code)
	}

	// „Vertrag widerrufen“ bleibt erreichbar, auch wenn die Kasse gesperrt ist.
	w = do("GET", core.PathWithdraw)
	if b := w.Body.String(); w.Code != 200 || !strings.Contains(b, ">"+TextWithdrawConfirm+"</button>") || !strings.Contains(b, "<h1>"+core.TextWithdraw+"</h1>") {
		t.Errorf("Widerrufsseite: %d\n%s", w.Code, b)
	}
}
