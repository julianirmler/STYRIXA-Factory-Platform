package main

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func testManifest() manifest {
	return manifest{Modules: []module{
		{ID: "dashboard", Required: true},
		{ID: "content", Required: true},
		{ID: "media"},
		{ID: "seo"},
		{ID: "design"},
		{ID: "themes", Requires: []string{"design"}},
		{ID: "shop", Requires: []string{"media"}},
	}}
}

func TestCheck(t *testing.T) {
	m := testManifest()
	tests := []struct {
		name    string
		ids     []string
		want    string
		wantErr string
	}{
		{"nur Pflicht", nil, "core mod_content,mod_dashboard", ""},
		{"Pflicht ausdrücklich", []string{"content"}, "core mod_content,mod_dashboard", ""},
		{"sortiert", []string{"shop", "media"}, "media-shop mod_content,mod_dashboard,mod_media,mod_shop", ""},
		{"doppelt", []string{"seo", "seo"}, "seo mod_content,mod_dashboard,mod_seo", ""},
		{"fehlende Abhängigkeit", []string{"shop"}, "", "benötigt"},
		{"unbekanntes Modul", []string{"media", "kaffee"}, "", "unbekanntes Modul"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := m.check(tt.ids)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

// Jede Kombination aus -check ist auch eine Zeile der vollen Matrix (gleiche Regeln).
func TestCheckMatchesMatrix(t *testing.T) {
	m := testManifest()
	var req, opt []module
	for _, x := range m.Modules {
		if x.Required {
			req = append(req, x)
		} else {
			opt = append(opt, x)
		}
	}
	valid := combos(req, opt, false)
	for _, line := range valid {
		key := strings.Fields(line)[0]
		ids := strings.Split(key, "-")
		if key == "core" {
			ids = nil
		}
		got, err := m.check(ids)
		if err != nil || got != line {
			t.Errorf("check(%s) = %q, %v; want %q", key, got, err, line)
		}
	}
	for _, line := range combos(req, opt, true) {
		key := strings.Fields(line)[0]
		if _, err := m.check(strings.Split(key, "-")); err == nil {
			t.Errorf("check(%s) gültig, Matrix sagt ungültig", key)
		}
	}
}

func TestFromLists(t *testing.T) {
	m := testManifest()
	var l1, l2 lists
	json.Unmarshal([]byte(`{"vorlagen":[
		{"id":"website","module":["media","seo"]},
		{"id":"shop","module":["design","media","seo","shop"]},
		{"id":"komplett","alle":true}]}`), &l1)
	json.Unmarshal([]byte(`{"kombinationen":["media-seo","core","shop","kaffee-media","design-themes"]}`), &l2)
	lines, warnings := m.fromLists([]lists{l1, l2})
	var keys []string
	for _, l := range lines {
		keys = append(keys, strings.Fields(l)[0])
	}
	want := []string{"core", "design-media-seo-shop", "design-media-seo-shop-themes", "design-themes", "media-seo"}
	if !slices.Equal(keys, want) {
		t.Fatalf("keys = %v, want %v", keys, want)
	}
	if len(warnings) != 2 {
		t.Fatalf("warnings = %v, want 2 (shop ohne media, unbekanntes Modul)", warnings)
	}
}

// Die echten Listen im Repository müssen gegen das echte modules.json gültig sein.
func TestRepositoryLists(t *testing.T) {
	b, err := os.ReadFile("../../modules.json")
	if err != nil {
		t.Fatal(err)
	}
	var m manifest
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	var ls []lists
	for _, f := range []string{"../../../builds/vorlagen.json", "../../../builds/bestellt.json"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var l lists
		if err := json.Unmarshal(b, &l); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		ls = append(ls, l)
	}
	lines, warnings := m.fromLists(ls)
	if len(warnings) > 0 {
		t.Fatalf("ungültige Einträge: %v", warnings)
	}
	if len(lines) < 4 {
		t.Fatalf("nur %d Kombinationen, erwartet mindestens die 4 Vorlagen", len(lines))
	}
}
