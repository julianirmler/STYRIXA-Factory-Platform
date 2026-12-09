package seo

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Google Analytics 4 mit Einwilligung (Session 4.7, ADR-013). Standardmäßig
// aus: Erst mit einer Mess-ID erscheinen Banner und „Cookie-Einstellungen“.
// gtag.js lädt consent.js erst nach „Akzeptieren“ – vorher gibt es keine
// einzige Anfrage an Google, und die CSP erlaubt Google-Domains nur, solange
// eine Mess-ID hinterlegt ist.

// Öffentliche Dateien des Banners (kein Inline-Skript, CSP script-src 'self').
//
//go:embed public/consent.js public/consent.css
var publicFiles embed.FS

const keyGAID = "seo.ga_id" // Mess-ID „G-…“; leer = aus

var gaIDRE = regexp.MustCompile(`^G-[A-Z0-9]{4,20}$`)

func validGAID(id string) bool { return gaIDRE.MatchString(id) }

func checkGAID(in string) (string, error) {
	id := strings.ToUpper(strings.TrimSpace(in))
	if id != "" && !validGAID(id) {
		return "", inputError("Bitte nur die Mess-ID eintragen, z. B. „G-AB12CD34EF“: „G-“ und danach 4 bis 20 Buchstaben oder Ziffern.")
	}
	return id, nil
}

// gaID liefert die gültige Mess-ID oder "" (aus). Ungültige Werte in der DB
// gelten als aus.
func gaID(all map[string]string) string {
	if id := all[keyGAID]; validGAID(id) {
		return id
	}
	return ""
}

// Quellen von Google Analytics 4 nach Googles CSP-Anleitung.
var gaCSP = core.CSPSources{
	Script:  []string{"https://*.googletagmanager.com"},
	Connect: []string{"https://*.google-analytics.com", "https://*.analytics.google.com", "https://*.googletagmanager.com"},
	Img:     []string{"https://*.google-analytics.com", "https://*.googletagmanager.com"},
}

// PublicCSP implementiert core.PublicCSP: Google nur bei hinterlegter Mess-ID.
func (m *module) PublicCSP(ctx context.Context) (core.CSPSources, error) {
	if m.d.Settings == nil {
		return core.CSPSources{}, nil
	}
	id, err := m.d.Settings.Get(ctx, keyGAID)
	if err != nil || !validGAID(id) {
		return core.CSPSources{}, err
	}
	return gaCSP, nil
}

// ---------- Banner (stx:head, stx:foot) ----------

var consentHead = template.Must(template.New("consent-head").Parse(
	`<link rel="stylesheet" href="{{.}}">` + "\n"))

// Der Banner ist zunächst verborgen; consent.js zeigt ihn, solange keine
// gültige Entscheidung vorliegt. „Ablehnen“ und „Akzeptieren“ sind gleich
// gestaltet und stehen nebeneinander, nichts ist vorausgewählt.
var consentFoot = template.Must(template.New("consent-foot").Parse(
	`<div class="stx-consent" id="stx-consent" role="region" aria-labelledby="stx-consent-title" hidden>
<p class="stx-consent__title" id="stx-consent-title">Cookie-Einstellungen</p>
<p>Mit Ihrer Einwilligung messen wir mit Google Analytics, wie diese Website genutzt wird. Dafür setzt Google Cookies und erhält Nutzungsdaten, die auch in die USA übermittelt werden können. Ohne Einwilligung lädt die Website nichts von Google und funktioniert genauso. Sie können Ihre Entscheidung jederzeit über „Cookie-Einstellungen“ unten auf der Seite ändern.</p>
<div class="stx-consent__actions">
<button type="button" class="stx-consent__button" data-stx-consent="deny">Ablehnen</button>
<button type="button" class="stx-consent__button" data-stx-consent="grant">Akzeptieren</button>
</div>
</div>
<p class="stx-consent-settings"><button type="button" data-stx-consent="open" aria-controls="stx-consent" hidden>Cookie-Einstellungen</button></p>
<script src="{{.Src}}" data-ga-id="{{.ID}}" defer></script>
`))

// PublicFoot implementiert core.PublicFoot: Banner und „Cookie-Einstellungen“
// auf jeder Seite (auch 404), damit jedes Theme den Widerruf anbietet.
func (m *module) PublicFoot(ctx context.Context, _ core.PublicView) (template.HTML, error) {
	if m.d.Settings == nil {
		return "", nil
	}
	id, err := m.d.Settings.Get(ctx, keyGAID)
	if err != nil || !validGAID(id) {
		return "", err
	}
	var b strings.Builder
	err = consentFoot.Execute(&b, struct{ Src, ID string }{publicURL("consent.js"), id})
	return template.HTML(b.String()), err
}

