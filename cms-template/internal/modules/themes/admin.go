package themes

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

const msgInternal = "Interner Fehler. Bitte später erneut versuchen."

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

type row struct {
	installed
	Ref              string
	Active, Previous bool
}

type homeView struct {
	Error    string
	Themes   []row
	Active   string // Name + Version oder leer (= Design-Vorlage)
	Previous string // Ziel des Rollbacks; leer = Design-Vorlage
	CanRoll  bool
}

func (m *module) render(w http.ResponseWriter, r *http.Request, status int, errMsg string) {
	ctx := r.Context()
	list, err := m.st.list(ctx)
	var all map[string]string
	if err == nil {
		all, err = m.d.Settings.GetAll(ctx)
	}
	if err != nil {
		slog.Error("themes: Admin", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	v := homeView{Error: errMsg}
	active, previous := all[keyActive], all[keyPrevious]
	v.CanRoll = active != previous
	for _, i := range list {
		rw := row{installed: i, Ref: i.Ref().String()}
		rw.Active, rw.Previous = rw.Ref == active, rw.Ref == previous
		if rw.Active {
			v.Active = i.Name + " " + i.Version
		}
		if rw.Previous {
			v.Previous = i.Name + " " + i.Version
		}
		v.Themes = append(v.Themes, rw)
	}
	m.d.Admin.Render(w, r, status, core.AdminPage{Title: "Themes", Template: "themes/home.html", Data: v})
}

func (m *module) home(w http.ResponseWriter, r *http.Request) { m.render(w, r, http.StatusOK, "") }

// done schließt ein Formular ab: zurück zur Liste oder Meldung.
func (m *module) done(w http.ResponseWriter, r *http.Request, err error) {
	if err == nil {
		http.Redirect(w, r, "/admin/themes", http.StatusSeeOther)
		return
	}
	var ie inputError
	if errors.As(err, &ie) {
		m.render(w, r, http.StatusBadRequest, ie.Error())
		return
	}
	slog.Error("themes: Speichern", "err", err)
	m.render(w, r, http.StatusInternalServerError, msgInternal)
}

// installedRef liest das Formularfeld „theme“ und prüft, ob es installiert ist.
func (m *module) installedRef(r *http.Request) (ref, error) {
	rf, ok := parseRef(r.PostFormValue("theme"))
	if !ok {
		return ref{}, inputError("Unbekanntes Theme.")
	}
	_, ok, err := m.st.get(r.Context(), rf)
	if err != nil {
		return ref{}, err
	}
	if !ok {
		return ref{}, inputError("Dieses Theme ist nicht (mehr) installiert.")
	}
	return rf, nil
}

// setActive macht next aktiv; das bisher aktive wird zum Rollback-Ziel.
func (m *module) setActive(r *http.Request, next string) error {
	ctx := r.Context()
	cur, err := m.d.Settings.Get(ctx, keyActive)
	if err != nil || cur == next {
		return err
	}
	if err := m.d.Settings.Set(ctx, keyPrevious, cur); err != nil {
		return err
	}
	return m.d.Settings.Set(ctx, keyActive, next)
}

func (m *module) activate(w http.ResponseWriter, r *http.Request) {
	rf, err := m.installedRef(r)
	if err == nil {
		err = m.setActive(r, rf.String())
	}
	m.done(w, r, err)
}

// builtin schaltet auf das eingebaute Layout des Design-Moduls zurück.
func (m *module) builtin(w http.ResponseWriter, r *http.Request) {
	m.done(w, r, m.setActive(r, ""))
}

// rollback tauscht aktives und vorheriges Theme (ein Klick, umkehrbar).
func (m *module) rollback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	prev, err := m.d.Settings.Get(ctx, keyPrevious)
	if err != nil {
		m.done(w, r, err)
		return
	}
	if prev != "" {
		rf, ok := parseRef(prev)
		if !ok {
			m.done(w, r, inputError("Das vorherige Theme ist unbekannt."))
			return
		}
		if _, ok, err := m.st.get(ctx, rf); err != nil || !ok {
			if err == nil {
				err = inputError("Das vorherige Theme ist nicht mehr installiert.")
			}
			m.done(w, r, err)
			return
		}
	}
	m.done(w, r, m.setActive(r, prev))
}

func (m *module) delete(w http.ResponseWriter, r *http.Request) {
	rf, err := m.installedRef(r)
	if err != nil {
		m.done(w, r, err)
		return
	}
	all, err := m.d.Settings.GetAll(r.Context())
	if err != nil {
		m.done(w, r, err)
		return
	}
	switch rf.String() {
	case all[keyActive]:
		err = inputError("Das aktive Theme kann nicht gelöscht werden. Bitte zuerst ein anderes aktivieren.")
	case all[keyPrevious]:
		err = inputError("Das vorherige Theme wird für den Rollback gebraucht und kann nicht gelöscht werden.")
	default:
		err = m.st.remove(r.Context(), rf)
	}
	m.done(w, r, err)
}

func (m *module) screenshot(w http.ResponseWriter, r *http.Request) {
	rf, ok := parseRef(r.PathValue("id") + "@" + r.PathValue("version"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	i, ok, err := m.st.get(r.Context(), rf)
	if err != nil {
		slog.Error("themes: Screenshot", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	ctype := allowedExt[filepath.Ext(i.Screenshot)]
	if !ok || i.Screenshot == "" || ctype == "" {
		http.NotFound(w, r)
		return
	}
	serveFile(w, r, filepath.Join(m.st.versionDir(rf), i.Screenshot), ctype, "default-src 'none'; sandbox", "private, no-store")
}

// ---------- Upload (themes-upload.js: fetch, CSRF im Header) ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (m *module) upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxZipBytes+64<<10)
	data, err := readZip(r)
	var p *pkg
	if err == nil {
		has := core.Has
		if m.has != nil {
			has = m.has
		}
		p, err = checkZip(data, has, core.Version)
	}
	var i installed
	if err == nil {
		uid, _ := core.CurrentUser(r.Context())
		i, err = m.st.install(r.Context(), p, uid)
	}
	var ie inputError
	switch {
	case errors.As(err, &ie):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": ie.Error()})
	case err != nil:
		slog.Error("themes: Upload", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Das Theme konnte nicht gespeichert werden. Bitte später erneut versuchen."})
	default:
		writeJSON(w, http.StatusCreated, map[string]string{"id": i.ID, "version": i.Version, "name": i.Name})
	}
}

// readZip liest genau eine Datei „file“ aus dem Multipart-Body (als Strom,
// das Limit der Anfrage setzt der Aufrufer per MaxBytesReader).
func readZip(r *http.Request) ([]byte, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, inputError("Ungültige Anfrage – bitte das Theme über die Themes-Seite hochladen.")
	}
	var data []byte
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, tooLarge(err)
		}
		if part.FormName() != "file" {
			continue
		}
		if data != nil {
			return nil, inputError("Bitte genau eine ZIP-Datei hochladen.")
		}
		b, err := io.ReadAll(io.LimitReader(part, maxZipBytes+1))
		if err != nil {
			return nil, tooLarge(err)
		}
		if len(b) > maxZipBytes {
			return nil, inputError("Die ZIP-Datei ist zu groß (höchstens 20 MB).")
		}
		data = b
	}
	if len(data) == 0 {
		return nil, inputError("Bitte eine ZIP-Datei auswählen.")
	}
	return data, nil
}

func tooLarge(err error) error {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		return inputError("Die ZIP-Datei ist zu groß (höchstens 20 MB).")
	}
	return inputError("Die Anfrage ist unvollständig. Bitte erneut versuchen.")
}
