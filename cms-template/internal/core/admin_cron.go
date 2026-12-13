package core

import (
	"log/slog"
	"net/http"
	"strings"
)

// Cron-Aufruf (Abnahme 5.10) auf der Admin-Seite „Website“: Auf Webspace mit
// CGI bleibt nach einer Anfrage nur AfterBudget für Mails und Jobs – zu wenig
// für eine Bestellbestätigung mit PDF. Der Hoster-Cron ruft /cron mit dem
// Token im Header auf (ADR-006). Der Token erscheint genau einmal, gespeichert
// wird nur sein SHA-256.

type cronView struct {
	Configured bool
	Command    string // nur direkt nach dem Erzeugen, enthält den Token
	Notice     string
	Error      string
}

// cronCommand baut den Befehl für den Hoster-Cron.
func cronCommand(siteURL, token string) string {
	return "curl -fsS -H '" + CronTokenHeader + ": " + token + "' " + strings.TrimRight(siteURL, "/") + PathCron
}

func (a *Admin) saveCron(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if r.PostFormValue("off") == "1" {
		if err := a.settings.Set(ctx, KeyCronTokenHash, ""); err != nil {
			slog.Error("admin: cron", "err", err)
			a.renderSite(w, r, http.StatusInternalServerError, siteView{Cron: cronView{Error: msgInternal}}, true)
			return
		}
		http.Redirect(w, r, PathSite+"?cron=aus#cron", http.StatusSeeOther)
		return
	}
	token, err := NewCronToken(ctx, a.settings)
	if err != nil {
		slog.Error("admin: cron", "err", err) // nie den Token
		a.renderSite(w, r, http.StatusInternalServerError, siteView{Cron: cronView{Error: msgInternal}}, true)
		return
	}
	base, err := a.settings.Get(ctx, KeySiteURL)
	if err != nil {
		slog.Error("admin: site.url", "err", err)
	}
	w.Header().Set("Cache-Control", "no-store")
	a.renderSite(w, r, http.StatusOK, siteView{Cron: cronView{Command: cronCommand(base, token)}}, true)
}
