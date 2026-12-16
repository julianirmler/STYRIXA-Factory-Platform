// Package shop ist Modul 08 (mod_shop): Produkte, Varianten, Lager, Bestellungen,
// DACH-Steuern, Versand, Gutscheine, Rechnungen, Product-JSON-LD.
// Es wird nur über cmd/styrixa/mod_shop.go (//go:build mod_shop) importiert.
package shop

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Admin-Templates nur im Shop-Paket: ohne mod_shop nicht im Binary (ADR-002).
//
//go:embed templates/*.html
var templates embed.FS

// Hilfe-Artikel für den Lotsen (Session L.1).
//
//go:embed help/*.html
var help embed.FS

type module struct {
	d     core.Deps
	store PaymentStore
	cat   *catalogStore // Produkte und Kategorien (5.2); nil ohne DB

	stripeBase string // nur Tests: Adresse eines Stripe-Doubles
}

// Admin-Skripte und -Styles (Produktbilder, Datei-Upload) – nur mit mod_shop im Binary.
//
//go:embed static/*
var static embed.FS

func (*module) ID() string         { return "shop" }
func (*module) Requires() []string { return []string{"media"} }
func (*module) Migrations() fs.FS {
	sub, _ := fs.Sub(migrations, "migrations")
	return sub
}

func (*module) Help() fs.FS {
	sub, _ := fs.Sub(help, "help")
	return sub
}

func (*module) HelpCategory() string { return "Shop" }

func (*module) Templates() fs.FS {
	sub, _ := fs.Sub(templates, "templates")
	return sub
}

func (*module) Assets() fs.FS {
	sub, _ := fs.Sub(static, "static")
	return sub
}

func (*module) AdminNav() []core.NavItem {
	return []core.NavItem{
		{Label: "Shop · Bestellungen", Path: "/admin/shop/orders", Icon: "shopping-cart", Order: 40},
		{Label: "Shop · Widerrufe", Path: pathWithdrawals, Icon: "alert", Order: 40},
		{Label: "Shop · Produkte", Path: pathProducts, Icon: "package", Role: core.RoleEditor, Order: 41},
		{Label: "Shop · Kategorien", Path: pathCategories, Icon: "folder", Role: core.RoleEditor, Order: 41},
		{Label: "Shop · Steuern", Path: pathTaxes, Icon: "globe", Order: 42},
		{Label: "Shop · Gutscheine", Path: "/admin/shop/coupons", Icon: "ticket", Order: 42},
		{Label: "Shop · Einstellungen", Path: "/admin/shop/settings", Icon: "settings", Order: 43},
	}
}

func (m *module) Mount(mux *http.ServeMux, d core.Deps) {
	m.d = d
	if d.DB != nil {
		m.store = SQLPaymentStore{DB: d.DB}
		m.cat = &catalogStore{db: d.DB}
	}
	// Admin (Auth-Middleware des Kerns umschließt /admin/*)
	m.mountOrders(mux)
	m.mountWithdrawals(mux) // Posteingang „Widerrufe“ (5.7)
	m.mountInvoices(mux)    // Versand, Belege, Erstattungen (5.8)
	m.mountCatalog(mux)
	m.mountTaxes(mux) // Steuern, OSS, Export (5.4)
	mux.HandleFunc("GET /admin/shop/coupons", m.adminTodo("Gutscheine"))
	m.mountSettings(mux) // Versandarten, Stripe, Vorkasse (5.5)

	// Öffentlich
	m.mountStorefront(mux) // Katalog, Kategorien, Produkte, Gewährleistung, Garantielabel (5.3)
	m.mountCheckout(mux)   // Warenkorb, Kasse, Danke-Seite (5.5); Kasse gesperrt, solange die Bereitschaftsprüfung nicht grün ist
	m.mountWithdraw(mux)   // Online-Widerruf „Vertrag widerrufen“ (5.7)
	mux.HandleFunc("POST /shop/webhook/{provider}", m.webhook)
	m.mountDownloads(mux) // Downloads per signiertem Link (5.6)
	m.mountAccount(mux)   // Kundenkonto: Bestellungen, Belege, Downloads (5.9, nur mit Kundenkonten)
}

