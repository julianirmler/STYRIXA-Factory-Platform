package design

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

const (
	msgInternal    = "Interner Fehler. Bitte später erneut versuchen."
	maxUploadBytes = maxFontBytes + 64<<10 // Datei + Formularfelder
)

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

type colorField struct{ Key, Label, Value string }
type option struct {
	ID, Label, Hint string
	Selected        bool
}

type homeView struct {
	Error     string
	Templates []option
	Colors    []colorField
	Fonts     []font
	Heading   []option
	Body      []option
	Radius    string
	Space     string
	Container string
	Logo      logo
	LogoURL   string
	Legal     string
	Theme     string // Name des aktiven hochgeladenen Themes; leer = Vorlagen
	ThemeSet  bool   // eigene Tokens für dieses Theme gespeichert (Zurücksetzen möglich)

	headingCur, bodyCur string // gewählte Schriften (nach Fehler: Eingabe)
}

// render zeigt die Seite; edit überschreibt Formularwerte nach einem Fehler.
func (m *module) render(w http.ResponseWriter, r *http.Request, status int, errMsg string, edit func(*homeView)) {
	ctx := r.Context()
	all, err := m.d.Settings.GetAll(ctx)
	var fonts []font
	if err == nil {
		fonts, err = m.st.fonts(ctx)
	}
	if err != nil {
		slog.Error("design: Admin", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	th := m.theme(ctx)
	t := loadTokens(all[keyTokens], families(fonts), th)
	_, set := parseSets(all[keyTokens])[th.ID]
	v := homeView{Error: errMsg, Fonts: fonts, Radius: t.Radius, Space: t.Space, Container: t.Container,
		headingCur: t.Heading, bodyCur: t.Body, Theme: th.Name, ThemeSet: set && th.ID != ""}
	tmpl := all[keyTemplate]
	if !validTemplate(tmpl) {
		tmpl = layoutTemplates[0].ID
	}
	for _, lt := range layoutTemplates {
		v.Templates = append(v.Templates, option{lt.ID, lt.Label, lt.Hint, lt.ID == tmpl})
	}
	for _, c := range colorKeys {
		v.Colors = append(v.Colors, colorField{c.Key, c.Label, t.Colors[c.Key]})
	}
	if edit != nil {
		edit(&v)
	}
	sel := func(cur string, heading bool) []option {
		var out []option
		if s := th.stack(heading); s != "" {
			out = append(out, option{ID: themeFont, Label: "Schrift des Themes (" + s + ")", Selected: cur == themeFont})
		}
		for _, s := range systemFonts {
			out = append(out, option{ID: s.ID, Label: s.Label, Selected: s.ID == cur})
		}
		for _, f := range families(fonts) {
			out = append(out, option{ID: f, Label: f + " (hochgeladen)", Selected: f == cur})
		}
		return out
	}
	v.Heading, v.Body = sel(v.headingCur, true), sel(v.bodyCur, false)
	v.Logo = parseLogo(all[keyLogo])
	v.LogoURL = v.Logo.URL()
	if v.Legal == "" {
		var lines []string
		for _, l := range parseLegal(all[keyLegal]) {
			lines = append(lines, l.Title+" | "+l.URL)
		}
		v.Legal = strings.Join(lines, "\n")
	}
	m.d.Admin.Render(w, r, status, core.AdminPage{Title: "Design", Template: "design/home.html", Data: v})
}

func (m *module) home(w http.ResponseWriter, r *http.Request) { m.render(w, r, http.StatusOK, "", nil) }

// done schließt ein Formular ab: zurück zur Seite oder Meldung mit den Eingaben.
func (m *module) done(w http.ResponseWriter, r *http.Request, err error, edit func(*homeView)) {
	if err == nil {
		http.Redirect(w, r, "/admin/design", http.StatusSeeOther)
		return
	}
	var ie inputError
	if errors.As(err, &ie) {
		m.render(w, r, http.StatusBadRequest, ie.Error(), edit)
		return
	}
	slog.Error("design: Speichern", "err", err)
	m.render(w, r, http.StatusInternalServerError, msgInternal, edit)
}

func (m *module) saveTemplate(w http.ResponseWriter, r *http.Request) {
	id := r.PostFormValue("template")
	var err error = inputError("Bitte eine Vorlage wählen.")
	if validTemplate(id) {
		err = m.d.Settings.Set(r.Context(), keyTemplate, id)
	}
	m.done(w, r, err, nil)
}

func (m *module) saveTokens(w http.ResponseWriter, r *http.Request) {
	in := Tokens{Colors: map[string]string{}, Heading: r.PostFormValue("heading"), Body: r.PostFormValue("body"),
		Radius: r.PostFormValue("radius"), Space: r.PostFormValue("space"), Container: r.PostFormValue("container")}
	for _, c := range colorKeys {
		in.Colors[c.Key] = r.PostFormValue("color-" + c.Key)
	}
	th := m.theme(r.Context())
	fonts, err := m.st.fonts(r.Context())
	var raw string
	if err == nil {
		raw, err = m.d.Settings.Get(r.Context(), keyTokens)
	}
	if err == nil {
		var t Tokens
		if t, err = checkTokens(in, families(fonts), th); err == nil {
			sets := parseSets(raw)
			sets[th.ID] = t
			err = m.d.Settings.Set(r.Context(), keyTokens, sets.String())
		}
	}
	m.done(w, r, err, func(v *homeView) {
		for i := range v.Colors {
			v.Colors[i].Value = in.Colors[v.Colors[i].Key]
		}
		v.Radius, v.Space, v.Container = in.Radius, in.Space, in.Container
		v.headingCur, v.bodyCur = in.Heading, in.Body
	})
}

// resetTokens löscht die eigenen Tokens des aktiven Themes: danach gelten die
// Werte aus theme.json (bzw. ohne Theme der Standard).
func (m *module) resetTokens(w http.ResponseWriter, r *http.Request) {
	th := m.theme(r.Context())
	raw, err := m.d.Settings.Get(r.Context(), keyTokens)
	if err == nil {
		sets := parseSets(raw)
		delete(sets, th.ID)
		err = m.d.Settings.Set(r.Context(), keyTokens, sets.String())
	}
	m.done(w, r, err, nil)
}

func (m *module) saveLegal(w http.ResponseWriter, r *http.Request) {
	in := r.PostFormValue("legal")
	ls, err := checkLegal(in)
	if err == nil {
		b, _ := json.Marshal(ls)
		err = m.d.Settings.Set(r.Context(), keyLegal, string(b))
	}
	m.done(w, r, err, func(v *homeView) { v.Legal = in })
}

func (m *module) deleteFont(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	all, err := m.d.Settings.GetAll(r.Context())
	if err == nil {
		// Schriften, die irgendein Theme (oder die Vorlage) verwendet.
		inUse := map[string]bool{}
		for _, t := range parseSets(all[keyTokens]) {
			inUse[t.Heading], inUse[t.Body] = true, true
		}
		err = m.st.deleteFont(r.Context(), id, inUse)
	}
	m.done(w, r, err, nil)
}

func (m *module) deleteLogo(w http.ResponseWriter, r *http.Request) {
	raw, err := m.d.Settings.Get(r.Context(), keyLogo)
	if err == nil {
		err = m.d.Settings.Set(r.Context(), keyLogo, "")
	}
	if err == nil {
		m.removeLogoFile(parseLogo(raw))
	}
	m.done(w, r, err, nil)
}

func (m *module) removeLogoFile(l logo) {
	if !keyRE.MatchString(l.Key) {
		return
	}
	if err := os.Remove(filepath.Join(m.st.logoDir(), l.Key+".png")); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("design: altes Logo nicht gelöscht", "err", err)
	}
}

// ---------- Uploads (design-upload.js: fetch, CSRF im Header) ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func uploadError(w http.ResponseWriter, err error) {
	var ie inputError
	if errors.As(err, &ie) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": ie.Error()})
		return
	}
	slog.Error("design: Upload", "err", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Die Datei konnte nicht gespeichert werden. Bitte später erneut versuchen."})
}

