package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// Datenschutz (Session 5.9, R-DSG-2/3): Auskunft (JSON-Export) und
// Anonymisierung zu einer E-Mail-Adresse sowie Textbausteine für die
// Datenschutzerklärung. Module melden ihre Daten über PersonalData und ihre
// Bausteine über PrivacySnippets; die Admin-Seite kennt keine Module beim Namen.

const PathPrivacy = "/admin/datenschutz"

// Aktionen im Protokoll (ohne E-Mail-Adresse).
const (
	ActPrivacyExport    = "privacy_export"
	ActPrivacyAnonymize = "privacy_anonymize"
)

// PersonalData implementiert ein Modul, das personenbezogene Daten speichert.
// email wird ohne Beachtung der Groß-/Kleinschreibung verglichen.
type PersonalData interface {
	// PersonalData liefert alle Daten zur Adresse (JSON-serialisierbar,
	// nil = keine).
	PersonalData(ctx context.Context, email string) (any, error)
	// AnonymizeBlockers nennt Gründe, die eine Anonymisierung gerade
	// verhindern (z. B. offene Bestellungen). Leer = möglich.
	AnonymizeBlockers(ctx context.Context, email string) ([]string, error)
	// Anonymize ersetzt bzw. löscht die Daten. Was gesetzlich aufbewahrt
	// werden muss, bleibt und steht in Kept.
	Anonymize(ctx context.Context, email string, now time.Time) (AnonymizeReport, error)
}

// AnonymizeReport ist das Ergebnis eines Moduls.
type AnonymizeReport struct {
	Done []string // z. B. „3 Bestellungen anonymisiert“
	Kept []string // z. B. „2 Rechnungen bleiben bis Ende 2033 (BAO)“
}

// PrivacySnippet ist ein Textbaustein für die Datenschutzerklärung.
type PrivacySnippet struct {
	Title string
	Text  string
}

// PrivacySnippets implementiert ein Modul mit Bausteinen. region wie
// site.region (de-AT | de-DE | de-CH).
type PrivacySnippets interface {
	PrivacySnippets(ctx context.Context, region string) []PrivacySnippet
}

// NormEmail: Vergleichsform einer Adresse.
func NormEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// DeviceLaw ist die Rechtsgrundlage für das Speichern auf dem Gerät je Region.
func DeviceLaw(region string) string {
	switch region {
	case "de-DE":
		return "§ 25 TDDDG"
	case "de-CH":
		return "Art. 45c FMG"
	}
	return "§ 165 Abs. 3 TKG 2021"
}

// coreSnippets: technisch notwendige Cookies des Kerns.
func coreSnippets(region string, accounts bool) []PrivacySnippet {
	text := `Technisch notwendige Cookies

Wir setzen nur Cookies, die für den Betrieb der Website technisch notwendig sind. Sie entstehen erst, wenn Sie eine Funktion nutzen, die sie braucht, und enthalten keine Angaben zu Ihrer Person:
– „stx_csrf“: Schutz von Formularen vor Missbrauch (bis zum Schließen des Browsers)`
	if accounts {
		text += `
– „stx_konto“: hält Sie in Ihrem Kundenkonto angemeldet (bis zur Abmeldung, höchstens 30 Tage)`
	}
	text += `

Rechtsgrundlage: ` + DeviceLaw(region) + ` (technisch notwendig, keine Einwilligung erforderlich) und unser berechtigtes Interesse an einer sicheren Website (Art. 6 Abs. 1 lit. f DSGVO).`
	return []PrivacySnippet{{Title: "Technisch notwendige Cookies", Text: text}}
}

// CollectPrivacySnippets: Kern zuerst, dann die Module.
func CollectPrivacySnippets(ctx context.Context, mods []Module, region string) []PrivacySnippet {
	out := coreSnippets(region, CustomerAccountsOn(mods))
	for _, m := range mods {
		if ps, ok := m.(PrivacySnippets); ok {
			out = append(out, ps.PrivacySnippets(ctx, region)...)
		}
	}
	return out
}

// ---- Kern-Daten: Konto in core_users ----

type accountData struct {
	Rolle    string `json:"rolle"`
	Angelegt string `json:"angelegt"`
	Sessions int    `json:"aktive_sitzungen"`
}