func (m *module) webhook(w http.ResponseWriter, r *http.Request) {
	p, ok := m.provider(r.Context(), r.PathValue("provider"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	u, err := p.Webhook(r)
	switch {
	case errors.Is(err, ErrNoWebhook):
		http.NotFound(w, r)
		return
	case err != nil:
		// Ungültige Signatur o. Ä.: keine Details nach außen
		log.Printf("shop: webhook %s abgelehnt: %v", p.ID(), err)
		http.Error(w, "invalid webhook", http.StatusBadRequest)
		return
	}
	if m.store == nil {
		http.Error(w, "not ready", http.StatusServiceUnavailable) // Anbieter wiederholt später
		return
	}
	out, err := m.store.ApplyPayment(r.Context(), *u)
	switch {
	case errors.Is(err, ErrOrderNotFound):
		// z. B. Ereignis eines anderen Systems auf demselben Stripe-Konto – quittieren, nicht wiederholen lassen
		log.Printf("shop: webhook %s %s: Bestellung %q unbekannt", p.ID(), u.EventType, u.OrderNumber)
	case err != nil:
		log.Printf("shop: webhook %s %s: %v", p.ID(), u.EventType, err)
		http.Error(w, "retry", http.StatusInternalServerError) // Anbieter wiederholt
		return
	case out == OutcomeFlagged:
		log.Printf("shop: webhook %s %s für %s zur Prüfung markiert", p.ID(), u.EventType, u.OrderNumber)
	case out == OutcomeApplied:
		// Bestätigung bzw. Rechnung (Downloads/Dienstleistungen) nach der Antwort.
		m.kickMail(r) // Bestätigung nach Zahlungseingang – nach der Antwort
	}
	w.WriteHeader(http.StatusOK)
}

// provider liefert den Zahlungsanbieter id. Stripe wird pro Anfrage aus den
// Settings (core_settings) konfiguriert – kein Zustand im Prozess, im CGI- wie
// im Server-Modus gilt sofort der gespeicherte Schlüssel. Die früheren
// Umgebungsvariablen STYRIXA_STRIPE_* gibt es nicht mehr.
func (m *module) provider(ctx context.Context, id string) (PaymentProvider, bool) {
	if id == "stripe" && m.d.Settings != nil {
		if st, err := stripeFromSettings(ctx, m.d.Settings); err != nil {
			log.Printf("shop: Stripe nicht aktiviert: %v", err) // nie den Schlüssel selbst
		} else if st != nil {
			if m.stripeBase != "" {
				st.cfg.BaseURL = m.stripeBase
			}
			return st, true
		}
	}
	p, ok := providers[id]
	return p, ok
}

// stripeFromSettings baut den Stripe-Anbieter aus den Settings; nil, wenn kein
// Schlüssel hinterlegt ist.
func stripeFromSettings(ctx context.Context, s core.Settings) (*Stripe, error) {
	sk, err := s.Get(ctx, core.KeyStripeSecretKey)
	if err != nil {
		return nil, err
	}
	wh, err := s.Get(ctx, core.KeyStripeWebhookSecret)
	if err != nil {
		return nil, err
	}
	if sk == "" && wh == "" {
		return nil, nil
	}
	ver, err := s.Get(ctx, core.KeyStripeAPIVersion)
	if err != nil {
		return nil, err
	}
	return NewStripe(StripeConfig{SecretKey: sk, WebhookSecret: wh, APIVersion: ver})
}

// adminTodo rendert eine Platzhalterseite im Admin-Layout (Shop-Funktionen
// folgen in Phase 5).
func (m *module) adminTodo(what string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if m.d.Admin == nil {
			todo(what)(w, r)
			return
		}
		m.d.Admin.Render(w, r, http.StatusOK, core.AdminPage{
			Title: "Shop · " + what, Template: "shop/placeholder.html", Data: struct {
				What, Disclaimer string
				Ready            *readyState
			}{what, core.LegalDisclaimer, m.readyState(r.Context())}})
	}
}

func todo(what string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotImplemented)
		_ = json.NewEncoder(w).Encode(map[string]string{"todo": what})
	}
}

func init() { core.Register(&module{}) }
