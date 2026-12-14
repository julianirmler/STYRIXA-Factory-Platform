package shop

import (
	"bytes"
	"context"
	"html/template"
	"strconv"
	"strings"
	"sync"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// JSON-LD Product/Offer (Session 5.3) für die Produktseite über stx:head
// (PublicHead). html/template kodiert die Map im <script>-Kontext als JSON und
// maskiert „</script>“ – kein zusammengesetzter String.

var jsonLDTag = sync.OnceValue(func() *template.Template {
	return template.Must(template.New("ld").Parse(`<script type="application/ld+json">{{.}}</script>` + "\n"))
})

// decimal formatiert Cent als „12.90“ (schema.org verlangt Punkt, ohne Tausender).
func decimal(c Cents) string {
	neg := c < 0
	if neg {
		c = -c
	}
	s := strconv.FormatInt(int64(c)/100, 10) + "." + pad2(int64(c)%100)
	if neg {
		s = "-" + s
	}
	return s
}

func (e reqEnv) abs(p string) string {
	if u := core.AbsoluteURL(e.siteURL, p); u != "" {
		return u
	}
	return p
}

func (e reqEnv) productJSONLD(p ProductView) (template.HTML, error) {
	url := e.abs(p.URL)
	ld := map[string]any{"@context": "https://schema.org", "@type": "Product", "name": p.Title, "url": url}
	if p.Summary != "" {
		ld["description"] = p.Summary
	}
	if p.Brand != "" {
		ld["brand"] = map[string]any{"@type": "Brand", "name": p.Brand}
	}
	var imgs []string
	for _, img := range p.Images {
		if strings.HasPrefix(img.URL, "/") {
			imgs = append(imgs, e.abs(img.URL))
		}
	}
	if len(imgs) > 0 {
		ld["image"] = imgs
	}
	var offers []map[string]any
	for _, v := range p.Variants {
		avail := "https://schema.org/InStock"
		if !v.Available {
			avail = "https://schema.org/OutOfStock"
		}
		o := map[string]any{"@type": "Offer", "price": decimal(v.Price), "priceCurrency": "EUR",
			"availability": avail, "url": url, "sku": v.SKU}
		if p.Type == TypePhysical {
			o["itemCondition"] = "https://schema.org/NewCondition"
		}
		if v.GTIN != "" {
			o["gtin"] = v.GTIN
		}
		if len(p.Variants) > 1 {
			o["name"] = v.Name
		}
		offers = append(offers, o)
	}
	switch len(offers) {
	case 0:
	case 1:
		ld["offers"] = offers[0]
		if g := p.Variants[0].GTIN; g != "" {
			ld["gtin"] = g
		}
		ld["sku"] = p.Variants[0].SKU
	default:
		ld["offers"] = offers
	}
	var b bytes.Buffer
	err := jsonLDTag().Execute(&b, ld)
	return template.HTML(b.String()), err
}

// shopCSS bindet das Stylesheet der Preis- und Hinweisblöcke ein.
const shopCSS template.HTML = `<link rel="stylesheet" href="/shop/static/public.css">` + "\n"

// PublicHead implementiert core.PublicHead: auf Shop-Seiten das Stylesheet,
// auf der Produktseite zusätzlich JSON-LD.
func (m *module) PublicHead(_ context.Context, v core.PublicView) (template.HTML, error) {
	if pv, ok := v.Product.(ProductView); ok {
		return shopCSS + pv.jsonLD, nil
	}
	if v.Products != nil || v.Cart != nil || strings.HasPrefix(v.Path, pathCheckout) || strings.HasPrefix(v.Path, pathThanks) || v.Path == core.PathWithdraw || strings.HasPrefix(v.Path, pathAccountOrders) {
		return shopCSS, nil
	}
	return "", nil
}
