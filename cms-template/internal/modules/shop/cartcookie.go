package shop

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Warenkorb im Cookie (Session 5.5, R-DSG-1): technisch notwendig, enthält nur
// Varianten-IDs und Mengen – keine Preise, keine Personendaten, kein Tracking.
// Der Inhalt ist nicht signiert: Jede Anfrage prüft ihn gegen die Datenbank,
// Preise kommen immer aus dem Katalog. So braucht der Warenkorb keine Tabelle,
// kein Aufräumen und funktioniert im CGI-Modus ohne Zustand.

const (
	cartCookie   = "stx_cart"
	cartMaxLines = 50
	cartMaxQty   = 99
	cartMaxAge   = 7 * 24 * 3600 // Sekunden
)

// cartItem ist eine Position im Cookie.
type cartItem struct {
	VariantID int64
	Qty       int64
}

// parseCart liest „id:menge,id:menge“. Ungültiges fällt still heraus, doppelte
// Varianten werden zusammengefasst, Mengen auf 1–99 begrenzt.
func parseCart(s string) []cartItem {
	var out []cartItem
	idx := map[int64]int{}
	for _, part := range strings.Split(s, ",") {
		a, b, ok := strings.Cut(part, ":")
		id, err1 := strconv.ParseInt(a, 10, 64)
		q, err2 := strconv.ParseInt(b, 10, 64)
		if !ok || err1 != nil || err2 != nil || id < 1 || q < 1 {
			continue
		}
		if i, seen := idx[id]; seen {
			out[i].Qty = min(out[i].Qty+q, cartMaxQty)
			continue
		}
		if len(out) == cartMaxLines {
			break
		}
		idx[id] = len(out)
		out = append(out, cartItem{VariantID: id, Qty: min(q, cartMaxQty)})
	}
	return out
}

func formatCart(items []cartItem) string {
	parts := make([]string, 0, len(items))
	for _, it := range items {
		parts = append(parts, strconv.FormatInt(it.VariantID, 10)+":"+strconv.FormatInt(it.Qty, 10))
	}
	return strings.Join(parts, ",")
}

func readCart(r *http.Request) []cartItem {
	c, err := r.Cookie(cartCookie)
	if err != nil || len(c.Value) > 2000 {
		return nil
	}
	return parseCart(c.Value)
}

// writeCart setzt das Cookie; ein leerer Warenkorb löscht es.
func writeCart(w http.ResponseWriter, r *http.Request, items []cartItem) {
	c := &http.Cookie{Name: cartCookie, Path: "/shop", HttpOnly: true, Secure: core.CookieSecure(r), SameSite: http.SameSiteLaxMode}
	if len(items) == 0 {
		c.MaxAge = -1
	} else {
		c.Value, c.MaxAge = formatCart(items), cartMaxAge
	}
	http.SetCookie(w, c)
}

// addToCart fügt qty der Variante hinzu (höchstens 99, höchstens 50 Positionen).
func addToCart(items []cartItem, id, qty int64) []cartItem {
	for i := range items {
		if items[i].VariantID == id {
			items[i].Qty = min(items[i].Qty+qty, cartMaxQty)
			return items
		}
	}
	if len(items) >= cartMaxLines {
		return items
	}
	return append(items, cartItem{VariantID: id, Qty: min(qty, cartMaxQty)})
}
