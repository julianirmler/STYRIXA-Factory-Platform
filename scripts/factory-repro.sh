#!/usr/bin/env sh
# Prüft die Reproduzierbarkeit des Factory-Pakets (F.2): UI und Programm zweimal
# bauen – den zweiten Lauf ohne Go-Build-Cache (-a) und mit frisch gebautem UI –
# und die SHA-256 vergleichen. Aufruf: scripts/factory-repro.sh [GOOS/GOARCH]
set -eu
target=${1:-linux/amd64}
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
v=edge-20000101T000000Z-0000000
build_ui() { (cd "$root/factory-ui" && rm -rf dist && npm run build --silent >/dev/null); }
build_ui
"$root/scripts/factory-package.sh" "$v" "$work/a" "$target" >/dev/null
build_ui
GOFLAGS="${GOFLAGS:-} -a" "$root/scripts/factory-package.sh" "$v" "$work/b" "$target" >/dev/null
sum() { (cd "$1" && for f in *.tar.gz; do printf '%s ' "$f"; if command -v sha256sum >/dev/null; then sha256sum "$f" | cut -d' ' -f1; else shasum -a 256 "$f" | cut -d' ' -f1; fi; done); }
a=$(sum "$work/a"); b=$(sum "$work/b")
if [ "$a" != "$b" ]; then
  echo "FEHLER: Factory-Paket nicht reproduzierbar"; echo "$a"; echo "$b"; exit 1
fi
echo "Factory reproduzierbar: $a"
