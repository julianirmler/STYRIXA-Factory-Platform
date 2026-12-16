package core

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// Lotse – Hilfe im Admin (Session L.1).
//
// Jedes Modul bringt seine Hilfe-Artikel per embed aus
// internal/modules/<id>/help/ mit (HelpSource); der Kern liefert seine eigenen
// aus admin/help/. Nicht gewählte Module sind nicht im Binary – ihre Hilfe
// also auch nicht. Kein Modul kennt die Hilfe eines anderen.
//
// Ein Artikel ist ein HTML-Fragment mit Kopf-Kommentar (kein Markdown, keine
// Abhängigkeit); der Dateiname ohne .html ist die ID:
//
//	<!--lotse
//	titel: Seiten verwalten
//	routen: /admin/content, /admin/content/pages/{id}
//	stichwoerter: Seite, Entwurf, veröffentlichen
//	rolle: author
//	-->
//	<p>…</p>
//
// routen: Muster der GET-Seiten, zu denen der Artikel die Kontexthilfe („?“)
// ist – ohne Methode und ohne „/{$}“; darf fehlen (allgemeine Artikel).
// rolle: Mindestrolle (author, editor, admin); darunter ist der Artikel
// unsichtbar. Erlaubt sind nur Tags, die der Sanitizer aus 3.1 durchlässt,
// plus p, h2, h3, ol, ul, li – und nur interne Links (Test in cmd/styrixa).

// HelpSource implementiert ein Modul, das Hilfe-Artikel mitbringt.
type HelpSource interface {
	Help() fs.FS          // *.html auf oberster Ebene
	HelpCategory() string // Überschrift im Hilfe-Center, z. B. „Inhalte“
}

// PathHelp ist das Hilfe-Center.
const PathHelp = "/admin/hilfe"

// helpCategoryCore ist die Kategorie der Kern-Artikel.
const helpCategoryCore = "Allgemein"

// HelpArticle ist der Kopf eines Artikels; den Text liest Body.
type HelpArticle struct {
	ID, Title, Category, Role string
	Routes, Keywords          []string

	fsys fs.FS
	file string
}

// Body liefert den Text ohne Kopf. Er stammt aus dem Binary (Konstante, vom
// Sanitizer-Test geprüft) und wird deshalb als HTML ausgegeben.
func (a *HelpArticle) Body() (template.HTML, error) {
	src, err := fs.ReadFile(a.fsys, a.file)
	if err != nil {
		return "", err
	}
	_, body, err := splitHelpHead(string(src))
	return template.HTML(body), err
}

// Help ist der Index aller Artikel im Binary. Er wird beim ersten Gebrauch
// gebaut (nur die Köpfe – M1: RSS < 20 MB, CGI-Start).
type Help struct {
	sources []helpSource
	once    sync.Once
	err     error
	list    []*HelpArticle          // nach Kategorie (Kern zuerst), dann Titel
	byID    map[string]*HelpArticle // ID → Artikel
	byRoute map[string]*HelpArticle // normalisiertes Muster → Artikel
}

type helpSource struct {
	fsys     fs.FS
	category string
	module   string
}

// NewHelp sammelt die Hilfe des Kerns und aller Module.
func NewHelp(mods []Module) *Help {
	core, _ := fs.Sub(adminFS, "admin/help")
	h := &Help{sources: []helpSource{{fsys: core, category: helpCategoryCore, module: CoreID}}}
	for _, m := range mods {
		hs, ok := m.(HelpSource)
		if !ok {
			continue
		}
		if fsys := hs.Help(); fsys != nil {
			h.sources = append(h.sources, helpSource{fsys: fsys, category: hs.HelpCategory(), module: m.ID()})
		}
	}
	return h
}

// Articles liefert alle Artikel (für Tests und das Hilfe-Center).
func (h *Help) Articles() ([]*HelpArticle, error) {
	h.once.Do(h.load)
	return h.list, h.err
}

// Article liefert den Artikel mit dieser ID oder nil.
func (h *Help) Article(id string) *HelpArticle {
	if _, err := h.Articles(); err != nil {
		return nil
	}
	return h.byID[id]
}

// ForPattern liefert den Artikel zu einem Routen-Muster wie
// „GET /admin/content/{$}“ oder nil.
func (h *Help) ForPattern(pattern string) *HelpArticle {
	if _, err := h.Articles(); err != nil {
		return nil
	}
	return h.byRoute[NormalizeHelpRoute(pattern)]
}

// NormalizeHelpRoute: „GET /admin/content/{$}“ → „/admin/content“.
func NormalizeHelpRoute(pattern string) string {
	if _, p, ok := strings.Cut(pattern, " "); ok {
		pattern = p
	}
	pattern = strings.TrimSuffix(pattern, "{$}")
	if len(pattern) > 1 {
		pattern = strings.TrimSuffix(pattern, "/")
	}
	return pattern
}

