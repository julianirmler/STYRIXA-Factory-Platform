package news

import (
	"encoding/json"
	"log/slog"
	"net/http"
)

// Bundled liefert die eingebettete CHANGELOG.md (nil ohne Paket-Build).
func Bundled() []byte { return bundled }

// Response ist die Antwort von GET /api/news.
type Response struct {
	Env      string    `json:"env"`
	Version  string    `json:"version"`
	Releases []Release `json:"releases"`
	Areas    []string  `json:"areas"`
}

// Handler liefert die Neuigkeiten für die Betriebsart env. Die Datei wird
// einmal beim Start gelesen; ist sie fehlerhaft oder fehlt sie, bleibt die
// Liste leer (der Test mit der echten Datei fängt das vorher ab).
func Handler(env, version string, changelog []byte) http.Handler {
	var view []Release
	if len(changelog) > 0 {
		all, err := Parse(changelog)
		if err != nil {
			slog.Warn("changelog unreadable, news empty", "err", err)
		}
		view = View(all, env != "prod")
	}
	if view == nil {
		view = []Release{}
	}
	body, _ := json.Marshal(Response{Env: env, Version: version, Releases: view, Areas: Areas})
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(body)
	})
}
