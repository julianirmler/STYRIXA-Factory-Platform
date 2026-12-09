// matrix liest modules.json und gibt Modul-Kombinationen aus.
//
//	go run ./tools/matrix              → alle gültigen Kombinationen: "<key> <tags>"
//	go run ./tools/matrix -invalid     → "<key> <tags> <module-ohne-abhängigkeit>" (Build MUSS scheitern)
//	go run ./tools/matrix -targets     → Zielplattformen
//	go run ./tools/matrix -check media,shop
//	    → prüft eine Auswahl (Pflichtmodule werden ergänzt, leer = nur Pflicht) und gibt "<key> <tags>" aus;
//	      unbekanntes Modul oder fehlende Abhängigkeit → Exit 1 (Build bei Bedarf, ADR-015)
//	go run ./tools/matrix -lists ../builds/vorlagen.json,../builds/bestellt.json
//	    → nur die gültigen Kombinationen aus den Listen (Release-Builds, ADR-015);
//	      ungültige Einträge werden mit Warnung übersprungen
//
// key ist der stabile Artefaktname, z. B. "media-seo-shop" (Pflichtmodule weggelassen, "core" = nur Pflicht).
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
)

type module struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Required bool     `json:"required"`
	Requires []string `json:"requires"`
}

type manifest struct {
	Modules []module `json:"modules"`
	Targets []string `json:"targets"`
}

// lists ist das Format von builds/vorlagen.json und builds/bestellt.json.
type lists struct {
	Vorlagen []struct {
		ID     string   `json:"id"`
		Module []string `json:"module"`
		Alle   bool     `json:"alle"`
	} `json:"vorlagen"`
	Kombinationen []string `json:"kombinationen"`
}

func main() {
	file := flag.String("f", "modules.json", "Manifest")
	invalid := flag.Bool("invalid", false, "ungültige Kombinationen ausgeben")
	targets := flag.Bool("targets", false, "Zielplattformen ausgeben")
	check := flag.String("check", "", "Auswahl prüfen (kommagetrennte Modul-IDs)")
	listFiles := flag.String("lists", "", "nur Kombinationen aus diesen Listen (kommagetrennte Dateien)")
	flag.Parse()
	checkSet := false // -check "" = nur Pflichtmodule
	flag.Visit(func(f *flag.Flag) { checkSet = checkSet || f.Name == "check" })

	b, err := os.ReadFile(*file)
	if err != nil {
		fail(err)
	}
	var m manifest
	if err := json.Unmarshal(b, &m); err != nil {
		fail(err)
	}
	switch {
	case *targets:
		fmt.Println(strings.Join(m.Targets, "\n"))
	case checkSet:
		line, err := m.check(splitIDs(*check))
		if err != nil {
			fail(err)
		}
		fmt.Println(line)
	case *listFiles != "":
		var all []lists
		for _, f := range strings.Split(*listFiles, ",") {
			b, err := os.ReadFile(f)
			if err != nil {
				fail(err)
			}
			var l lists
			if err := json.Unmarshal(b, &l); err != nil {
				fail(fmt.Errorf("%s: %w", f, err))
			}
			all = append(all, l)
		}
		lines, warnings := m.fromLists(all)
		for _, w := range warnings {
			fmt.Fprintln(os.Stderr, "matrix: übersprungen:", w)
		}
		for _, l := range lines {
			fmt.Println(l)
		}
	default:
		var req, opt []module
		for _, x := range m.Modules {
			if x.Required {
				req = append(req, x)
			} else {
				opt = append(opt, x)
			}
		}
		for _, line := range combos(req, opt, *invalid) {
			fmt.Println(line)
		}
	}
}

func splitIDs(s string) []string {
	var out []string
	for _, id := range strings.Split(s, ",") {
		if id = strings.TrimSpace(id); id != "" {
			out = append(out, id)
		}
	}
	return out
}

// check normalisiert eine Auswahl (Pflichtmodule dazu) und prüft sie.
// Gleiche Regeln wie die Matrix: jedes Modul bekannt, jede Abhängigkeit gewählt.
func (m manifest) check(ids []string) (string, error) {
	byID := map[string]module{}
	on := map[string]bool{}
	for _, x := range m.Modules {
		byID[x.ID] = x
		if x.Required {
			on[x.ID] = true
		}
	}
	for _, id := range ids {
		if _, ok := byID[id]; !ok {
			return "", fmt.Errorf("unbekanntes Modul %q", id)
		}
		on[id] = true
	}
	var picked, tags []string
	for id := range on {
		for _, d := range byID[id].Requires {
			if !on[d] {
				return "", fmt.Errorf("Modul %q benötigt %q", id, d)
			}
		}
		if !byID[id].Required {
			picked = append(picked, id)
		}
		tags = append(tags, "mod_"+id)
	}
	sort.Strings(picked)
	sort.Strings(tags)
	key := strings.Join(picked, "-")
	if key == "" {
		key = "core"
	}
	return key + " " + strings.Join(tags, ","), nil
}

// fromLists liefert die gültigen Kombinationen aus Vorlagen und Bestellungen
// (dedupliziert, sortiert); ungültige Einträge kommen als Warnung zurück.
func (m manifest) fromLists(ls []lists) (lines, warnings []string) {
	var all []string
	for _, x := range m.Modules {
		if !x.Required {
			all = append(all, x.ID)
		}
	}
	seen := map[string]bool{}
	add := func(name string, ids []string) {
		line, err := m.check(ids)
		if err != nil {
			warnings = append(warnings, name+": "+err.Error())
			return
		}
		if !seen[line] {
			seen[line] = true
			lines = append(lines, line)
		}
	}
	for _, l := range ls {
		for _, v := range l.Vorlagen {
			ids := v.Module
			if v.Alle {
				ids = all
			}
			add("Vorlage "+v.ID, ids)
		}
		for _, key := range l.Kombinationen {
			ids := strings.Split(key, "-")
			if key == "core" {
				ids = nil
			}
			add("Kombination "+key, ids)
		}
	}
	sort.Strings(lines)
	return lines, warnings
}

func combos(req, opt []module, invalid bool) []string {
	var out []string
	for mask := 0; mask < 1<<len(opt); mask++ {
		on := map[string]bool{}
		for _, r := range req {
			on[r.ID] = true
		}
		var picked []string
		for i, o := range opt {
			if mask&(1<<i) != 0 {
				on[o.ID] = true
				picked = append(picked, o.ID)
			}
		}
		var violators []string // Module, deren Abhängigkeit fehlt
		for _, id := range picked {
			for _, o := range opt {
				if o.ID == id {
					for _, d := range o.Requires {
						if !on[d] && !slices.Contains(violators, id) {
							violators = append(violators, id)
						}
					}
				}
			}
		}
		ok := len(violators) == 0
		if ok == invalid {
			continue
		}
		var tags []string
		for id := range on {
			tags = append(tags, "mod_"+id)
		}
		sort.Strings(tags)
		sort.Strings(picked)
		key := strings.Join(picked, "-")
		if key == "" {
			key = "core"
		}
		line := key + " " + strings.Join(tags, ",")
		if invalid {
			line += " " + strings.Join(violators, ",")
		}
		out = append(out, line)
	}
	sort.Strings(out)
	return out
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "matrix:", err)
	os.Exit(1)
}
