# STYRIXA Factory Platform – lokale Befehle (identisch zur CI)
.PHONY: test smoke cgo matrix repro ui factory check release-local

# Pflichtmodule (modules.json „required“): ohne sie fehlen Seiten in den CMS-Tests.
CMS_TAGS := mod_content mod_dashboard
# Alle Module (längste Kombination der Matrix).
ALL_TAGS = $(shell cd cms-template && go run ./tools/matrix | awk '{print length($$2), $$2}' | sort -n | tail -1 | cut -d' ' -f2 | tr , ' ')

test:
	cd cms-template && go vet -tags "$(CMS_TAGS)" ./... && go test -tags "$(CMS_TAGS)" ./...
	# Alle Module zusammen: vet, Templates (Admin-Templates werden erst beim Rendern
	# geparst) und Mindestrolle jeder Admin-Route (Session 4.4).
	cd cms-template && go vet -tags "$(ALL_TAGS)" ./... && go test -tags "$(ALL_TAGS)" -run '^(TestAdminTemplatesParse|TestRouteTableComplete|TestRolesPerRoute|TestShopDownloadsNotPublic)$$' ./cmd/styrixa
	cd factory-api && go vet ./... && go test ./...

# Smoke-Test (ADR-010): echtes Binary bauen, starten, /install → Login → Seite
# anlegen → veröffentlichen → öffentlich abrufen; Shop-Durchlauf mit Vorkasse
# (Session 5.10). Eigener Tag, darum nicht in „test“.
smoke:
	cd cms-template && go vet -tags "smoke $(CMS_TAGS)" ./cmd/styrixa && go test -count=1 -v -tags "smoke $(CMS_TAGS)" -run '^TestSmoke(Shop)?$$' ./cmd/styrixa

cgo:
	scripts/check-cgo.sh cms-template "$$(cd cms-template && go run ./tools/matrix | awk '{print length($$2), $$2}' | sort -n | tail -1 | cut -d' ' -f2 | tr , ' ')"
	scripts/check-cgo.sh factory-api

matrix:
	scripts/matrix-build.sh

# Reproduzierbarkeit (ADR-015): zweimal bauen (zweiter Lauf ohne Cache) → gleiche SHA-256
repro:
	scripts/repro-check.sh linux/amd64 media,shop

ui:
	cd factory-ui && npm ci && npm run build && npm test
	# Eigene Editor-Skripte des CMS (ohne Build-Schritt): nur Syntax prüfen.
	for f in cms-template/internal/modules/content/static/editor*.js cms-template/internal/modules/media/static/*.js cms-template/internal/modules/seo/static/*.js cms-template/internal/modules/seo/public/*.js cms-template/internal/modules/design/static/*.js cms-template/internal/modules/themes/static/*.js; do node --check "$$f" || exit 1; done
	# Einwilligungs-Logik für Google Analytics (Session 4.7)
	node --test cms-template/internal/modules/seo/*.test.js

# Factory als Paket (F.2): UI eingebettet, zweimal gebaut (zweiter Lauf ohne
# Build-Cache, UI frisch gebaut) → gleiche SHA-256. Braucht npm ci (Ziel ui).
factory:
	scripts/factory-repro.sh linux/amd64

check: test smoke cgo matrix repro ui factory
	@test -z "$$(gofmt -l cms-template factory-api)" || (gofmt -l cms-template factory-api; echo "gofmt!"; exit 1)
	@echo "Alles grün."

# Release-Pakete (Vorlagen + bestellte Kombinationen) für die aktuelle Plattform lokal bauen
release-local:
	scripts/matrix-build.sh "$$(go env GOOS)/$$(go env GOARCH)" dist -lists ../builds/vorlagen.json,../builds/bestellt.json
