#!/usr/bin/env sh
# Baut Modul-Kombinationen (CGO_ENABLED=0), reproduzierbar (ADR-015).
# Aufruf: scripts/matrix-build.sh [GOOS/GOARCH] [ausgabeordner] [matrix-argumente …]
#   ohne Matrix-Argumente: alle gültigen Kombinationen + Negativtests (CI-Prüfung)
#   mit Matrix-Argumenten: nur diese Auswahl, z. B. „-check media,shop“ (build.yml)
#                          oder „-lists ../builds/vorlagen.json,../builds/bestellt.json“ (release.yml)
# Ohne Ausgabeordner (oder „-“) wird nur kompiliert, mit Ausgabeordner entstehen Release-Pakete.
# Gleiche Quelle, Version (STYRIXA_VERSION) und Go-Version ergeben byte-gleiche Pakete.
set -eu
target=${1:-$(go env GOOS)/$(go env GOARCH)}
out=${2:-}
[ "$out" = "-" ] && out=""
[ $# -gt 2 ] && shift 2 || set --
# Ausgabeordner absolut machen, bevor nach cms-template gewechselt wird
if [ -n "$out" ]; then mkdir -p "$out"; out=$(cd "$out" && pwd); fi
goos=${target%/*}; goarch=${target#*/}
cd "$(dirname "$0")/../cms-template"
ext=""; [ "$goos" = windows ] && ext=".exe"
# Version fürs Dashboard (Release: Git-Tag, sonst „dev“); leere Build-ID für Reproduzierbarkeit
ldflags="-s -w -buildid= -X github.com/julianirmler/styrixa-cms/internal/core.Version=${STYRIXA_VERSION:-dev}"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
# Kombinationen vorab ermitteln: ein Fehler von -check bricht hier ab (nicht still in der Pipe)
go run ./tools/matrix "$@" > "$work/combos"
pack="$work/pack"
[ -n "$out" ] && go build -o "$pack" ./tools/pack
while read -r key tags; do
  bin="$work/styrixa$ext"
  CGO_ENABLED=0 GOOS=$goos GOARCH=$goarch go build -trimpath -buildvcs=false -ldflags "$ldflags" -tags "$tags" -o "$bin" ./cmd/styrixa
  if [ -n "$out" ]; then
    "$pack" "$out/styrixa_${key}_${goos}_${goarch}.tar.gz" "$bin" "styrixa$ext"
  fi
  rm -f "$bin"
  echo "ok   $goos/$goarch $key"
done < "$work/combos"
[ $# -eq 0 ] || exit 0
# Negativtest: fehlende Abhängigkeit muss den Build abbrechen (nur Module mit Guard-Datei)
go run ./tools/matrix -invalid | while read -r key tags violators; do
  needs_guard=0
  for id in $(echo "$violators" | tr , ' '); do
    [ -f "cmd/styrixa/guard_$id.go" ] && needs_guard=1
  done
  [ $needs_guard = 1 ] || continue   # Modul existiert noch nicht → nichts zu prüfen
  if CGO_ENABLED=0 GOOS=$goos GOARCH=$goarch go build -tags "$tags" -o /dev/null ./cmd/styrixa 2>/dev/null; then
    echo "FEHLER: ungültige Kombination $key baut trotzdem"; exit 1
  fi
  echo "fail $goos/$goarch $key (erwartet)"
done
