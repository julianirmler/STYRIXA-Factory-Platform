// Testprogramm, das die factory-api imitiert: "version" gibt die Version aus,
// sonst /healthz mit Versions-Header auf --addr.
package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
)

var (
	version = "dev"
	broken  = "" // per -ldflags "-X main.broken=1": startet, wird aber nie gesund
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println(version)
		return
	}
	addr := flag.String("addr", "127.0.0.1:8090", "")
	flag.Parse()
	if broken != "" {
		os.Exit(3)
	}
	http.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Styrixa-Factory-Version", version)
		w.Write([]byte("ok"))
	})
	_ = http.ListenAndServe(*addr, nil)
}