func (h *Help) load() {
	h.byID = map[string]*HelpArticle{}
	h.byRoute = map[string]*HelpArticle{}
	for _, s := range h.sources {
		entries, err := fs.ReadDir(s.fsys, ".")
		if err != nil {
			h.err = fmt.Errorf("hilfe %s: %w", s.module, err)
			return
		}
		for _, e := range entries {
			if e.IsDir() || path.Ext(e.Name()) != ".html" {
				continue
			}
			src, err := fs.ReadFile(s.fsys, e.Name())
			if err != nil {
				h.err = err
				return
			}
			a, err := parseHelpArticle(strings.TrimSuffix(e.Name(), ".html"), string(src))
			if err != nil {
				h.err = fmt.Errorf("hilfe %s/%s: %w", s.module, e.Name(), err)
				return
			}
			a.Category, a.fsys, a.file = s.category, s.fsys, e.Name()
			if h.byID[a.ID] != nil {
				h.err = fmt.Errorf("hilfe %s/%s: ID %q doppelt", s.module, e.Name(), a.ID)
				return
			}
			h.byID[a.ID] = a
			for _, r := range a.Routes {
				if prev := h.byRoute[r]; prev != nil {
					h.err = fmt.Errorf("hilfe: Route %s in %q und %q", r, prev.ID, a.ID)
					return
				}
				h.byRoute[r] = a
			}
			h.list = append(h.list, a)
		}
	}
	order := map[string]int{}
	for i, s := range h.sources {
		if _, ok := order[s.category]; !ok {
			order[s.category] = i
		}
	}
	sort.SliceStable(h.list, func(i, j int) bool {
		a, b := h.list[i], h.list[j]
		if a.Category != b.Category {
			return order[a.Category] < order[b.Category]
		}
		return a.Title < b.Title
	})
}

const (
	helpHeadStart = "<!--lotse\n"
	helpHeadEnd   = "-->\n"
)

// splitHelpHead trennt Kopf und Text.
func splitHelpHead(src string) (head, body string, err error) {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	if !strings.HasPrefix(src, helpHeadStart) {
		return "", "", fmt.Errorf("Kopf fehlt (Datei muss mit %q beginnen)", strings.TrimSpace(helpHeadStart))
	}
	head, body, ok := strings.Cut(src[len(helpHeadStart):], helpHeadEnd)
	if !ok {
		return "", "", fmt.Errorf("Kopf nicht geschlossen (%q fehlt)", strings.TrimSpace(helpHeadEnd))
	}
	return head, strings.TrimSpace(body), nil
}

func validHelpID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// parseHelpArticle liest den Kopf. Unbekannte oder doppelte Felder, fehlender
// Titel, fehlende Rolle oder fehlender Text sind Fehler.
func parseHelpArticle(id, src string) (*HelpArticle, error) {
	if !validHelpID(id) {
		return nil, fmt.Errorf("ungültige ID %q (nur a–z, 0–9, „-“)", id)
	}
	head, body, err := splitHelpHead(src)
	if err != nil {
		return nil, err
	}
	if body == "" {
		return nil, fmt.Errorf("Text fehlt")
	}
	a := &HelpArticle{ID: id}
	seen := map[string]bool{}
	for _, line := range strings.Split(head, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("Kopfzeile ohne „:“: %q", line)
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if seen[k] {
			return nil, fmt.Errorf("Feld %q doppelt", k)
		}
		seen[k] = true
		switch k {
		case "titel":
			a.Title = v
		case "routen":
			for _, r := range splitList(v) {
				if !strings.HasPrefix(r, "/admin") || strings.ContainsAny(r, " \t") {
					return nil, fmt.Errorf("ungültige Route %q (ohne Methode, beginnt mit /admin)", r)
				}
				a.Routes = append(a.Routes, NormalizeHelpRoute(r))
			}
		case "stichwoerter":
			a.Keywords = splitList(v)
		case "rolle":
			if v != RoleAuthor && v != RoleEditor && v != RoleAdmin {
				return nil, fmt.Errorf("ungültige Rolle %q (author, editor oder admin)", v)
			}
			a.Role = v
		default:
			return nil, fmt.Errorf("unbekanntes Feld %q", k)
		}
	}
	if a.Title == "" {
		return nil, fmt.Errorf("titel fehlt")
	}
	if a.Role == "" {
		return nil, fmt.Errorf("rolle fehlt")
	}
	return a, nil
}