// consentHeadHTML: Stylesheet des Banners im <head> (nur bei aktivem GA).
func consentHeadHTML(b *strings.Builder) error {
	return consentHead.Execute(b, publicURL("consent.css"))
}

// ---------- Auslieferung /seo/<name>.<hash>.<ext> ----------

var publicAssets = sync.OnceValue(func() map[string]string {
	urls := map[string]string{} // „consent.js“ → „/seo/consent.<hash>.js“
	for _, name := range []string{"consent.js", "consent.css"} {
		b, err := fs.ReadFile(publicFiles, "public/"+name)
		if err != nil {
			panic(err) // eingebettet – fehlt nie
		}
		sum := sha256.Sum256(b)
		ext := path.Ext(name)
		urls[name] = "/seo/" + strings.TrimSuffix(name, ext) + "." + hex.EncodeToString(sum[:6]) + ext
	}
	return urls
})

func publicURL(name string) string { return publicAssets()[name] }

var publicTypes = map[string]string{".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8"}

// servePublic liefert nur die aktuellen, gehashten Namen aus (immutable).
func (m *module) servePublic(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	for name, u := range publicAssets() {
		if u != "/seo/"+file {
			continue
		}
		b, _ := fs.ReadFile(publicFiles, "public/"+name)
		h := w.Header()
		h.Set("Content-Type", publicTypes[path.Ext(name)])
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(string(b)))
		return
	}
	http.NotFound(w, r)
}

// ---------- Admin ----------

func (m *module) saveAnalytics(w http.ResponseWriter, r *http.Request) {
	in := r.PostFormValue("ga_id")
	id, err := checkGAID(in)
	if err == nil {
		err = m.d.Settings.Set(r.Context(), keyGAID, id)
	}
	m.done(w, r, err, func(v *homeView) { v.GAID = in })
}

// privacyText ist der Textbaustein für die Datenschutzerklärung. Rechtsgrundlage
// für das Speichern auf dem Gerät je nach Region.
func privacyText(region string) string {
	device := "§ 165 Abs. 3 TKG 2021"
	switch region {
	case "de-DE":
		device = "§ 25 Abs. 1 TDDDG"
	case "de-CH":
		device = "Art. 45c FMG"
	}
	return `Google Analytics

Diese Website verwendet Google Analytics 4, einen Webanalysedienst der Google Ireland Limited, Gordon House, Barrow Street, Dublin 4, Irland („Google“) – aber nur, wenn Sie im Cookie-Hinweis „Akzeptieren“ wählen. Vorher wird keine Verbindung zu Google aufgebaut.

Zweck: Wir möchten verstehen, wie unsere Website genutzt wird, um sie zu verbessern. Google Analytics setzt dazu Cookies und verarbeitet Nutzungsdaten wie aufgerufene Seiten, Verweildauer, Geräte- und Browserangaben sowie den ungefähren Standort. IP-Adressen werden von Google Analytics 4 nicht gespeichert.

Rechtsgrundlage: Ihre Einwilligung (Art. 6 Abs. 1 lit. a DSGVO, ` + device + `).

Empfänger: Google Ireland Limited als unser Auftragsverarbeiter. Dabei können Daten an Google LLC in den USA übermittelt werden. Die Übermittlung erfolgt auf Grundlage des Angemessenheitsbeschlusses der EU-Kommission zum EU-US Data Privacy Framework, nach dem Google LLC zertifiziert ist.

Speicherdauer: Die Cookies von Google Analytics („_ga“, „_ga_…“) bleiben höchstens 2 Jahre gespeichert; Google löscht die Nutzungsdaten nach 2 Monaten. Ihre Entscheidung speichern wir 12 Monate im Cookie „stx_consent“.

Widerruf: Sie können Ihre Einwilligung jederzeit mit Wirkung für die Zukunft widerrufen: unten auf jeder Seite „Cookie-Einstellungen“ öffnen und „Ablehnen“ wählen. Die Cookies von Google Analytics werden dabei gelöscht.`
}

// PrivacySnippets implementiert core.PrivacySnippets (Session 5.9): der
// Baustein zu Google Analytics, sobald eine Mess-ID eingetragen ist.
func (m *module) PrivacySnippets(ctx context.Context, region string) []core.PrivacySnippet {
	if m.d.Settings == nil {
		return nil
	}
	id, err := m.d.Settings.Get(ctx, keyGAID)
	if err != nil || !validGAID(id) {
		return nil
	}
	return []core.PrivacySnippet{{Title: "Google Analytics", Text: privacyText(region)}}
}