// readUpload liest den Multipart-Body als Strom: genau eine Datei „file“
// (höchstens limit Bytes) und kurze Textfelder. Das Limit der ganzen Anfrage
// setzt der Aufrufer vorher per MaxBytesReader.
func readUpload(r *http.Request, limit int) (data []byte, fields map[string]string, err error) {
	fields = map[string]string{}
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, nil, inputError("Ungültige Anfrage – bitte die Datei über die Design-Seite hochladen.")
	}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, tooLarge(err)
		}
		if part.FormName() == "file" {
			if data != nil {
				return nil, nil, inputError("Bitte genau eine Datei hochladen.")
			}
			b, err := io.ReadAll(io.LimitReader(part, int64(limit)+1))
			if err != nil {
				return nil, nil, tooLarge(err)
			}
			if len(b) > limit {
				return nil, nil, inputError(fmt.Sprintf("Die Datei ist zu groß (höchstens %s).", formatLimit(limit)))
			}
			data = b
			continue
		}
		b, err := io.ReadAll(io.LimitReader(part, 257))
		if err != nil {
			return nil, nil, tooLarge(err)
		}
		if len(b) > 256 {
			return nil, nil, inputError("Ein Eingabefeld ist zu lang.")
		}
		fields[part.FormName()] = string(b)
	}
	if len(data) == 0 {
		return nil, nil, inputError("Bitte eine Datei auswählen.")
	}
	return data, fields, nil
}

