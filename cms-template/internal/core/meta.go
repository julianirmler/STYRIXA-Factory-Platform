package core

import (
	"context"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Metadaten, Hooks und Weiterleitungen der öffentlichen Seiten (Session 4.2).
// Alles sind optionale Schnittstellen: Der Kern fragt per Typ-Assertion über
// die Module, keines kennt ein anderes beim Namen.

// PublicHead implementiert ein Modul, das etwas in den <head> jeder
// öffentlichen Seite schreibt ({{template "stx:head" .}}). Das Ergebnis muss
// aus html/template stammen (nie aus zusammengesetzten Strings). Ein Fehler
// lässt nur diesen Beitrag weg. v enthält schon Status und Metadaten.
type PublicHead interface {
	PublicHead(ctx context.Context, v PublicView) (template.HTML, error)
}

// PublicFoot: wie PublicHead, am Ende von <body> ({{template "stx:foot" .}}).
type PublicFoot interface {
	PublicFoot(ctx context.Context, v PublicView) (template.HTML, error)
}

// Meta sind die Metadaten einer veröffentlichten Seite.
type Meta struct {
	ID          int64 // Seiten-ID, stabil beim Umbenennen und Verschieben
	Title       string
	Description string // leer = keine
	NoIndex     bool
	CreatedAt   time.Time // schützt vor wiederverwendeten IDs (siehe PageRef)
	UpdatedAt   time.Time // letzte Änderung des veröffentlichten Inhalts
	HeadTitle   string    // ganzer <title>; leer = „Title – Websitetitel“
}

// PageMeta implementiert ein Modul mit öffentlichen Seiten (Content). path ist
// der kanonische Pfad mit führendem „/“. ok = false: keine veröffentlichte
// Seite unter genau diesem Pfad (auch Weiterleitungen nicht).
type PageMeta interface {
	PageMeta(ctx context.Context, path string) (m Meta, ok bool, err error)
}

// MetaOverrider ergänzt oder überschreibt die Werte von PageMeta (SEO-Modul).
type MetaOverrider interface {
	OverrideMeta(ctx context.Context, m Meta) (Meta, error)
}

// SitemapEntry ist eine veröffentlichte Seite für die Sitemap.
type SitemapEntry struct {
	PageID    int64
	Path      string // mit führendem „/“
	CreatedAt time.Time
	UpdatedAt time.Time
}

// SitemapSource liefert alle veröffentlichten Seiten eines Moduls.
type SitemapSource interface {
	SitemapEntries(ctx context.Context) ([]SitemapEntry, error)
}

// PageRef ist eine vorhandene Seite (auch Entwurf). SQLite vergibt die höchste
// ID nach dem Löschen neu: Daten anderer Module, die älter als CreatedAt sind,
// gehören zu einer gelöschten Seite.
type PageRef struct {
	ID        int64
	CreatedAt time.Time
}

// PageLister liefert alle vorhandenen Seiten – zum Prüfen von IDs und zum
// Aufräumen verwaister Zeilen in Modulen, die sich per ID auf Seiten beziehen.
type PageLister interface {
	PageRefs(ctx context.Context) ([]PageRef, error)
}

// RedirectSource liefert Weiterleitungen für Pfade, die keine Seite trifft –
// der Kern fragt nach den PageSources und vor dem 404. path hat einen
// führenden „/“. to ist ein eigener Pfad („/…“) oder eine https-Adresse.
type RedirectSource interface {
	Redirect(ctx context.Context, path string) (to string, ok bool, err error)
}

// QA ist eine Frage mit Antwort als reiner Text (ohne HTML), wie sie auf der
// Seite sichtbar ist (FAQ- und Antwort-Blöcke).
type QA struct {
	Question, Answer string
}

// PageData sind die strukturierten Inhalte einer veröffentlichten Seite für
// JSON-LD (Session 4.3). Meta wie bei PageMeta, ohne MetaOverrider.
type PageData struct {
	Meta
	Home bool // Startseite
	FAQ  []QA // in Reihenfolge der Seite
}

// StructuredData implementiert ein Modul mit öffentlichen Seiten (Content).
// path und ok wie bei PageMeta.
type StructuredData interface {
	StructuredData(ctx context.Context, path string) (d PageData, ok bool, err error)
}

// publicHooks definiert die Pflicht-Hooks der Theme-Spezifikation v1. Sie werden
// nach Layout und Seite geparst – ein Theme kann sie nicht ersetzen.
const publicHooks = `{{define "stx:head"}}<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{with .HeadTitle}}{{.}}{{else}}{{with .Title}}{{.}} – {{end}}{{with .SiteTitle}}{{.}}{{else}}STYRIXA{{end}}{{end}}</title>
{{with .Description}}<meta name="description" content="{{.}}">
{{end}}{{if .NoIndex}}<meta name="robots" content="noindex">
{{end}}{{with .Canonical}}<link rel="canonical" href="{{.}}">
{{end}}{{.HeadHTML}}{{end}}{{define "stx:foot"}}<nav class="stx-legal" aria-label="Pflichtangaben"><a href="` + PathImprint + `">` + TextImprint + `</a>
{{with .LegalHook.Withdraw}}<a class="stx-withdraw" href="{{.}}" style="display:inline-block;margin:.5rem 0 .5rem 1rem;padding:.5rem 1rem;border:2px solid currentColor;border-radius:.25rem;font-weight:700">` + TextWithdraw + `</a>
{{end}}{{with .LegalHook.Guarantee}}<a class="stx-guarantee" href="{{.}}">` + TextGuarantee + `</a>
{{end}}</nav>
{{.FootHTML}}{{end}}` + shopHooks

// shopHooks sind die Pflicht-Hooks der Shop-Templates (ab Session 5.3):
// {{template "stx:price" .}} für ein Produkt in catalog.html und product.html,
// {{template "stx:product" .Product}} in product.html, ab Session 5.5
// {{template "stx:cart" .Cart}} in cart.html (Liefergebiete und Zahlungsarten
// zu Beginn des Bestellvorgangs, R-BST-1, und der Weg zur Kasse). Die Texte
// (Preisangabe, Grundpreis, Tiefstpreis, Labels, Hinweise je Produkttyp)
// erzeugt das Shop-Modul; das Theme bestimmt nur, wo sie stehen.
const shopHooks = `{{define "stx:price"}}{{.StxPrice}}{{end}}{{define "stx:product"}}{{.StxProduct}}{{end}}{{define "stx:cart"}}{{.StxCart}}{{end}}`

// ShopHooks nennt je Shop-Template die Pflicht-Hooks (Theme-Prüfung).
var ShopHooks = map[string][]string{
	"shop/catalog.html": {"stx:price"},
	"shop/product.html": {"stx:price", "stx:product"},
	"shop/cart.html":    {"stx:cart"},
}

// applyMeta übernimmt die Metadaten der Seite v.Path in v.
func (p *Public) applyMeta(ctx context.Context, v *PublicView) error {
	for _, src := range p.metas {
		m, ok, err := src.PageMeta(ctx, v.Path)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		v.Page.Summary = m.Description // Answer-First-Kurztext, vor SEO-Überschreibung
		for _, o := range p.overriders {
			if m, err = o.OverrideMeta(ctx, m); err != nil {
				return err
			}
		}
		v.HeadTitle = m.HeadTitle
		v.NoIndex = v.NoIndex || m.NoIndex
		if m.Description != "" {
			v.Description = m.Description
		}
		return nil
	}
	return nil
}

// hooks sammelt die Beiträge aller Module. Fehler lassen einen Beitrag weg,
// die Seite selbst bleibt erreichbar.
func (p *Public) hooks(ctx context.Context, v *PublicView) {
	view := *v
	var head, foot strings.Builder
	for _, h := range p.heads {
		s, err := h.PublicHead(ctx, view)
		if err != nil {
			slog.Error("public: stx:head", "err", err)
			continue
		}
		head.WriteString(string(s))
	}
	for _, f := range p.foots {
		s, err := f.PublicFoot(ctx, view)
		if err != nil {
			slog.Error("public: stx:foot", "err", err)
			continue
		}
		foot.WriteString(string(s))
	}
	v.HeadHTML, v.FootHTML = template.HTML(head.String()), template.HTML(foot.String())
}

// serveRedirect fragt die RedirectSources. Erst hier, weil echte Seiten und
// die Weiterleitungen der PageSources (Slug-Änderungen) Vorrang haben.
func (p *Public) serveRedirect(w http.ResponseWriter, r *http.Request) bool {
	for _, src := range p.redirects {
		to, ok, err := src.Redirect(r.Context(), r.URL.Path)
		if err != nil {
			slog.Error("public: RedirectSource", "path", r.URL.Path, "err", err)
			p.Error(w, r, http.StatusInternalServerError)
			return true
		}
		if !ok {
			continue
		}
		own := strings.HasPrefix(to, "/") && !strings.HasPrefix(to, "//") && !strings.HasPrefix(to, `/\`)
		if !own && !strings.HasPrefix(to, "https://") {
			slog.Error("public: ungültiges Redirect-Ziel", "path", r.URL.Path)
			p.Error(w, r, http.StatusInternalServerError)
			return true
		}
		if own && r.URL.RawQuery != "" && !strings.ContainsAny(to, "?#") {
			to += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, to, http.StatusMovedPermanently)
		return true
	}
	return false
}

// SiteBase prüft site.url und liefert „https://host“ ohne Pfad und „/“ am Ende;
// "" = keine brauchbare Adresse hinterlegt.
func SiteBase(siteURL string) string {
	u, err := url.Parse(strings.TrimSpace(siteURL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// AbsoluteURL bildet die absolute Adresse eines Pfads; "" ohne gültige site.url.
func AbsoluteURL(siteURL, path string) string {
	base := SiteBase(siteURL)
	if base == "" || !strings.HasPrefix(path, "/") {
		return ""
	}
	return base + (&url.URL{Path: path}).EscapedPath()
}
