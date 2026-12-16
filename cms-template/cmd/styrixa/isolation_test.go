package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Abnahme Session 1.4: Das Admin-Template eines Moduls steckt nur dann im
// Binary, wenn sein Build-Tag gesetzt ist (ADR-002). Baut echte Binaries.
func TestAdminTemplateBuildTagIsolation(t *testing.T) {
	if testing.Short() {
		t.Skip("baut mehrere Binaries")
	}
	const (
		shopMarker    = `data-styrixa-template="shop-admin-placeholder"`
		shopTmpl      = "../../internal/modules/shop/templates/placeholder.html"
		contentMarker = `data-styrixa-template="content-list"`
		contentTmpl   = "../../internal/modules/content/templates/list.html"
		editorMarker  = "window.StyrixaBlocks" // eigene Editor.js-Blöcke (Session 3.2)
		editorJS      = "../../internal/modules/content/static/editor-blocks.js"
		dashMarker    = `data-styrixa-template="dashboard-home"` // Session 3.4
		dashTmpl      = "../../internal/modules/dashboard/templates/home.html"
		mediaMarker   = `data-styrixa-template="media-library"` // Session 4.1
		mediaTmpl     = "../../internal/modules/media/templates/library.html"
		pickerMarker  = "media-picker__head" // Bildwähler für den Editor
		pickerJS      = "../../internal/modules/media/static/media-picker.js"
		seoMarker     = `data-styrixa-template="seo-home"` // Session 4.2
		seoTmpl       = "../../internal/modules/seo/templates/home.html"
		panelMarker   = "seo-panel__count" // Feld „Suchmaschinen“ im Editor
		panelJS       = "../../internal/modules/seo/static/seo-panel.js"
		geoMarker     = "Answer First" // Hinweis im Editor (Session 4.3)
		geoJS         = "../../internal/modules/seo/static/geo-hint.js"
		consentMarker = "googletagmanager.com/gtag/js" // Einwilligung für GA (Session 4.7)
		consentJS     = "../../internal/modules/seo/public/consent.js"
		usersMarker   = `data-styrixa-template="users-list"` // Session 4.4
		usersTmpl     = "../../internal/modules/users/templates/list.html"
		twofaMarker   = "Authenticator-App öffnen" // 2FA-Einrichtung
		twofaTmpl     = "../../internal/modules/users/templates/twofa.html"
		designMarker  = `data-styrixa-template="design-home"` // Session 4.5
		designTmpl    = "../../internal/modules/design/templates/home.html"
		uploadMarker  = "data-design-upload-status" // Upload-Skript im Admin
		uploadJS      = "../../internal/modules/design/static/design-upload.js"
		themeMarker   = "--stx-header-direction" // öffentliches CSS der Vorlagen
		themeCSS      = "../../internal/modules/design/public/css/base.css"
		themesMarker  = `data-styrixa-template="themes-home"` // Session 4.6
		themesTmpl    = "../../internal/modules/themes/templates/home.html"
		themesUpMark  = "data-themes-upload-status" // ZIP-Upload im Admin
		themesUpJS    = "../../internal/modules/themes/static/themes-upload.js"
		importMarker  = `data-styrixa-template="themes-import-detail"` // Content-Import (T.1)
		importTmpl    = "../../internal/modules/themes/templates/import-detail.html"
		importJSMark  = "stx-import-pages" // Bilder verkleinern, dann Seiten
		importJS      = "../../internal/modules/themes/static/themes-import.js"
		coreMarker    = "Dieser Bereich ist noch in Arbeit" // Kern-Template: immer enthalten
		// Hilfe-Artikel (Lotse, L.1): nur mit dem Modul im Binary
		shopHelp    = "ob er warten möchte oder Sie stornieren"
		shopHelpF   = "../../internal/modules/shop/help/bestellungen.html"
		contentHelp = "veröffentlicht, aber es gibt eine neuere, noch nicht veröffentlichte Fassung"
		contentHlpF = "../../internal/modules/content/help/seiten.html"
		mediaHelp   = "Ihr Browser verkleinert das Bild vorher auf passende Größen"
		mediaHelpF  = "../../internal/modules/media/help/mediathek.html"
		seoHelp     = "Wählen Sie als Bestätigung „HTML-Tag“"
		seoHelpF    = "../../internal/modules/seo/help/seo.html"
		usersHelp   = "„2FA zurücksetzen“ hilft, wenn jemand sein Handy verloren hat"
		usersHelpF  = "../../internal/modules/users/help/benutzer.html"
		designHelp  = "Ist ein Theme aktiv, bestimmt dieses den Aufbau"
		designHlpF  = "../../internal/modules/design/help/design.html"
		themesHelp  = "Inhalte bringt ein Theme nicht mit"
		themesHlpF  = "../../internal/modules/themes/help/themes.html"
		importHelp  = "die seitdem niemand bearbeitet oder veröffentlicht hat"
		importHlpF  = "../../internal/modules/themes/help/inhalte-importieren.html"
	)
	for tmpl, marker := range map[string]string{shopTmpl: shopMarker, contentTmpl: contentMarker, editorJS: editorMarker, dashTmpl: dashMarker,
		mediaTmpl: mediaMarker, pickerJS: pickerMarker, seoTmpl: seoMarker, panelJS: panelMarker, geoJS: geoMarker, consentJS: consentMarker,
		usersTmpl: usersMarker, twofaTmpl: twofaMarker, designTmpl: designMarker, uploadJS: uploadMarker, themeCSS: themeMarker,
		themesTmpl: themesMarker, themesUpJS: themesUpMark, importTmpl: importMarker, importJS: importJSMark,
		shopHelpF: shopHelp, contentHlpF: contentHelp, mediaHelpF: mediaHelp, seoHelpF: seoHelp, usersHelpF: usersHelp,
		designHlpF: designHelp, themesHlpF: themesHelp, importHlpF: importHelp} {
		src, err := os.ReadFile(tmpl)
		if err != nil || !bytes.Contains(src, []byte(marker)) {
			t.Fatalf("Marker fehlt in %s (Test an das Template anpassen): %v", tmpl, err)
		}
	}

	// Auch Pflichtmodule sind isoliert: ohne mod_content kein Content-Code.
	const req = "mod_content mod_dashboard"
	for _, tc := range []struct {
		tags                                                                         string
		wantShop, wantContent, wantMedia, wantSEO, wantUsers, wantDesign, wantThemes bool
	}{
		{"", false, false, false, false, false, false, false},
		{req, false, true, false, false, false, false, false},
		{req + " mod_media", false, true, true, false, false, false, false},
		{req + " mod_media mod_shop", true, true, true, false, false, false, false},
		{req + " mod_seo", false, true, false, true, false, false, false},
		{req + " mod_users", false, true, false, false, true, false, false},
		{req + " mod_design", false, true, false, false, false, true, false},
		{req + " mod_design mod_themes", false, true, false, false, false, true, true},
		{"mod_media mod_shop", true, false, true, false, false, false, false},
	} {
		t.Run("tags="+tc.tags, func(t *testing.T) {
			t.Parallel()
			bin := filepath.Join(t.TempDir(), "styrixa")
			cmd := exec.Command("go", "build", "-trimpath", "-tags", tc.tags, "-o", bin, ".")
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("go build: %v\n%s", err, out)
			}
			b, err := os.ReadFile(bin)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(b, []byte(coreMarker)) {
				t.Fatal("Kern-Template fehlt im Binary – Suche wäre ohne Aussagekraft")
			}
			if !bytes.Contains(b, []byte("Der Lotse erklärt jede Seite im Admin-Bereich")) {
				t.Error("Kern-Hilfe fehlt im Binary")
			}
			for _, mk := range []string{shopMarker, shopHelp} {
				if got := bytes.Contains(b, []byte(mk)); got != tc.wantShop {
					t.Errorf("Shop-Datei (%s) im Binary: %v, erwartet %v", mk, got, tc.wantShop)
				}
			}
			for _, mk := range []string{contentMarker, contentHelp} {
				if got := bytes.Contains(b, []byte(mk)); got != tc.wantContent {
					t.Errorf("Content-Datei (%s) im Binary: %v, erwartet %v", mk, got, tc.wantContent)
				}
			}
			// Pflicht-Tags kommen in den Fällen nur gemeinsam vor.
			if got := bytes.Contains(b, []byte(dashMarker)); got != tc.wantContent {
				t.Errorf("Dashboard-Template im Binary: %v, erwartet %v", got, tc.wantContent)
			}
			if got := bytes.Contains(b, []byte(editorMarker)); got != tc.wantContent {
				t.Errorf("Editor-Skripte im Binary: %v, erwartet %v", got, tc.wantContent)
			}
			for _, mk := range []string{mediaMarker, pickerMarker, mediaHelp} {
				if got := bytes.Contains(b, []byte(mk)); got != tc.wantMedia {
					t.Errorf("Media-Datei (%s) im Binary: %v, erwartet %v", mk, got, tc.wantMedia)
				}
			}
			for _, mk := range []string{seoMarker, panelMarker, geoMarker, consentMarker, seoHelp} {
				if got := bytes.Contains(b, []byte(mk)); got != tc.wantSEO {
					t.Errorf("SEO-Datei (%s) im Binary: %v, erwartet %v", mk, got, tc.wantSEO)
				}
			}
			for _, mk := range []string{designMarker, uploadMarker, themeMarker, designHelp} {
				if got := bytes.Contains(b, []byte(mk)); got != tc.wantDesign {
					t.Errorf("Design-Datei (%s) im Binary: %v, erwartet %v", mk, got, tc.wantDesign)
				}
			}
			for _, mk := range []string{themesMarker, themesUpMark, importMarker, importJSMark, themesHelp, importHelp} {
				if got := bytes.Contains(b, []byte(mk)); got != tc.wantThemes {
					t.Errorf("Themes-Datei (%s) im Binary: %v, erwartet %v", mk, got, tc.wantThemes)
				}
			}
			for _, mk := range []string{usersMarker, twofaMarker, usersHelp} {
				if got := bytes.Contains(b, []byte(mk)); got != tc.wantUsers {
					t.Errorf("Users-Datei (%s) im Binary: %v, erwartet %v", mk, got, tc.wantUsers)
				}
			}
		})
	}
}
