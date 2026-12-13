#!/usr/bin/env sh
# Baut die Factory als Paket (F.2): EIN Programm factory-api mit eingebettetem
# factory-ui (go:embed des dist-Ordners) und eingebetteter CHANGELOG.md
# („Neuigkeiten“), CGO_ENABLED=0, reproduzierbar wie die CMS-Pakete (ADR-015).
#
# Aufruf: scripts/factory-package.sh <version> <ausgabeordner> [GOOS/GOARCH …]
#   version: X.Y.Z (Tag factory-vX.Y.Z) oder edge-<JJJJMMTTThhmmssZ>-<commit>
#   ohne Plattformen: linux/amd64 linux/arm64
# Voraussetzung: factory-ui ist gebaut (factory-ui/dist, „npm ci && npm run build“).
# Ergebnis: <ausgabeordner>/styrixa-factory_<version>_<goos>_<goarch>.tar.gz
set -eu
[ $# -ge 2 ] || { echo "Aufruf: $0 <version> <ausgabeordner> [GOOS/GOARCH …]"; exit 2; }
version=$1; out=$2; shift 2
[ $# -gt 0 ] || set -- linux/amd64 linux/arm64
echo "$version" | grep -Eq '^([0-9]+\.[0-9]+\.[0-9]+|edge-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{7,40})$' || { echo "Ungültige Version: $version"; exit 2; }
root=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p "$out"; out=$(cd "$out" && pwd)
[ -f "$root/factory-ui/dist/index.html" ] || { echo "factory-ui/dist fehlt – zuerst: cd factory-ui && npm ci && npm run build"; exit 1; }

work=$(mktemp -d)
ui="$root/factory-api/internal/ui/dist"
cl="$root/factory-api/internal/news/CHANGELOG.md"
trap 'rm -rf "$work" "$ui" "$cl"' EXIT
rm -rf "$ui"; cp -R "$root/factory-ui/dist" "$ui"
cp "$root/CHANGELOG.md" "$cl"

(cd "$root/cms-template" && go build -o "$work/pack" ./tools/pack)
cd "$root/factory-api"
for target in "$@"; do
  goos=${target%/*}; goarch=${target#*/}
  CGO_ENABLED=0 GOOS=$goos GOARCH=$goarch go build -tags bundle -trimpath -buildvcs=false \
    -ldflags "-s -w -buildid= -X main.version=$version" -o "$work/factory-api" ./cmd/factory-api
  "$work/pack" "$out/styrixa-factory_${version}_${goos}_${goarch}.tar.gz" "$work/factory-api" factory-api
  rm -f "$work/factory-api"
  echo "ok   $goos/$goarch styrixa-factory $version"
done
