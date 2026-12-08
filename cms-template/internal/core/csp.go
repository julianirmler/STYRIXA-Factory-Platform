package core

import (
	"context"
	"log/slog"
	"regexp"
	"strings"
)

// Content-Security-Policy der öffentlichen Seiten (Session 4.7, entschieden
// 02.12.2026: für alle Seiten, unabhängig von Google Analytics).
//
// Skripte nur vom eigenen Server – Inline-Skripte (auch in Raw-Blöcken) laufen
// nicht; der Editor weist beim Speichern darauf hin. Styles dürfen inline sein
// (Kern-Layout, Design-Tokens, style-Attribute in Themes). Bilder und
// eingebettete Inhalte per https wie in der Vorschau, damit bestehende
// Raw-Blöcke (Einbettungen) weiter funktionieren. JSON-LD ist ein Datenblock
// und von script-src nicht betroffen.

// PublicCSP implementiert ein Modul, das auf öffentlichen Seiten zusätzliche
// Quellen braucht (SEO: Google Analytics nach Einwilligung). Nur nennen, was
// gerade wirklich gebraucht wird – ohne aktive Funktion leere Quellen.
type PublicCSP interface {
	PublicCSP(ctx context.Context) (CSPSources, error)
}

// CSPSources sind zusätzliche Quellen je Direktive, jeweils „https://host“
// oder „https://*.host“ (andere Werte verwirft der Kern).
type CSPSources struct {
	Script  []string
	Connect []string
	Img     []string
	Form    []string // Ziele von Formularen und deren Weiterleitungen (z. B. Stripe Checkout, 5.5)
}

var cspSourceRE = regexp.MustCompile(`^https://(\*\.)?[a-z0-9-]+(\.[a-z0-9-]+)+$`)

// PublicCSPHeader baut die öffentliche CSP aus der Grundregel und extra.
func PublicCSPHeader(extra CSPSources) string {
	src := func(base string, add []string) string {
		for _, s := range add {
			if cspSourceRE.MatchString(s) {
				base += " " + s
			} else {
				slog.Error("public: ungültige CSP-Quelle verworfen", "source", s)
			}
		}
		return base
	}
	return strings.Join([]string{
		"default-src 'self'",
		src("script-src 'self'", extra.Script),
		"style-src 'self' 'unsafe-inline'",
		src("img-src 'self' https: data:", extra.Img),
		src("connect-src 'self'", extra.Connect),
		"frame-src https:",
		"base-uri 'none'",
		"object-src 'none'",
		src("form-action 'self'", extra.Form),
		"frame-ancestors 'self'",
	}, "; ")
}

// publicCSPDefault gilt für alles außerhalb von /admin, bis ein Handler eine
// eigene (strengere oder um Module erweiterte) CSP setzt.
var publicCSPDefault = PublicCSPHeader(CSPSources{})

// csp sammelt die Quellen aller Module. Ein Fehler lässt die Quellen des
// Moduls weg – die Seite wird strenger, nie offener.
func (p *Public) csp(ctx context.Context) string {
	var all CSPSources
	for _, c := range p.csps {
		s, err := c.PublicCSP(ctx)
		if err != nil {
			slog.Error("public: CSP-Quellen", "err", err)
			continue
		}
		all.Script = append(all.Script, s.Script...)
		all.Connect = append(all.Connect, s.Connect...)
		all.Img = append(all.Img, s.Img...)
		all.Form = append(all.Form, s.Form...)
	}
	return PublicCSPHeader(all)
}