func splitList(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// ---- Suche ----

// foldDE macht Text vergleichbar: klein, Umlaute als ae/oe/ue, ß als ss,
// Tags und Satzzeichen als Leerzeichen. „Übersicht“ und „uebersicht“ sind
// danach gleich.
func foldDE(s string) string {
	var b strings.Builder
	inTag := false
	for _, c := range s {
		switch {
		case c == '<':
			inTag = true
			b.WriteByte(' ')
			continue
		case c == '>' && inTag:
			inTag = false
			continue
		case inTag:
			continue
		}
		c = unicode.ToLower(c)
		switch c {
		case 'ä':
			b.WriteString("ae")
		case 'ö':
			b.WriteString("oe")
		case 'ü':
			b.WriteString("ue")
		case 'ß':
			b.WriteString("ss")
		default:
			if unicode.IsLetter(c) || unicode.IsDigit(c) {
				b.WriteRune(c)
			} else {
				b.WriteByte(' ')
			}
		}
	}
	return b.String()
}

// HelpHit ist ein Suchtreffer.
type HelpHit struct {
	*HelpArticle
	score int
}

// Search findet Artikel, in denen alle Wörter der Anfrage vorkommen (Titel,
// Stichwörter oder Text), sichtbar für role. Titel zählt mehr als Stichwörter,
// die mehr als Text.
func (h *Help) Search(q, role string) ([]HelpHit, error) {
	list, err := h.Articles()
	if err != nil {
		return nil, err
	}
	terms := strings.Fields(foldDE(q))
	if len(terms) == 0 {
		return nil, nil
	}
	var hits []HelpHit
	for _, a := range list {
		if !RoleAtLeast(role, a.Role) {
			continue
		}
		body, err := a.Body()
		if err != nil {
			return nil, err
		}
		title, kw, text := foldDE(a.Title), foldDE(strings.Join(a.Keywords, " ")), foldDE(string(body))
		score := 0
		for _, t := range terms {
			s := 0
			if strings.Contains(title, t) {
				s += 10
			}
			if strings.Contains(kw, t) {
				s += 5
			}
			if strings.Contains(text, t) {
				s++
			}
			if s == 0 {
				score = 0
				break
			}
			score += s
		}
		if score > 0 {
			hits = append(hits, HelpHit{HelpArticle: a, score: score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	return hits, nil
}

// ---- Seiten ----

type helpCategoryView struct {
	Name     string
	Articles []*HelpArticle
}

type helpArticleView struct {
	*HelpArticle
	Body template.HTML
}

// Panel ist der Text für die Seitenleiste: Dort ist der Titel h2, also
// rücken die Überschriften des Artikels eine Ebene tiefer (h2 → h3, h3 → h4).
// Artikel-Tags haben keine Attribute (Test), ein Textersatz genügt.
func (v helpArticleView) Panel() template.HTML {
	return template.HTML(helpDemote.Replace(string(v.Body)))
}

var helpDemote = strings.NewReplacer("<h3>", "<h4>", "</h3>", "</h4>", "<h2>", "<h3>", "</h2>", "</h3>")

// helpCenter: GET /admin/hilfe – Kategorien oder Suchergebnis.
func (a *Admin) helpCenter(w http.ResponseWriter, r *http.Request) {
	role := CurrentRole(r.Context())
	list, err := a.help.Articles()
	if err != nil {
		slog.Error("hilfe: Index", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > 100 {
		q = q[:100]
	}
	data := map[string]any{"Query": q}
	if q != "" {
		hits, err := a.help.Search(q, role)
		if err != nil {
			slog.Error("hilfe: Suche", "err", err)
			http.Error(w, msgInternal, http.StatusInternalServerError)
			return
		}
		data["Hits"] = hits
	} else {
		var cats []helpCategoryView
		for _, art := range list {
			if !RoleAtLeast(role, art.Role) {
				continue
			}
			if len(cats) == 0 || cats[len(cats)-1].Name != art.Category {
				cats = append(cats, helpCategoryView{Name: art.Category})
			}
			cats[len(cats)-1].Articles = append(cats[len(cats)-1].Articles, art)
		}
		data["Categories"] = cats
	}
	a.Render(w, r, http.StatusOK, AdminPage{Title: "Lotse – Hilfe & Anleitungen", Template: "core/help.html", Data: data})
}

// helpArticle: GET /admin/hilfe/{id}. Mit htmx (HX-Request) nur das Fragment
// für die Seitenleiste, sonst eine ganze Seite. Artikel über der eigenen
// Rolle gibt es nicht (404).
func (a *Admin) helpArticle(w http.ResponseWriter, r *http.Request) {
	art := a.help.Article(r.PathValue("id"))
	if art == nil || !RoleAtLeast(CurrentRole(r.Context()), art.Role) {
		http.NotFound(w, r)
		return
	}
	body, err := art.Body()
	if err != nil {
		slog.Error("hilfe: Artikel", "id", art.ID, "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	v := helpArticleView{HelpArticle: art, Body: body}
	if r.Header.Get("HX-Request") != "true" {
		a.Render(w, r, http.StatusOK, AdminPage{Title: art.Title, Template: "core/help-article.html", Data: v})
		return
	}
	t, err := a.page("core/help-article.html")
	var buf bytes.Buffer
	if err == nil {
		err = t.ExecuteTemplate(&buf, "lotse-panel-article", v)
	}
	if err != nil {
		slog.Error("hilfe: Template", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", adminCSP)
	h.Set("Vary", "HX-Request")
	w.Write(buf.Bytes())
}