func tooLarge(err error) error {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		return inputError("Die Anfrage ist zu groß.")
	}
	return inputError("Die Anfrage ist unvollständig. Bitte erneut versuchen.")
}

func formatLimit(n int) string {
	if n >= 1<<20 {
		return fmt.Sprintf("%d MB", n>>20)
	}
	return fmt.Sprintf("%d KB", n>>10)
}

func (m *module) uploadFont(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	data, fields, err := readUpload(r, maxFontBytes)
	if err != nil {
		uploadError(w, err)
		return
	}
	if !isWOFF2(data) {
		uploadError(w, inputError("Nur WOFF2-Schriftdateien sind erlaubt (Endung .woff2)."))
		return
	}
	family, weight, style, err := checkFontMeta(fields["family"], fields["weight"], fields["style"])
	if err != nil {
		uploadError(w, err)
		return
	}
	uid, _ := core.CurrentUser(r.Context())
	f, err := m.st.addFont(r.Context(), family, weight, style, data, uid)
	if err != nil {
		uploadError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": f.ID, "family": f.Family, "url": f.URL()})
}

func (m *module) uploadLogo(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxLogoBytes+16<<10)
	data, _, err := readUpload(r, maxLogoBytes)
	if err != nil {
		uploadError(w, err)
		return
	}
	wd, ht, err := checkPNG(data)
	if err != nil {
		uploadError(w, err)
		return
	}
	l := logo{Key: newKey(), Width: wd, Height: ht}
	p := filepath.Join(m.st.logoDir(), l.Key+".png")
	if err := writeAtomic(p, data); err != nil {
		uploadError(w, err)
		return
	}
	old, err := m.d.Settings.Get(r.Context(), keyLogo)
	if err == nil {
		b, _ := json.Marshal(l)
		err = m.d.Settings.Set(r.Context(), keyLogo, string(b))
	}
	if err != nil {
		os.Remove(p)
		uploadError(w, err)
		return
	}
	m.removeLogoFile(parseLogo(old))
	writeJSON(w, http.StatusCreated, map[string]any{"url": l.URL(), "width": wd, "height": ht})
}
