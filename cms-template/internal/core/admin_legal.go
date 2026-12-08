package core

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
)

// Admin-Seite „Rechtliches“ (Session 5.1, nur Admins): Betreiberangaben,
// Pflichtseiten-Register mit Vorlagen und die Shop-Bereitschaftsprüfung.
// Die Seiten selbst bearbeitet der Content-Editor.

type legalRow struct {
	LegalKindInfo
	Assigned bool
	Page     LegalText
}

type legalView struct {
	Disclaimer string
	Op         Operator
	GISA       string
	Forms      []LegalForm
	Countries  []Country
	Error      string
	ErrorField string
	Saved      string // Hinweis nach Redirect
	Shop       bool
	NoPages    bool // kein Modul mit Pflichtseiten (nur Tests)
	OwnImprint bool // eigene veröffentlichte Seite /impressum hat Vorrang
	Issues     []ReadinessIssue
	ReadyErr   bool
	Rows       []legalRow
	Candidates []PageOption
	SiteURL    string
}

// legalSaved: Meldungen nach Redirect (?gespeichert=…).
var legalSaved = map[string]string{
	"betreiber": "Die Betreiberangaben sind gespeichert.",
	"register":  "Die Zuordnung ist gespeichert.",
}

func (a *Admin) legal(w http.ResponseWriter, r *http.Request) {
	a.renderLegal(w, r, http.StatusOK, legalView{Saved: legalSaved[r.URL.Query().Get("gespeichert")]}, nil)
}

// renderLegal ergänzt v; form ≠ nil: Eingaben statt gespeicherter Angaben zeigen.
func (a *Admin) renderLegal(w http.ResponseWriter, r *http.Request, status int, v legalView, form *Operator) {
	ctx := r.Context()
	v.Disclaimer, v.Forms, v.Countries, v.Shop = LegalDisclaimer, LegalForms, Countries, ShopActive(a.mods)
	fail := func(err error) {
		slog.Error("admin: Rechtliches", "err", err)
		status, v.Error = http.StatusInternalServerError, msgInternal
	}
	op, err := LoadOperator(ctx, a.settings)
	if err != nil {
		fail(err)
	}
	if form != nil {
		op = *form
	} else if v.GISA, err = a.settings.Get(ctx, KeySiteGISA); err != nil {
		fail(err)
	}
	v.Op = op
	if v.SiteURL, err = a.settings.Get(ctx, KeySiteURL); err != nil {
		fail(err)
	}
	lp := FindLegalPages(a.mods)
	v.NoPages = lp == nil
	if lp != nil {
		for _, k := range LegalKinds {
			if k.Shop && !v.Shop {
				continue
			}
			t, ok, err := lp.LegalPage(ctx, k.Kind)
			if err != nil {
				fail(err)
				break
			}
			v.Rows = append(v.Rows, legalRow{LegalKindInfo: k, Assigned: ok, Page: t})
		}
		if v.Candidates, err = lp.LegalCandidates(ctx); err != nil {
			fail(err)
		}
		if v.OwnImprint, err = lp.HasPage(ctx, strings.TrimPrefix(PathImprint, "/")); err != nil {
			fail(err)
		}
	}
	// Bereitschaft: mit Shop die echte Prüfung, sonst nur Hinweise.
	saved, err := LoadOperator(ctx, a.settings)
	if err == nil {
		if v.Shop {
			_, v.Issues, err = Readiness(ctx, Deps{Settings: a.settings, Modules: a.mods})
		} else {
			v.Issues = OperatorGaps(saved, false)
			var gaps []ReadinessIssue
			gaps, err = LegalGaps(ctx, lp, false)
			v.Issues = append(v.Issues, gaps...)
		}
	}
	if err != nil {
		slog.Error("admin: Bereitschaftsprüfung", "err", err)
		v.ReadyErr = true
	}
	a.Render(w, r, status, AdminPage{Title: "Rechtliches", Template: "core/legal.html", Data: v})
}

func (a *Admin) saveOperator(w http.ResponseWriter, r *http.Request) {
	in := Operator{
		Name: r.PostFormValue("name"), LegalForm: r.PostFormValue("legal_form"), Street: r.PostFormValue("street"),
		Zip: r.PostFormValue("zip"), City: r.PostFormValue("city"), Country: r.PostFormValue("country"),
		Phone: r.PostFormValue("phone"), Email: r.PostFormValue("email"), RegisterNo: r.PostFormValue("register_no"),
		RegisterCourt: r.PostFormValue("register_court"), VATID: r.PostFormValue("vat_id"), Chamber: r.PostFormValue("chamber"),
		Authority: r.PostFormValue("authority"), ProfessionLaw: r.PostFormValue("profession_law"), Purpose: r.PostFormValue("purpose"),
		MediaOwner: r.PostFormValue("media_owner"), EditorialLine: r.PostFormValue("editorial_line"),
		ADR: r.PostFormValue("adr"), ADRBody: r.PostFormValue("adr_body"), ComplaintEmail: r.PostFormValue("complaint_email"),
		SmallBusiness: r.PostFormValue("small_business") == "1", MicroEnterprise: r.PostFormValue("micro_enterprise") == "1",
	}
	gisa := strings.TrimSpace(r.PostFormValue("gisa"))
	bad := func(field, msg string) {
		a.renderLegal(w, r, http.StatusBadRequest, legalView{Error: msg, ErrorField: field, GISA: gisa}, &in)
	}
	if gisa != "" && !reGISA.MatchString(gisa) {
		bad("gisa", "Die GISA-Zahl besteht nur aus Ziffern.")
		return
	}
	// Kleinunternehmer und OSS schließen sich aus (entschieden 08.12.2026):
	// Über der EU-Lieferschwelle gilt die Befreiung im Bestimmungsland nicht.
	if in.SmallBusiness {
		oss, err := a.settings.Get(r.Context(), KeyShopOSS)
		if err != nil {
			slog.Error("admin: OSS", "err", err)
			bad("", msgInternal)
			return
		}
		if oss == "1" {
			bad("small_business", "Kleinunternehmerregelung und OSS schließen sich aus. Bitte zuerst unter Shop · Steuern OSS ausschalten und mit der Steuerberatung klären.")
			return
		}
	}
	if _, err := CheckOperator(in); err != nil {
		var oe *OperatorError
		if errors.As(err, &oe) {
			bad(oe.Field, oe.Msg)
			return
		}
		bad("", msgInternal)
		return
	}
	if _, err := SaveOperator(r.Context(), a.settings, in); err != nil {
		slog.Error("admin: Betreiberangaben", "err", err)
		a.renderLegal(w, r, http.StatusInternalServerError, legalView{Error: msgInternal, GISA: gisa}, &in)
		return
	}
	if err := a.settings.Set(r.Context(), KeySiteGISA, gisa); err != nil {
		slog.Error("admin: GISA", "err", err)
		a.renderLegal(w, r, http.StatusInternalServerError, legalView{Error: msgInternal, GISA: gisa}, &in)
		return
	}
	http.Redirect(w, r, PathLegal+"?gespeichert=betreiber#betreiber", http.StatusSeeOther)
}

