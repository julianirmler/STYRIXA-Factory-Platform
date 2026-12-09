package core

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Abnahme Session 5.9: Admin „Datenschutz“ (R-DSG-2/3).

type dataModule struct {
	plainModule
	blockers  []string
	anonymize int
	email     string
}

func (m *dataModule) PersonalData(_ context.Context, email string) (any, error) {
	if NormEmail(email) != "kunde@example.at" {
		return nil, nil
	}
	return map[string]string{"bestellung": "STX-1", "name": "Anna Muster"}, nil
}

func (m *dataModule) AnonymizeBlockers(context.Context, string) ([]string, error) {
	return m.blockers, nil
}

func (m *dataModule) Anonymize(_ context.Context, email string, _ time.Time) (AnonymizeReport, error) {
	m.anonymize++
	m.email = email
	return AnonymizeReport{Done: []string{"1 Bestellung anonymisiert"}, Kept: []string{"1 Rechnung (BAO)"}}, nil
}

func (m *dataModule) PrivacySnippets(_ context.Context, region string) []PrivacySnippet {
	return []PrivacySnippet{{Title: "Testdienst", Text: "Baustein für " + region}}
}

func TestR_DSG_2_PrivacyAdminSnippets(t *testing.T) {
	dm := &dataModule{plainModule: plainModule{"daten"}}
	e := newAuthEnv(t, dm, newLegalModule())
	_ = SettingsStore{DB: e.db}.Set(context.Background(), KeySiteRegion, "de-DE")
	tok := e.login(t, reqOpt{})
	b := e.req("GET", PathPrivacy, nil, reqOpt{cookie: tok}).Body.String()
	for _, want := range []string{LegalDisclaimer, "Technisch notwendige Cookies", "§ 25 TDDDG", "Testdienst", "Baustein für de-DE",
		`<a href="/admin/datenschutz" aria-current="page">`, "Auskunft herunterladen", "Daten anonymisieren"} {
		if !strings.Contains(b, want) {
			t.Errorf("Datenschutz-Seite ohne %q", want)
		}
	}
	if !strings.Contains(e.req("GET", PathLegal, nil, reqOpt{cookie: tok}).Body.String(), `href="/admin/datenschutz#snippets-h"`) {
		t.Error("Rechtliches verweist nicht auf die Bausteine")
	}
}

func TestR_DSG_3_AdminExport(t *testing.T) {
	dm := &dataModule{plainModule: plainModule{"daten"}}
	e := newAuthEnv(t, dm)
	tok := e.login(t, reqOpt{})
	csrf := e.csrf(t, tok)
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(old)

	w := e.req("POST", "/admin/datenschutz/auskunft", url.Values{"csrf": {csrf}, "email": {"Kunde@example.at"}}, reqOpt{cookie: tok})
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment;") ||
		w.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("Export: %d %v", w.Code, w.Header())
	}
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["email"] != "Kunde@example.at" || got["daten"] == nil || got["erstellt"] == nil {
		t.Errorf("Export: %v", got)
	}
	if strings.Contains(strings.ToLower(logs.String()), "kunde@example.at") {
		t.Errorf("E-Mail im Log: %s", logs.String())
	}
	// Ungültige Adresse: Formular mit Fehler, kein Download.
	w = e.req("POST", "/admin/datenschutz/auskunft", url.Values{"csrf": {csrf}, "email": {"kein mail"}}, reqOpt{cookie: tok})
	if w.Code != 422 || !strings.Contains(w.Body.String(), `aria-invalid="true" aria-describedby="privacy-error"`) {
		t.Errorf("ungültig: %d", w.Code)
	}
}

func TestR_DSG_3_AdminAnonymize(t *testing.T) {
	dm := &dataModule{plainModule: plainModule{"daten"}, blockers: []string{"Bestellung STX-1 ist noch nicht versendet."}}
	e := newAuthEnv(t, dm)
	tok := e.login(t, reqOpt{})
	csrf := e.csrf(t, tok)
	post := func(email, confirm string) (int, string) {
		w := e.req("POST", "/admin/datenschutz/anonymisieren", url.Values{"csrf": {csrf}, "email": {email}, "confirm": {confirm}}, reqOpt{cookie: tok})
		return w.Code, w.Body.String()
	}
	if code, _ := post("kunde@example.at", "kunde@example.com"); code != 422 || dm.anonymize != 0 {
		t.Errorf("ohne Bestätigung: %d", code)
	}
	code, b := post("kunde@example.at", "KUNDE@example.at")
	if code != 409 || !strings.Contains(b, "noch nicht versendet") || dm.anonymize != 0 {
		t.Errorf("gesperrt: %d %d", code, dm.anonymize)
	}
	dm.blockers = nil
	if _, err := CreateInvitedUser(context.Background(), e.db, "kunde@example.at", RoleCustomer); err != nil {
		t.Fatal(err)
	}
	code, b = post("kunde@example.at", "kunde@example.at")
	if code != 200 || dm.anonymize != 1 || !strings.Contains(b, "1 Bestellung anonymisiert") || !strings.Contains(b, "1 Rechnung (BAO)") ||
		!strings.Contains(b, "Kundenkonto gelöscht") {
		t.Errorf("anonymisiert: %d %s", code, b)
	}
	if strings.Contains(b, `value="kunde@example.at"`) {
		t.Error("Adresse bleibt nach Erfolg im Formular")
	}
	// Mitarbeiterkonten löscht die Anonymisierung nie.
	code, b = post(testEmail, testEmail)
	if code != 200 || !strings.Contains(b, "Mitarbeiterkonto") {
		t.Errorf("Mitarbeiter: %d", code)
	}
	var n int
	_ = e.db.QueryRow(`SELECT count(*) FROM core_users WHERE email = ?`, testEmail).Scan(&n)
	if n != 1 {
		t.Error("Mitarbeiterkonto gelöscht")
	}
}
