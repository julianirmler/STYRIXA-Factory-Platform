package seo

import (
	"context"
	"encoding/json"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// GEO (Session 4.3): JSON-LD für Suchmaschinen und KI-Antworten, llms.txt.
// Die Seiteninhalte kommen über core.StructuredData, core.PageMeta und
// core.SitemapSource – kein Modul wird beim Namen genannt.

const keyOrg = "seo.org" // Firmendaten für JSON-LD (JSON von orgData, geprüft)

const (
	maxOrgName  = 120
	maxStreet   = 120
	maxCity     = 80
	maxHours    = 14
	maxLLMS     = 1000 // Seiten in llms.txt (je Seite eine Abfrage)
	llmsPath    = "/llms.txt"
	typeOrgOnly = "Organization"
)

// orgData sind die Firmendaten aus dem Admin. Leere Felder fehlen im JSON-LD.
type orgData struct {
	Type    string   `json:"type"`    // aus orgTypes
	Name    string   `json:"name"`    // leer = Titel der Website
	Street  string   `json:"street"`  // Straße und Hausnummer
	Postal  string   `json:"postal"`  // Postleitzahl
	City    string   `json:"city"`    // Ort
	Country string   `json:"country"` // ISO 3166-1 Alpha-2, z. B. AT
	Phone   string   `json:"phone"`
	Hours   []string `json:"hours"` // „Mo-Fr 08:00-17:00“ (deutsche Tageskürzel)
}

// orgTypes: schema.org-Typen mit deutscher Bezeichnung (Reihenfolge = Auswahl).
var orgTypes = []struct{ ID, Label string }{
	{typeOrgOnly, "Organisation (ohne Geschäftslokal)"},
	{"LocalBusiness", "Lokales Unternehmen (allgemein)"},
	{"HomeAndConstructionBusiness", "Handwerk und Bau"},
	{"ProfessionalService", "Dienstleistung und Beratung"},
	{"Store", "Geschäft und Handel"},
	{"FoodEstablishment", "Gastronomie"},
	{"LodgingBusiness", "Beherbergung"},
	{"HealthAndBeautyBusiness", "Gesundheit und Schönheit"},
	{"MedicalBusiness", "Medizinische Praxis"},
	{"AutomotiveBusiness", "Kfz-Betrieb"},
	{"LegalService", "Rechtsberatung"},
}

func validOrgType(t string) bool {
	for _, x := range orgTypes {
		if x.ID == t {
			return true
		}
	}
	return false
}

// Deutsche Tageskürzel → schema.org (openingHours).
var weekdays = map[string]string{"Mo": "Mo", "Di": "Tu", "Mi": "We", "Do": "Th", "Fr": "Fr", "Sa": "Sa", "So": "Su"}

// loadOrg liest die Firmendaten; Ungültiges (an der Prüfung vorbei
// gespeichert) gilt als nicht hinterlegt.
func loadOrg(raw string) orgData {
	var o orgData
	if raw == "" || json.Unmarshal([]byte(raw), &o) != nil {
		return orgData{Type: typeOrgOnly}
	}
	if c, err := checkOrg(o); err == nil {
		return c
	}
	return orgData{Type: typeOrgOnly}
}

// cleanText normalisiert Leerraum und lehnt Steuerzeichen ab.
func cleanText(s string, max int, what string) (string, error) {
	s = strings.Join(strings.Fields(s), " ")
	if !utf8.ValidString(s) || strings.ContainsFunc(s, unicode.IsControl) {
		return "", inputError(what + " enthält unzulässige Zeichen.")
	}
	if utf8.RuneCountInString(s) > max {
		return "", inputError(what + " ist zu lang (höchstens " + itoa(max) + " Zeichen).")
	}
	return s, nil
}

// checkOrg prüft und normalisiert die Firmendaten.
func checkOrg(o orgData) (orgData, error) {
	var err error
	if o.Type == "" {
		o.Type = typeOrgOnly
	}
	if !validOrgType(o.Type) {
		return o, inputError("Bitte eine Art des Unternehmens aus der Liste wählen.")
	}
	if o.Name, err = cleanText(o.Name, maxOrgName, "Der Name"); err != nil {
		return o, err
	}
	if o.Street, err = cleanText(o.Street, maxStreet, "Die Straße"); err != nil {
		return o, err
	}
	if o.City, err = cleanText(o.City, maxCity, "Der Ort"); err != nil {
		return o, err
	}
	o.Postal = strings.TrimSpace(o.Postal)
	if o.Postal != "" && !only(o.Postal, 3, 10, func(c byte) bool {
		return isDigit(c) || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == ' ' || c == '-'
	}) {
		return o, inputError("Die Postleitzahl ist ungültig (3 bis 10 Ziffern oder Buchstaben).")
	}
	o.Country = strings.ToUpper(strings.TrimSpace(o.Country))
	if o.Country != "" && !only(o.Country, 2, 2, func(c byte) bool { return c >= 'A' && c <= 'Z' }) {
		return o, inputError("Das Land bitte als zweistelligen Code angeben, z. B. AT, DE oder CH.")
	}
	o.Phone = strings.Join(strings.Fields(o.Phone), " ")
	if o.Phone != "" && (!only(o.Phone, 4, 30, func(c byte) bool {
		return isDigit(c) || strings.IndexByte(" +()/-", c) >= 0
	}) || strings.Count(o.Phone, "+") > 1 || strings.IndexByte(o.Phone, '+') > 0 || digits(o.Phone) < 4) {
		return o, inputError("Die Telefonnummer ist ungültig – bitte nur Ziffern, Leerzeichen und + ( ) / -, z. B. +43 316 123456.")
	}
	hours := o.Hours[:0:0]
	for _, h := range o.Hours {
		h = strings.Join(strings.Fields(h), " ")
		if h == "" {
			continue
		}
		if _, ok := schemaHours(h); !ok {
			return o, inputError("Die Öffnungszeit „" + truncate(h, 40) + "“ ist ungültig. Beispiel: „Mo-Fr 08:00-17:00“ oder „Sa 09:00-12:00“ (Tage: Mo Di Mi Do Fr Sa So).")
		}
		hours = append(hours, h)
	}
	if len(hours) > maxHours {
		return o, inputError("Höchstens 14 Zeilen Öffnungszeiten.")
	}
	o.Hours = hours
	return o, nil
}

func digits(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if isDigit(s[i]) {
			n++
		}
	}
	return n
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// schemaHours wandelt „Mo-Fr,Sa 08:00-17:00“ in die schema.org-Form
// „Mo-Fr,Sa 08:00-17:00“ mit englischen Kürzeln.
func schemaHours(h string) (string, bool) {
	days, times, ok := strings.Cut(h, " ")
	if !ok || !validTimes(times) {
		return "", false
	}
	var out []string
	for _, part := range strings.Split(days, ",") {
		from, to, isRange := strings.Cut(part, "-")
		f, ok := weekdays[from]
		if !ok {
			return "", false
		}
		if isRange {
			t, ok := weekdays[to]
			if !ok || to == from {
				return "", false
			}
			f += "-" + t
		}
		out = append(out, f)
	}
	return strings.Join(out, ",") + " " + times, true
}

// validTimes: „HH:MM-HH:MM“, 00:00–24:00.
func validTimes(s string) bool {
	from, to, ok := strings.Cut(s, "-")
	return ok && validClock(from) && validClock(to)
}

func validClock(s string) bool {
	if len(s) != 5 || s[2] != ':' || !isDigit(s[0]) || !isDigit(s[1]) || !isDigit(s[3]) || !isDigit(s[4]) {
		return false
	}
	h, m := int(s[0]-'0')*10+int(s[1]-'0'), int(s[3]-'0')*10+int(s[4]-'0')
	return m < 60 && (h < 24 || h == 24 && m == 0)
}

// validGISA: 1–12 Ziffern (wie bei der Installation geprüft).
func validGISA(s string) bool { return only(s, 1, 12, isDigit) }

// ---------- JSON-LD ----------

type ldMap = map[string]any

var jsonLDTag = template.Must(template.New("ld").Parse(
	`<script type="application/ld+json">{{.}}</script>` + "\n"))

// jsonLD baut den @graph einer Seite: Organisation (immer), WebSite auf der
// Startseite, Article auf Inhaltsseiten, FAQPage bei Fragen.
func (m *module) jsonLD(ctx context.Context, v core.PublicView, all map[string]string) (ldMap, error) {
	base := core.SiteBase(all[core.KeySiteURL])
	o := loadOrg(all[keyOrg])
	name := o.Name
	if name == "" {
		name = all[core.KeySiteTitle]
	}
	if name == "" {
		name = "STYRIXA"
	}
	org := ldMap{"@type": o.Type, "name": name}
	ref := ldMap{"@type": o.Type, "name": name} // Verweis aus Article/WebSite
	if base != "" {
		org["@id"], org["url"] = base+"/#org", base+"/"
		ref = ldMap{"@id": base + "/#org"}
	}
	if o.Phone != "" {
		org["telephone"] = o.Phone
	}
	if o.Street != "" || o.City != "" {
		addr := ldMap{"@type": "PostalAddress"}
		for k, val := range map[string]string{"streetAddress": o.Street, "postalCode": o.Postal, "addressLocality": o.City, "addressCountry": firstNonEmpty(o.Country, strings.TrimPrefix(v.Lang, "de-"))} {
			if val != "" {
				addr[k] = val
			}
		}
		org["address"] = addr
	}
	if o.Type != typeOrgOnly && len(o.Hours) > 0 {
		var hours []string
		for _, h := range o.Hours {
			s, _ := schemaHours(h)
			hours = append(hours, s)
		}
		org["openingHours"] = hours
	}
	if gisa := all[core.KeySiteGISA]; v.Lang == "de-AT" && validGISA(gisa) {
		org["identifier"] = ldMap{"@type": "PropertyValue", "propertyID": "GISA", "value": gisa}
	}
	graph := []ldMap{org}

	d, ok, err := m.structured(ctx, v.Path)
	if err != nil {
		return nil, err
	}
	if v.Path == "/" || ok && d.Home {
		site := ldMap{"@type": "WebSite", "name": firstNonEmpty(all[core.KeySiteTitle], name), "inLanguage": v.Lang, "publisher": ref}
		if base != "" {
			site["url"] = base + "/"
		}
		graph = append(graph, site)
	} else if ok {
		art := ldMap{"@type": "Article", "headline": v.Title, "inLanguage": v.Lang, "author": ref, "publisher": ref}
		if v.Description != "" {
			art["description"] = v.Description
		}
		if v.Canonical != "" {
			art["url"], art["mainEntityOfPage"] = v.Canonical, v.Canonical
		}
		if !d.CreatedAt.IsZero() {
			art["datePublished"] = d.CreatedAt.UTC().Format(time.RFC3339)
		}
		if !d.UpdatedAt.IsZero() {
			art["dateModified"] = d.UpdatedAt.UTC().Format(time.RFC3339)
		}
		graph = append(graph, art)
	}
	if ok && len(d.FAQ) > 0 {
		var qs []ldMap
		for _, q := range d.FAQ {
			qs = append(qs, ldMap{"@type": "Question", "name": q.Question,
				"acceptedAnswer": ldMap{"@type": "Answer", "text": q.Answer}})
		}
		faq := ldMap{"@type": "FAQPage", "inLanguage": v.Lang, "mainEntity": qs}
		if v.Canonical != "" {
			faq["url"] = v.Canonical
		}
		graph = append(graph, faq)
	}
	return ldMap{"@context": "https://schema.org", "@graph": graph}, nil
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// structured fragt das erste Modul, das die Seite kennt.
func (m *module) structured(ctx context.Context, path string) (core.PageData, bool, error) {
	if path == "" {
		return core.PageData{}, false, nil
	}
	for _, mod := range m.d.Modules {
		src, ok := mod.(core.StructuredData)
		if !ok {
			continue
		}
		d, ok, err := src.StructuredData(ctx, path)
		if err != nil || ok {
			return d, ok, err
		}
	}
	return core.PageData{}, false, nil
}

// marshalLD erzeugt das JSON. json.Marshal maskiert <, > und & (sowie U+2028/
// U+2029) als \u-Folgen – so kann kein Text das <script> beenden. Zur
// Sicherheit wird das zusätzlich geprüft.
func marshalLD(v ldMap) (template.JS, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(string(b), "<>&") {
		return "", errUnsafeJSON
	}
	return template.JS(b), nil
}

var errUnsafeJSON = inputError("JSON-LD enthält unmaskierte Zeichen")

// headLD liefert das <script>-Element; Fehler werden geloggt und lassen nur
// das JSON-LD weg.
func (m *module) headLD(ctx context.Context, v core.PublicView, all map[string]string, b *strings.Builder) {
	ld, err := m.jsonLD(ctx, v, all)
	var js template.JS
	if err == nil {
		js, err = marshalLD(ld)
	}
	if err == nil {
		err = jsonLDTag.Execute(b, js)
	}
	if err != nil {
		slog.Error("seo: JSON-LD", "path", v.Path, "err", err)
	}
}

// ---------- llms.txt ----------

// llms liefert /llms.txt (llmstxt.org): Name, Kurzbeschreibung der Startseite
// und alle indexierbaren Seiten mit Kurzbeschreibung – pro Anfrage aus der DB.
func (m *module) llms(w http.ResponseWriter, r *http.Request) {
	if m.st == nil || m.d.Settings == nil {
		http.NotFound(w, r)
		return
	}
	body, err := m.llmsTxt(r.Context())
	if err != nil {
		slog.Error("seo: llms.txt", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	core.ServeGenerated(w, r, "text/plain; charset=utf-8", []byte(body))
}

func (m *module) llmsTxt(ctx context.Context) (string, error) {
	all, err := m.d.Settings.GetAll(ctx)
	if err != nil {
		return "", err
	}
	site := all[core.KeySiteURL]
	o := loadOrg(all[keyOrg])
	title := firstNonEmpty(all[core.KeySiteTitle], o.Name, "Website")
	entries, err := m.indexable(ctx)
	if err != nil {
		return "", err
	}
	var intro string
	var list strings.Builder
	n := 0
	for _, e := range entries {
		if n >= maxLLMS {
			break
		}
		meta, ok, err := m.metaOf(ctx, e.src, e.Path)
		if err != nil {
			return "", err
		}
		if !ok || meta.NoIndex {
			continue
		}
		n++
		desc := oneLine(meta.Description)
		if e.Path == "/" && intro == "" {
			intro = desc
		}
		link := core.AbsoluteURL(site, e.Path)
		if link == "" {
			link = e.Path
		}
		list.WriteString("- [" + mdText(firstNonEmpty(oneLine(meta.Title), e.Path)) + "](" + link + ")")
		if desc != "" {
			list.WriteString(": " + desc)
		}
		list.WriteByte('\n')
	}
	var b strings.Builder
	b.WriteString("# " + mdText(oneLine(title)) + "\n\n")
	if intro != "" {
		b.WriteString("> " + intro + "\n\n")
	}
	if o.Name != "" || o.City != "" {
		var who []string
		for _, s := range []string{o.Name, strings.TrimSpace(o.Postal + " " + o.City), o.Phone} {
			if s != "" {
				who = append(who, s)
			}
		}
		b.WriteString(mdText(strings.Join(who, " · ")) + "\n\n")
	}
	b.WriteString("## Seiten\n\n")
	if list.Len() == 0 {
		b.WriteString("Noch keine veröffentlichten Seiten.\n")
	}
	b.WriteString(list.String())
	return b.String(), nil
}

// metaOf: Metadaten einer Seite mit den Werten aus seo_page_meta.
func (m *module) metaOf(ctx context.Context, src core.PageMeta, path string) (core.Meta, bool, error) {
	if src == nil {
		return core.Meta{}, false, nil
	}
	meta, ok, err := src.PageMeta(ctx, path)
	if err != nil || !ok {
		return meta, ok, err
	}
	meta, err = m.OverrideMeta(ctx, meta)
	return meta, err == nil, err
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// mdText maskiert Zeichen, die in Markdown-Linktexten stören.
func mdText(s string) string {
	return strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`).Replace(s)
}

// indexEntry ist eine Seite für Sitemap und llms.txt.
type indexEntry struct {
	core.SitemapEntry
	src core.PageMeta // Modul der Seite, falls es Metadaten liefert
}

// indexable: alle veröffentlichten Seiten ohne „nicht indexieren“.
func (m *module) indexable(ctx context.Context) ([]indexEntry, error) {
	hidden, err := m.st.metaTimes(ctx, true)
	if err != nil {
		return nil, err
	}
	var out []indexEntry
	for _, mod := range m.d.Modules {
		src, ok := mod.(core.SitemapSource)
		if !ok {
			continue
		}
		entries, err := src.SitemapEntries(ctx)
		if err != nil {
			return nil, err
		}
		pm, _ := mod.(core.PageMeta)
		for _, e := range entries {
			if at, ok := hidden[e.PageID]; ok && at >= e.CreatedAt.Unix() {
				continue
			}
			out = append(out, indexEntry{SitemapEntry: e, src: pm})
		}
	}
	return out, nil
}