func corePersonalData(ctx context.Context, db *sql.DB, email string) (any, error) {
	var a accountData
	var id int64
	err := db.QueryRowContext(ctx, `SELECT id, role, created_at FROM core_users WHERE email = ?`, email).Scan(&id, &a.Rolle, &a.Angelegt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a.Rolle = RoleLabel(a.Rolle)
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM core_sessions WHERE user_id = ?`, id).Scan(&a.Sessions); err != nil {
		return nil, err
	}
	return a, nil
}

// ExportPersonalData sammelt die Auskunft zu email.
func ExportPersonalData(ctx context.Context, db *sql.DB, mods []Module, email string, now time.Time) (map[string]any, error) {
	out := map[string]any{
		"email":    email,
		"erstellt": now.UTC().Format(time.RFC3339),
		"hinweis":  "Auskunft nach Art. 15 DSGVO: alle in diesem CMS zu dieser E-Mail-Adresse gespeicherten Daten. Daten bei Zahlungs- und Versanddienstleistern sind dort anzufragen.",
	}
	acc, err := corePersonalData(ctx, db, email)
	if err != nil {
		return nil, err
	}
	if acc != nil {
		out["konto"] = acc
	}
	for _, m := range mods {
		pd, ok := m.(PersonalData)
		if !ok {
			continue
		}
		v, err := pd.PersonalData(ctx, email)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", m.ID(), err)
		}
		if v != nil {
			out[m.ID()] = v
		}
	}
	return out, nil
}

// AnonymizeResult ist das Gesamtergebnis.
type AnonymizeResult struct {
	Blockers []string
	Done     []string
	Kept     []string
}

// AnonymizePersonalData prüft zuerst alle Blocker; gibt es welche, ändert
// sich nichts. Sonst anonymisiert jedes Modul seine Daten, danach löscht der
// Kern ein Kundenkonto (Mitarbeiterkonten bleiben, Hinweis).
func AnonymizePersonalData(ctx context.Context, db *sql.DB, mods []Module, email string, now time.Time) (AnonymizeResult, error) {
	var res AnonymizeResult
	for _, m := range mods {
		pd, ok := m.(PersonalData)
		if !ok {
			continue
		}
		b, err := pd.AnonymizeBlockers(ctx, email)
		if err != nil {
			return res, fmt.Errorf("%s: %w", m.ID(), err)
		}
		res.Blockers = append(res.Blockers, b...)
	}
	if len(res.Blockers) > 0 {
		return res, nil
	}
	for _, m := range mods {
		pd, ok := m.(PersonalData)
		if !ok {
			continue
		}
		rep, err := pd.Anonymize(ctx, email, now)
		if err != nil {
			return res, fmt.Errorf("%s: %w", m.ID(), err)
		}
		res.Done = append(res.Done, rep.Done...)
		res.Kept = append(res.Kept, rep.Kept...)
	}
	id, role, ok, err := CustomerByEmail(ctx, db, email)
	if err != nil {
		return res, err
	}
	switch {
	case ok && role == RoleCustomer:
		if err := DeleteCustomer(ctx, db, id); err != nil {
			return res, err
		}
		res.Done = append(res.Done, "Kundenkonto gelöscht")
	case ok:
		res.Kept = append(res.Kept, "Mitarbeiterkonto ("+RoleLabel(role)+") bleibt – bei Bedarf unter „Benutzer“ entfernen")
	}
	return res, nil
}

// ---- Admin-Seite ----

type privacyView struct {
	Disclaimer string
	Email      string
	Error      string
	Result     *AnonymizeResult
	Snippets   []PrivacySnippet
}

func (a *Admin) privacy(w http.ResponseWriter, r *http.Request) {
	a.renderPrivacy(w, r, http.StatusOK, privacyView{})
}

func (a *Admin) renderPrivacy(w http.ResponseWriter, r *http.Request, status int, v privacyView) {
	region, err := a.settings.Get(r.Context(), KeySiteRegion)
	if err != nil {
		slog.Error("admin: Datenschutz", "err", err)
	}
	v.Disclaimer = LegalDisclaimer
	v.Snippets = CollectPrivacySnippets(r.Context(), a.mods, region)
	a.Render(w, r, status, AdminPage{Title: "Datenschutz", Template: "core/privacy.html", Data: v})
}

func (a *Admin) privacyEmail(w http.ResponseWriter, r *http.Request) (string, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	email := strings.TrimSpace(r.PostFormValue("email"))
	if !ValidEmail(email) {
		a.renderPrivacy(w, r, http.StatusUnprocessableEntity, privacyView{Email: email, Error: "Bitte eine gültige E-Mail-Adresse angeben."})
		return "", false
	}
	return email, true
}

// privacyExport liefert die Auskunft als JSON-Datei. Die Adresse steht nur im
// POST-Body, nie in URL oder Log.
func (a *Admin) privacyExport(w http.ResponseWriter, r *http.Request) {
	email, ok := a.privacyEmail(w, r)
	if !ok {
		return
	}
	now := time.Now()
	data, err := ExportPersonalData(r.Context(), a.db, a.mods, email, now)
	if err != nil {
		slog.Error("admin: Auskunft", "err", err)
		a.renderPrivacy(w, r, http.StatusInternalServerError, privacyView{Email: email, Error: msgInternal})
		return
	}
	b, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		slog.Error("admin: Auskunft", "err", err)
		http.Error(w, msgInternal, http.StatusInternalServerError)
		return
	}
	if uid, ok := CurrentUser(r.Context()); ok {
		LogActivity(r.Context(), a.mods, uid, ActPrivacyExport, "")
	}
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", `attachment; filename="auskunft-`+now.Format("2006-01-02")+`.json"`)
	_, _ = w.Write(b)
}

func (a *Admin) privacyAnonymize(w http.ResponseWriter, r *http.Request) {
	email, ok := a.privacyEmail(w, r)
	if !ok {
		return
	}
	if NormEmail(r.PostFormValue("confirm")) != NormEmail(email) {
		a.renderPrivacy(w, r, http.StatusUnprocessableEntity, privacyView{Email: email,
			Error: "Zur Bestätigung bitte die E-Mail-Adresse ein zweites Mal genau gleich eingeben."})
		return
	}
	res, err := AnonymizePersonalData(r.Context(), a.db, a.mods, email, time.Now())
	if err != nil {
		slog.Error("admin: Anonymisierung", "err", err)
		a.renderPrivacy(w, r, http.StatusInternalServerError, privacyView{Email: email, Error: msgInternal})
		return
	}
	if len(res.Blockers) == 0 {
		if uid, ok := CurrentUser(r.Context()); ok {
			LogActivity(r.Context(), a.mods, uid, ActPrivacyAnonymize, "")
		}
		email = ""
	}
	status := http.StatusOK
	if len(res.Blockers) > 0 {
		status = http.StatusConflict
	}
	a.renderPrivacy(w, r, status, privacyView{Email: email, Result: &res})
}
