package core

import "html/template"

// Icons der Admin-Navigation (Session D.1): Pfade im Stil von lucide, 24×24,
// Strich statt Füllung. Inline-SVG ist keine Skript- oder Style-Quelle, die
// Admin-CSP bleibt also unverändert. NavItem.Icon wählt den Namen; unbekannte
// Namen bekommen das neutrale „dot“.
var adminIcons = map[string]string{
	"layout-dashboard": "M3 3h7v9H3zM14 3h7v5h-7zM14 12h7v9h-7zM3 16h7v5H3z",
	"file-text":        "M6 2h9l5 5v15H6zM14 2v6h6M9 13h6M9 17h6",
	"image":            "M3 5h18v14H3zM3 16l5-5 4 4 3-3 6 6",
	"search":           "M11 4a7 7 0 1 0 0 14a7 7 0 0 0 0-14zM21 21l-5-5",
	"palette":          "M12 3a9 9 0 1 0 0 18c1 0 1.5-.8 1.5-1.5 0-1-1-1.3-1-2.3 0-.8.7-1.2 1.5-1.2H17a4 4 0 0 0 4-4c0-5-4-9-9-9z",
	"layout-template":  "M4 7l8-4 8 4-8 4zM4 12l8 4 8-4M4 17l8 4 8-4",
	"shopping-cart":    "M3 4h2l2 12h11l2-8H6M9 20h.01M17 20h.01",
	"package":          "M3 7l9-4 9 4v10l-9 4-9-4zM3 7l9 4 9-4M12 11v10",
	"ticket":           "M3 8a2 2 0 0 0 0 4v4h18v-4a2 2 0 0 1 0-4V4H3zM13 4v16",
	"settings":         "M12 9a3 3 0 1 0 0 6a3 3 0 0 0 0-6zM4 12h2M18 12h2M12 4v2M12 18v2M6.3 6.3l1.4 1.4M16.3 16.3l1.4 1.4M6.3 17.7l1.4-1.4M16.3 7.7l1.4-1.4",
	"users":            "M16 19v-1a4 4 0 0 0-8 0v1M12 11a3 3 0 1 0 0-6a3 3 0 0 0 0 6z",
	"shield":           "M12 3l8 3v6c0 5-3.5 8-8 9-4.5-1-8-4-8-9V6z",
	"scale":            "M12 3v18M7 21h10M5 7h14M5 7l-3 7a3 3 0 0 0 6 0zM19 7l-3 7a3 3 0 0 0 6 0z",
	"globe":            "M12 3a9 9 0 1 0 0 18a9 9 0 0 0 0-18zM3 12h18M12 3c3 3 3 15 0 18M12 3c-3 3-3 15 0 18",
	"external":         "M14 4h6v6M20 4l-9 9M18 14v6H4V6h6",
	"plus":             "M12 5v14M5 12h14",
	"upload":           "M12 16V4M7 9l5-5 5 5M4 20h16",
	"alert":            "M12 3l9 16H3zM12 10v4M12 17h.01",
	"clock":            "M12 8v4l3 2M12 3a9 9 0 1 0 0 18a9 9 0 0 0 0-18z",
	"folder":           "M3 6h7l2 2h9v11H3z",
	"chevron-left":     "M15 6l-6 6 6 6",
	"menu":             "M4 7h16M4 12h16M4 17h16",
	"close":            "M6 6l12 12M18 6L6 18",
	"check":            "M5 12l5 5L20 7",
	"dot":              "M12 10a2 2 0 1 0 0 4a2 2 0 0 0 0-4z",
	"help":             "M12 3a9 9 0 1 0 0 18a9 9 0 0 0 0-18zM9.5 9.5a2.5 2.5 0 1 1 3.5 2.3c-.6.3-1 .9-1 1.6v.6M12 17h.01",
}

// adminIcon liefert ein dekoratives Inline-SVG (aria-hidden). Die Pfade sind
// Konstanten aus diesem Paket – kein Benutzerinhalt.
func adminIcon(name string) template.HTML {
	d, ok := adminIcons[name]
	if !ok {
		d = adminIcons["dot"]
	}
	return template.HTML(`<svg class="icon" aria-hidden="true" focusable="false" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="` + d + `"></path></svg>`)
}