// legalKindFromForm: Art aus dem Formular; Shop-Arten nur mit Shop.
func (a *Admin) legalKindFromForm(r *http.Request) (LegalKindInfo, LegalPages, bool) {
	k, ok := LegalKindByID(r.PostFormValue("kind"))
	lp := FindLegalPages(a.mods)
	return k, lp, ok && lp != nil && (!k.Shop || ShopActive(a.mods))
}

func (a *Admin) assignLegal(w http.ResponseWriter, r *http.Request) {
	k, lp, ok := a.legalKindFromForm(r)
	if !ok {
		a.renderLegal(w, r, http.StatusBadRequest, legalView{Error: "Unbekannte Art von Pflichtseite."}, nil)
		return
	}
	id, err := strconv.ParseInt(r.PostFormValue("page_id"), 10, 64)
	if err != nil || id < 0 {
		id = -1
	}
	if id >= 0 {
		err = lp.AssignLegal(r.Context(), k.Kind, id)
	}
	var um UserMessager
	switch {
	case id < 0:
		a.renderLegal(w, r, http.StatusBadRequest, legalView{Error: "Die gewählte Seite gibt es nicht (mehr)."}, nil)
		return
	case errors.As(err, &um):
		a.renderLegal(w, r, http.StatusBadRequest, legalView{Error: um.UserMessage()}, nil)
		return
	case err != nil:
		slog.Error("admin: Pflichtseite zuordnen", "err", err)
		a.renderLegal(w, r, http.StatusInternalServerError, legalView{Error: msgInternal}, nil)
		return
	}
	http.Redirect(w, r, PathLegal+"?gespeichert=register#register", http.StatusSeeOther)
}

// UserMessager ist ein Fehler mit Meldung für den Nutzer (z. B. Eingabefehler
// eines Moduls); alle anderen Fehler erscheinen als „Interner Fehler“.
type UserMessager interface{ UserMessage() string }

func (a *Admin) createLegal(w http.ResponseWriter, r *http.Request) {
	k, lp, ok := a.legalKindFromForm(r)
	if !ok {
		a.renderLegal(w, r, http.StatusBadRequest, legalView{Error: "Unbekannte Art von Pflichtseite."}, nil)
		return
	}
	ctx := r.Context()
	op, err := LoadOperator(ctx, a.settings)
	var siteURL string
	if err == nil {
		siteURL, err = a.settings.Get(ctx, KeySiteURL)
	}
	if err != nil {
		slog.Error("admin: Vorlage", "err", err)
		a.renderLegal(w, r, http.StatusInternalServerError, legalView{Error: msgInternal}, nil)
		return
	}
	o := TemplateOptions{Goods: r.PostFormValue("goods") == "1", Digital: r.PostFormValue("digital") == "1",
		Service: r.PostFormValue("service") == "1", CustomerPaysReturn: r.PostFormValue("return_costs") == "customer"}
	if o.WithdrawURL = AbsoluteURL(siteURL, PathWithdraw); o.WithdrawURL == "" {
		o.WithdrawURL = PathWithdraw
	}
	if k.Kind == LegalWithdrawal {
		if !o.Goods && !o.Digital && !o.Service {
			a.renderLegal(w, r, http.StatusBadRequest, legalView{Error: "Bitte mindestens eine Produktart wählen (Waren, Downloads, Dienstleistungen)."}, nil)
			return
		}
		if rc := r.PostFormValue("return_costs"); o.Goods && rc != "us" && rc != "customer" {
			a.renderLegal(w, r, http.StatusBadRequest, legalView{Error: "Bitte angeben, wer die Kosten der Rücksendung trägt."}, nil)
			return
		}
	}
	author, _ := CurrentUser(ctx)
	id, err := lp.CreateLegal(ctx, k.Kind, k.Title, LegalTemplate(k.Kind, op, o), author)
	if err != nil {
		slog.Error("admin: Vorlage anlegen", "kind", k.Kind, "err", err)
		a.renderLegal(w, r, http.StatusInternalServerError, legalView{Error: msgInternal}, nil)
		return
	}
	http.Redirect(w, r, "/admin/content/pages/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}
