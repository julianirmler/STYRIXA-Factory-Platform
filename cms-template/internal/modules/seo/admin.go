package seo

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

func itoa(n int) string { return strconv.Itoa(n) }

// adminOnly: Einstellungen und Weiterleitungen nur für Admins – serverseitig,
// nicht nur über die Navigation.
func (m *module) adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if m.st == nil || m.d.Admin == nil || m.d.Settings == nil {
			http.Error(w, "Diese Seite ist noch nicht verfügbar.", http.StatusServiceUnavailable)
			return
		}
		if !core.IsAdmin(r.Context()) {
			http.Error(w, "Diese Seite dürfen nur Administratoren verwenden.", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

type homeView struct {
	Error        string
	SiteURL      string // "" = keine hinterlegt
	HostMismatch string // Host dieser Anfrage, wenn er von site.url abweicht
	SitemapURL   string
	Code         string
	Robots       string // Zusatzzeilen
	RobotsFull   string // gespeicherte robots.txt, wie sie ausgeliefert wird
	BlocksAll    bool
	Redirects    []redirectRow
	From, To     string // Formularwerte nach Fehler

	// GEO (Session 4.3)
	Org      orgData
	OrgTypes []struct{ ID, Label string }
	Hours    string // Öffnungszeiten, eine je Zeile
	GISA     string // aus der Installation, nur bei de-AT
	LLMSURL  string

	// Google Analytics (Session 4.7)
	GAID    string
	Privacy string // Textbaustein für die Datenschutzerklärung
}

// render zeigt die Seite; edit überschreibt Formularwerte nach einem Fehler.
func (m *module) render(w http.ResponseWriter, r *http.Request, status int, errMsg string, edit func(*homeView)) {
	ctx := r.Context()
	v := homeView{Error: errMsg}
	all, err := m.d.Settings.GetAll(ctx)
	if err == nil {
		v.Redirects, err = m.st.redirects(ctx)
	}
	if err != nil {
		slog.Error("seo: Admin", "err", err)
		status, v.Error = http.StatusInternalServerError, msgInternal
	}
	v.SiteURL = core.SiteBase(all[core.KeySiteURL])
	if h := hostOf(v.SiteURL); h != "" && r.Host != h {
		v.HostMismatch = r.Host
	}
	v.SitemapURL = core.AbsoluteURL(v.SiteURL, sitemapPath)
	v.Code = all[keyGoogleVerification]
	v.Robots = all[keyRobotsExtra]
	v.RobotsFull = robotsTxt(v.Robots, v.SiteURL)
	v.BlocksAll = robotsBlocksAll(v.Robots)
	v.Org, v.OrgTypes = loadOrg(all[keyOrg]), orgTypes
	if v.Org.Country == "" {
		v.Org.Country = strings.ToUpper(strings.TrimPrefix(all[core.KeySiteRegion], "de-"))
	}
	v.Hours = strings.Join(v.Org.Hours, "\n")
	if all[core.KeySiteRegion] == "de-AT" && validGISA(all[core.KeySiteGISA]) {
		v.GISA = all[core.KeySiteGISA]
	}
	v.LLMSURL = llmsPath
	v.GAID, v.Privacy = all[keyGAID], privacyText(all[core.KeySiteRegion])
	if edit != nil {
		edit(&v)
	}
	m.d.Admin.Render(w, r, status, core.AdminPage{Title: "Suchmaschinen", Template: "seo/home.html", Data: v})
}

func hostOf(base string) string {
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	return u.Host
}

func (m *module) home(w http.ResponseWriter, r *http.Request) {
	m.render(w, r, http.StatusOK, "", nil)
}

// done schließt ein Formular ab: zurück zur Seite oder Meldung mit den Eingaben.
func (m *module) done(w http.ResponseWriter, r *http.Request, err error, edit func(*homeView)) {
	if err == nil {
		http.Redirect(w, r, "/admin/seo", http.StatusSeeOther)
		return
	}
	var ie inputError
	if errors.As(err, &ie) {
		m.render(w, r, http.StatusBadRequest, ie.Error(), edit)
		return
	}
	slog.Error("seo: Speichern", "err", err)
	m.render(w, r, http.StatusInternalServerError, msgInternal, edit)
}

func (m *module) saveGoogle(w http.ResponseWriter, r *http.Request) {
	in := r.PostFormValue("code")
	code, err := checkVerification(in)
	if err == nil {
		err = m.d.Settings.Set(r.Context(), keyGoogleVerification, code)
	}
	m.done(w, r, err, func(v *homeView) { v.Code = in })
}

func (m *module) saveRobots(w http.ResponseWriter, r *http.Request) {
	in := r.PostFormValue("robots")
	extra, err := checkRobots(in)
	if err == nil {
		err = m.d.Settings.Set(r.Context(), keyRobotsExtra, extra)
	}
	m.done(w, r, err, func(v *homeView) { v.Robots = in })
}

func (m *module) saveOrg(w http.ResponseWriter, r *http.Request) {
	in := orgData{
		Type: r.PostFormValue("type"), Name: r.PostFormValue("name"), Street: r.PostFormValue("street"),
		Postal: r.PostFormValue("postal"), City: r.PostFormValue("city"), Country: r.PostFormValue("country"),
		Phone: r.PostFormValue("phone"), Hours: strings.Split(r.PostFormValue("hours"), "\n"),
	}
	inHours := r.PostFormValue("hours")
	o, err := checkOrg(in)
	if err == nil {
		var b []byte
		if b, err = json.Marshal(o); err == nil {
			err = m.d.Settings.Set(r.Context(), keyOrg, string(b))
		}
	}
	m.done(w, r, err, func(v *homeView) { v.Org, v.Hours = in, inHours })
}

func (m *module) addRedirect(w http.ResponseWriter, r *http.Request) {
	inFrom, inTo := r.PostFormValue("from"), r.PostFormValue("to")
	err := func() error {
		ctx := r.Context()
		from, err := checkFrom(inFrom)
		if err != nil {
			return err
		}
		site, err := m.d.Settings.Get(ctx, core.KeySiteURL)
		if err != nil {
			return err
		}
		to, own, err := checkTo(inTo, hostOf(core.SiteBase(site)), r.Host)
		if err != nil {
			return err
		}
		if m.routed(from) {
			return inputError("Diese Adresse ist vom System belegt und kann nicht weitergeleitet werden.")
		}
		for _, mod := range m.d.Modules {
			pm, ok := mod.(core.PageMeta)
			if !ok {
				continue
			}
			if _, exists, err := pm.PageMeta(ctx, from); err != nil {
				return err
			} else if exists {
				return inputError("Unter der alten Adresse gibt es eine veröffentlichte Seite – sie hätte Vorrang vor der Weiterleitung.")
			}
		}
		return m.st.addRedirect(ctx, from, to, own)
	}()
	m.done(w, r, err, func(v *homeView) { v.From, v.To = inFrom, inTo })
}

// routed: Trifft eine feste Route den Pfad? Dann fragt der Kern nie nach einer
// Weiterleitung („/“ ist sein Auffang-Handler).
func (m *module) routed(p string) bool {
	_, pattern := m.mux.Handler(&http.Request{Method: http.MethodGet, URL: &url.URL{Path: p}})
	return pattern != "/" || p == "/admin" || len(p) > 6 && p[:7] == "/admin/"
}

func (m *module) deleteRedirect(w http.ResponseWriter, r *http.Request) {
	m.done(w, r, m.st.deleteRedirect(r.Context(), r.PostFormValue("from")), nil)
}

// ---------- Meta-Felder im Seiten-Editor (JSON) ----------

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func jsonError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// editorPage prüft Rolle und Seite; ok = false: Antwort ist geschrieben.
func (m *module) editorPage(w http.ResponseWriter, r *http.Request) (p core.PageRef, ok bool) {
	ctx := r.Context()
	if m.st == nil {
		jsonError(w, http.StatusServiceUnavailable, "Diese Funktion ist noch nicht verfügbar.")
		return p, false
	}
	if !core.HasRole(ctx, core.RoleEditor) {
		jsonError(w, http.StatusForbidden, "Dafür fehlt die Berechtigung.")
		return p, false
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	refs, _, err := pageRefs(ctx, m.d.Modules)
	if err != nil {
		slog.Error("seo: Seiten", "err", err)
		jsonError(w, http.StatusInternalServerError, msgInternal)
		return p, false
	}
	if p, ok = refs[id]; !ok {
		jsonError(w, http.StatusNotFound, "Die Seite gibt es nicht (mehr).")
	}
	return p, ok
}

func (m *module) pageMeta(w http.ResponseWriter, r *http.Request) {
	p, ok := m.editorPage(w, r)
	if !ok {
		return
	}
	pm, _, err := m.st.meta(r.Context(), p)
	if err != nil {
		slog.Error("seo: Meta lesen", "err", err)
		jsonError(w, http.StatusInternalServerError, msgInternal)
		return
	}
	writeJSON(w, http.StatusOK, pm)
}

func (m *module) savePageMeta(w http.ResponseWriter, r *http.Request) {
	p, ok := m.editorPage(w, r)
	if !ok {
		return
	}
	var pm pageMeta
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&pm); err != nil {
		jsonError(w, http.StatusBadRequest, "Die Anfrage ist ungültig oder zu groß.")
		return
	}
	pm, err := checkMeta(pm)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := m.st.saveMeta(r.Context(), p.ID, pm); err != nil {
		slog.Error("seo: Meta speichern", "err", err)
		jsonError(w, http.StatusInternalServerError, msgInternal)
		return
	}
	writeJSON(w, http.StatusOK, pm)
}
