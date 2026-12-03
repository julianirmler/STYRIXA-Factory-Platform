package shop

import (
	"context"
	"html/template"
	"log/slog"
	"net/http"
	"slices"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Shop-Bereitschaftsprüfung (Session 5.1, R-SYS-1): Der Shop meldet seine
// eigenen offenen Punkte; Betreiberangaben und Pflichtseiten prüft der Kern.
// Solange etwas fehlt, ist die Kasse gesperrt.

var _ core.ShopReadiness = (*module)(nil)

const pathShopSettings = "/admin/shop/settings"

// ShopReadiness implementiert core.ShopReadiness.
func (m *module) ShopReadiness(ctx context.Context) ([]core.ReadinessIssue, error) {
	if m.d.DB == nil {
		return []core.ReadinessIssue{{Text: "Shop: keine Datenbank.", Link: pathShopSettings}}, nil
	}
	var out []core.ReadinessIssue
	var n int
	if err := m.d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM shop_shipping_methods WHERE active = 1`).Scan(&n); err != nil {
		return nil, err
	}
	if n == 0 {
		out = append(out, core.ReadinessIssue{Text: "Shop: keine aktive Versandart (Liefergebiete).", Link: pathShopSettings})
	}
	if err := m.d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM shop_tax_rates WHERE country = 'AT' AND tax_class = 'standard'
		AND valid_from <= date('now') AND (valid_to IS NULL OR valid_to >= date('now'))`).Scan(&n); err != nil {
		return nil, err
	}
	if n == 0 {
		out = append(out, core.ReadinessIssue{Text: "Shop: kein gültiger Normalsteuersatz für Österreich.", Link: pathShopSettings})
	}
	pay := false
	if m.d.Settings != nil {
		sk, err := m.d.Settings.Get(ctx, core.KeyStripeSecretKey)
		if err != nil {
			return nil, err
		}
		pay = sk != "" // Vorkasse folgt in Session 5.5
	}
	if !pay {
		out = append(out, core.ReadinessIssue{Text: "Shop: keine Zahlungsart eingerichtet.", Link: pathShopSettings})
	}
	return out, nil
}

// readyState ist die Bereitschaft für Admin-Banner.
type readyState struct {
	Issues []core.ReadinessIssue
	Error  bool
}

// readiness ruft die Prüfung des Kerns – mit diesem Modul, auch wenn
// Deps.Modules es nicht enthält (Tests): Der Shop prüft nie „ohne Shop“.
func (m *module) readiness(ctx context.Context) ([]core.ReadinessIssue, error) {
	d := m.d
	if !core.ShopActive(d.Modules) {
		d.Modules = append(slices.Clone(d.Modules), m)
	}
	_, issues, err := core.Readiness(ctx, d)
	return issues, err
}

func (m *module) readyState(ctx context.Context) *readyState {
	if m.d.Settings == nil {
		return nil
	}
	issues, err := m.readiness(ctx)
	if err != nil {
		slog.Error("shop: Bereitschaftsprüfung", "err", err)
		return &readyState{Error: true}
	}
	return &readyState{Issues: issues}
}

// checkoutLocked prüft die Bereitschaft; gesperrt → neutrale Kundenseite
// (503, keine internen Details) und true. Fehler der Prüfung sperren auch.
func (m *module) checkoutLocked(w http.ResponseWriter, r *http.Request) bool {
	issues, err := m.readiness(r.Context())
	if err != nil {
		slog.Error("shop: Bereitschaftsprüfung", "err", err)
	}
	if err == nil && len(issues) == 0 {
		return false
	}
	w.Header().Set("Retry-After", "3600")
	if m.d.Site == nil {
		http.Error(w, core.MsgCheckoutLocked, http.StatusServiceUnavailable)
		return true
	}
	m.d.Site.Page(w, r, http.StatusServiceUnavailable, core.PublicView{Title: "Kasse", NoIndex: true,
		Body: template.HTML("<p>" + template.HTMLEscapeString(core.MsgCheckoutLocked) + "</p>")})
	return true
}

func (m *module) checkout(w http.ResponseWriter, r *http.Request) {
	if m.checkoutLocked(w, r) {
		return
	}
	todo("Checkout")(w, r) // Session 5.5
}

// withdrawPage ist die vorläufige Seite hinter dem Link „Vertrag widerrufen“:
// Bis zur Online-Widerrufsfunktion (Session 5.7) nennt sie den Weg per E-Mail.
func (m *module) withdrawPage(w http.ResponseWriter, r *http.Request) {
	var op core.Operator
	if m.d.Settings != nil {
		var err error
		if op, err = core.LoadOperator(r.Context(), m.d.Settings); err != nil {
			slog.Error("shop: Betreiberangaben", "err", err)
		}
	}
	body := "<p>Sie können Ihren Vertrag innerhalb der Widerrufsfrist widerrufen. Bitte senden Sie uns dazu eine eindeutige Erklärung mit Ihrem Namen, der Bestellnummer und Ihrer E-Mail-Adresse"
	if op.Email != "" {
		e := template.HTMLEscapeString(op.Email)
		body += ` per E-Mail an <a href="mailto:` + e + `">` + e + `</a>`
	}
	body += ".</p>"
	if m.d.Site == nil {
		http.Error(w, core.TextWithdraw, http.StatusOK)
		return
	}
	m.d.Site.Page(w, r, http.StatusOK, core.PublicView{Title: core.TextWithdraw, Path: core.PathWithdraw, NoIndex: true,
		Body: template.HTML(body)})
}
