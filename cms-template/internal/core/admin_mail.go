package core

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
)

// E-Mail-Versand (Session 5.6) auf der Admin-Seite „Website“: SMTP-Zugang für
// Passwort-Mails, Einladungen und die Bestellbestätigung des Shops. Das
// Passwort wird nie angezeigt und nie geloggt; leer lassen = unverändert.

type mailView struct {
	Host, Port, User, From string
	HasPassword, Ready     bool
	Error, Notice          string
}

var hostRe = siteHost // gleiche Regel wie für die Adresse der Website

func (a *Admin) loadMailView(ctx context.Context) (mailView, error) {
	var v mailView
	for _, kv := range []struct {
		key string
		dst *string
	}{{KeySMTPHost, &v.Host}, {KeySMTPPort, &v.Port}, {KeySMTPUser, &v.User}, {KeyMailFrom, &v.From}} {
		s, err := a.settings.Get(ctx, kv.key)
		if err != nil {
			return v, err
		}
		*kv.dst = s
	}
	pw, err := a.settings.Get(ctx, KeySMTPPassword)
	if err != nil {
		return v, err
	}
	v.HasPassword = pw != ""
	v.Ready = v.Host != "" && v.From != ""
	return v, nil
}

var (
	errMailHost = errors.New("Bitte den SMTP-Server als Hostnamen angeben, z. B. „smtp.example.at“.")
	errMailPort = errors.New("Der Port muss eine Zahl zwischen 1 und 65535 sein (meist 587).")
	errMailFrom = errors.New("Bitte eine gültige Absenderadresse angeben, z. B. „Huber GmbH <office@huber.at>“.")
	errMailUser = errors.New("Der Benutzername ist zu lang oder enthält Steuerzeichen.")
)

// checkMailForm prüft die Eingaben; leerer Host = Versand abschalten.
func checkMailForm(host, port, user, from string) (string, string, string, string, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	port, user, from = strings.TrimSpace(port), strings.TrimSpace(user), strings.TrimSpace(from)
	if host == "" {
		return "", "", "", from, nil
	}
	if len(host) > 253 || (!hostRe.MatchString(host) && net.ParseIP(host) == nil) {
		return "", "", "", "", errMailHost
	}
	if port == "" {
		port = "587"
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", "", "", "", errMailPort
	}
	if len(user) > 200 || strings.ContainsFunc(user, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", "", "", "", errMailUser
	}
	a, err := mail.ParseAddress(from)
	if err != nil || len(from) > 200 || !CheckEmail(a.Address) {
		return "", "", "", "", errMailFrom
	}
	return host, port, user, a.String(), nil
}

func (a *Admin) saveMail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	host, port, user, from, err := checkMailForm(r.PostFormValue("host"), r.PostFormValue("port"), r.PostFormValue("user"), r.PostFormValue("from"))
	if err != nil {
		v := siteView{Mail: mailView{Host: r.PostFormValue("host"), Port: r.PostFormValue("port"), User: r.PostFormValue("user"), From: r.PostFormValue("from"), Error: err.Error()}}
		a.renderSite(w, r, http.StatusBadRequest, v, true)
		return
	}
	set := [][2]string{{KeySMTPHost, host}, {KeySMTPPort, port}, {KeySMTPUser, user}, {KeyMailFrom, from}}
	if pw := r.PostFormValue("password"); pw != "" {
		set = append(set, [2]string{KeySMTPPassword, pw})
	}
	if host == "" || r.PostFormValue("remove_password") == "1" {
		set = append(set, [2]string{KeySMTPPassword, ""})
	}
	for _, kv := range set {
		if err := a.settings.Set(ctx, kv[0], kv[1]); err != nil {
			slog.Error("admin: mail settings", "key", kv[0], "err", err) // nie den Wert
			a.renderSite(w, r, http.StatusInternalServerError, siteView{Mail: mailView{Error: msgInternal}}, true)
			return
		}
	}
	http.Redirect(w, r, PathSite+"?mail=gespeichert#mail", http.StatusSeeOther)
}

// testMail schickt eine Testmail an das eigene Konto.
func (a *Admin) testMail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid, _ := CurrentUser(ctx)
	var to string
	if a.db == nil || a.db.QueryRowContext(ctx, `SELECT email FROM core_users WHERE id = ?`, uid).Scan(&to) != nil {
		a.renderSite(w, r, http.StatusInternalServerError, siteView{Mail: mailView{Error: msgInternal}}, true)
		return
	}
	m := a.Mail
	if m == nil {
		m = SMTPMailer{Settings: a.settings}
	}
	body := "Diese Testmail bestätigt, dass der E-Mail-Versand der Website funktioniert.\n"
	if err := m.Send(ctx, to, "Testmail", body); err != nil {
		slog.Warn("admin: Testmail", "err", err) // Fehlertexte enthalten keine Zugangsdaten
		msg := "Die Testmail konnte nicht gesendet werden. Bitte Server, Port, Zugangsdaten und Absender prüfen."
		if errors.Is(err, ErrMailNotConfigured) {
			msg = "Der E-Mail-Versand ist noch nicht eingerichtet."
		}
		a.renderSite(w, r, http.StatusBadGateway, siteView{Mail: mailView{Error: msg}}, true)
		return
	}
	http.Redirect(w, r, PathSite+"?mail=test#mail", http.StatusSeeOther)
}
