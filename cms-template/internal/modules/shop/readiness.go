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
	taxIssues, err := m.taxReadiness(ctx)
	if err != nil {
		return nil, err
	}
	out = append(out, taxIssues...)
	pay, err := m.paymentOptions(ctx)
	if err != nil {
		return nil, err
	}
	if len(pay) == 0 {
		out = append(out, core.ReadinessIssue{Text: "Shop: keine Zahlungsart eingerichtet (Stripe oder Vorkasse).", Link: pathShopSettings + "#stripe"})
	}
	// Ohne Mailversand keine Bestätigung auf dauerhaftem Datenträger (5.6, R-BEST-1).
	if ok, err := core.MailConfigured(ctx, m.d.Settings); err != nil {
		return nil, err
	} else if !ok {
		out = append(out, core.ReadinessIssue{Text: "Shop: E-Mail-Versand einrichten (für Bestellbestätigungen).", Link: core.PathSite + "#mail"})
	}
	if m.d.Settings != nil {
		if u, err := m.d.Settings.Get(ctx, core.KeySiteURL); err != nil {
			return nil, err
		} else if u == "" {
			out = append(out, core.ReadinessIssue{Text: "Shop: Website-Adresse fehlt (für Links in Bestellmails).", Link: core.PathSite})
		}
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
