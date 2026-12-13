package core

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Admin-Seite „Website“: Adresse der Website (site.url) ändern. /install setzt
// sie aus dem Host der ersten Anfrage – bei einer Installation unter einer
// vorläufigen Adresse muss sie sich später ändern lassen. Nur für Admins: Auch
// die Links in Passwort-Mails verwenden sie.

// PathSite ist die Admin-Seite „Website“.
const PathSite = "/admin/website"

var siteHost = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*$`)

var (
	errSiteURL  = errors.New("Bitte nur die Adresse der Website angeben, z. B. „https://example.at“ – ohne Pfad, „?“ und Zugangsdaten.")
	errSiteIDNA = errors.New("Domains mit Umlauten bitte in der technischen Schreibweise angeben, z. B. „https://xn--mller-kva.at“.")
)

// NormalizeSiteURL prüft die Adresse der Website und liefert „https://host“.
// Ohne Schema gilt https.
func NormalizeSiteURL(in string) (string, error) {
	in = strings.TrimSpace(in)
	if !strings.Contains(in, "://") {
		in = "https://" + in
	}
	u, err := url.Parse(in)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Opaque != "" ||
		(u.Path != "" && u.Path != "/") || strings.ContainsAny(in, "?#") {
		return "", errSiteURL
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if strings.ContainsFunc(host, func(r rune) bool { return r > 127 }) {
		return "", errSiteIDNA
	}
	if len(host) > 253 || !siteHost.MatchString(host) || strings.HasSuffix(u.Host, ":") {
		return "", errSiteURL
	}
	if port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return "", errSiteURL
		}
		if (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
			port = ""
		}
	}
	if port != "" {
		host += ":" + port
	}
	return u.Scheme + "://" + host, nil
}

type siteView struct {
	URL     string
	Error   string
	Saved   bool
	Request string // Adresse dieser Anfrage, wenn sie von der hinterlegten abweicht
	HTTP    bool   // hinterlegt ohne Verschlüsselung
	Mail    mailView
	Cron    cronView
}

// siteAdmin umschließt die Handler: nur Admins, nur mit Settings.
func (a *Admin) siteAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !IsAdmin(r.Context()) {
			http.Error(w, "Diese Seite dürfen nur Administratoren verwenden.", http.StatusForbidden)
			return
		}
		if a.settings == nil {
			http.Error(w, "Diese Seite ist noch nicht verfügbar.", http.StatusServiceUnavailable)
			return
		}
		next(w, r)
	}
}

func (a *Admin) site(w http.ResponseWriter, r *http.Request) {
	v := siteView{Saved: r.URL.Query().Get("gespeichert") == "1"}
	switch r.URL.Query().Get("mail") {
	case "gespeichert":
		v.Mail.Notice = "Der E-Mail-Versand ist gespeichert."
	case "test":
		v.Mail.Notice = "Die Testmail wurde an deine Adresse gesendet."
	}
	if r.URL.Query().Get("cron") == "aus" {
		v.Cron.Notice = "Der Cron-Aufruf ist abgeschaltet."
	}
	a.renderSite(w, r, http.StatusOK, v, true)
}

// renderSite ergänzt v; load = gespeicherte Adresse ins Feld übernehmen.
func (a *Admin) renderSite(w http.ResponseWriter, r *http.Request, status int, v siteView, load bool) {
	stored, err := a.settings.Get(r.Context(), KeySiteURL)
	if err != nil {
		slog.Error("admin: site.url", "err", err)
		status, v.Error = http.StatusInternalServerError, msgInternal
	}
	if load {
		v.URL = stored
	}
	v.HTTP = strings.HasPrefix(stored, "http://")
	mv, err := a.loadMailView(r.Context())
	if err != nil {
		slog.Error("admin: mail settings", "err", err)
		status, v.Mail.Error = http.StatusInternalServerError, msgInternal
	}
	if v.Mail.Host == "" && v.Mail.From == "" && v.Mail.Port == "" && v.Mail.User == "" { // keine Formulareingaben
		v.Mail.Host, v.Mail.Port, v.Mail.User, v.Mail.From = mv.Host, mv.Port, mv.User, mv.From
	}
	v.Mail.HasPassword, v.Mail.Ready = mv.HasPassword, mv.Ready
	if h, err := a.settings.Get(r.Context(), KeyCronTokenHash); err != nil {
		slog.Error("admin: cron", "err", err)
		status, v.Cron.Error = http.StatusInternalServerError, msgInternal
	} else {
		v.Cron.Configured = h != ""
	}
	// Vorschlag nur, wenn er auch gespeichert werden dürfte (Host kommt vom Client).
	if cur, err := NormalizeSiteURL(requestScheme(r) + "://" + r.Host); err == nil && cur != strings.TrimRight(stored, "/") {
		v.Request = cur
	}
	a.Render(w, r, status, AdminPage{Title: "Website", Template: "core/site.html", Data: v})
}

func (a *Admin) saveSite(w http.ResponseWriter, r *http.Request) {
	in := r.PostFormValue("url")
	base, err := NormalizeSiteURL(in)
	if err != nil {
		a.renderSite(w, r, http.StatusBadRequest, siteView{URL: in, Error: err.Error()}, false)
		return
	}
	if err := a.settings.Set(r.Context(), KeySiteURL, base); err != nil {
		slog.Error("admin: site.url", "err", err)
		a.renderSite(w, r, http.StatusInternalServerError, siteView{URL: in, Error: msgInternal}, false)
		return
	}
	http.Redirect(w, r, PathSite+"?gespeichert=1", http.StatusSeeOther)
}
