package main

import (
	"os"
	"strings"
	"testing"
)

// F.2: Die systemd-Vorlagen passen zu den Ports und Flags der Betriebsarten
// (Test 8091 mit Timer und Kanal edge, Produktiv 8090 ohne Timer).
func TestSystemdTemplates(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile("../../../deploy/factory/" + p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, tt := range []struct{ file, want string }{
		{"test/styrixa-factory.service", "ExecStart=%h/factory/current/factory-api --env test --addr 127.0.0.1:8091 --data %h/factory/data --cache %h/factory/cache"},
		{"test/styrixa-factory-update.service", "factory-api update --channel edge --base %h/factory --service styrixa-factory --health http://127.0.0.1:8091/healthz"},
		{"test/styrixa-factory-update.timer", "OnUnitActiveSec=15min"},
		{"prod/styrixa-factory.service", "ExecStart=%h/factory/current/factory-api --env prod --addr 127.0.0.1:8090 --data %h/factory/data --cache %h/factory/cache"},
	} {
		if s := read(tt.file); !strings.Contains(s, tt.want) {
			t.Errorf("%s: %q fehlt", tt.file, tt.want)
		}
	}
	if strings.Contains(read("test/styrixa-factory-update.service"), "EnvironmentFile") {
		t.Error("Update-Dienst soll keine factory.env (Token) laden")
	}
	if _, err := os.Stat("../../../deploy/factory/prod/styrixa-factory-update.timer"); err == nil {
		t.Error("Produktiv aktualisiert nur per Befehl – kein Timer")
	}
}
