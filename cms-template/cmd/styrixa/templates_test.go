package main

import (
	"testing"

	"github.com/julianirmler/styrixa-cms/internal/core"
)

// Admin-Templates werden erst beim Rendern geparst – hier alle auf einmal.
// „make test“ ruft diesen Test zusätzlich mit allen Modulen auf.
func TestAdminTemplatesParse(t *testing.T) {
	mods, err := core.Modules()
	if err != nil {
		t.Fatal(err)
	}
	a, err := core.NewAdmin(nil, nil, mods)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.CheckTemplates(); err != nil {
		t.Error(err)
	}
}
