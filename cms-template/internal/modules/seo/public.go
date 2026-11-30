package seo

import (
	"encoding/xml"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

const (
	msgInternal   = "Interner Fehler – bitte später erneut versuchen."
	maxSitemap    = 50000 // Grenze des Sitemap-Protokolls je Datei
	sitemapPath   = "/sitemap.xml"
	robotsDefault = "User-agent: *\nDisallow: /admin/\n"
)

type urlset struct {
	XMLName xml.Name     `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 urlset"`
	URLs    []sitemapURL `xml:"url"`
}

type sitemapURL struct {
	Loc     string `xml:"loc"`
	LastMod string `xml:"lastmod,omitempty"`
}

// sitemap: alle veröffentlichten, indexierbaren Seiten – pro Anfrage aus der DB.
func (m *module) sitemap(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if m.st == nil || m.d.Settings == nil {
		http.NotFound(w, r)
		return
	}
	body, err := func() ([]byte, error) {
		site, err := m.d.Settings.Get(ctx, core.KeySiteURL)
		if err != nil || core.SiteBase(site) == "" {
			return nil, err // ohne site.url keine absoluten Adressen
		}
		hidden, err := m.st.metaTimes(ctx, true)
		if err != nil {
			return nil, err
		}
		var set urlset
		for _, mod := range m.d.Modules {
			src, ok := mod.(core.SitemapSource)
			if !ok {
				continue
			}
			entries, err := src.SitemapEntries(ctx)
			if err != nil {
				return nil, err
			}
			for _, e := range entries {
				if at, ok := hidden[e.PageID]; (ok && at >= e.CreatedAt.Unix()) || len(set.URLs) >= maxSitemap {
					continue
				}
				u := sitemapURL{Loc: core.AbsoluteURL(site, e.Path)}
				if !e.UpdatedAt.IsZero() {
					u.LastMod = e.UpdatedAt.UTC().Format(time.RFC3339)
				}
				set.URLs = append(set.URLs, u)
			}
		}
		out, err := xml.MarshalIndent(set, "", " ")
		if err != nil {
			return nil, err
		}
		return append([]byte(xml.Header), append(out, '\n')...), nil
	}()
	switch {
	case err != nil:
		slog.Error("seo: Sitemap", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
	case body == nil:
		http.Error(w, "Für diese Website ist keine Adresse hinterlegt.", http.StatusNotFound)
	default:
		core.ServeGenerated(w, r, "application/xml; charset=utf-8", body)
	}
}

func (m *module) robots(w http.ResponseWriter, r *http.Request) {
	if m.d.Settings == nil {
		http.NotFound(w, r)
		return
	}
	all, err := m.d.Settings.GetAll(r.Context())
	if err != nil {
		slog.Error("seo: robots.txt", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	core.ServeGenerated(w, r, "text/plain; charset=utf-8", []byte(robotsTxt(all[keyRobotsExtra], all[core.KeySiteURL])))
}

func robotsTxt(extra, site string) string {
	var b strings.Builder
	b.WriteString(robotsDefault)
	if extra != "" {
		b.WriteString(extra + "\n")
	}
	if u := core.AbsoluteURL(site, sitemapPath); u != "" {
		b.WriteString("\nSitemap: " + u + "\n")
	}
	return b.String()
}
