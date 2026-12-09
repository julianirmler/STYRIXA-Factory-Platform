#!/usr/bin/env sh
# Prüft die Reproduzierbarkeit (ADR-015): dieselbe Kombination zweimal bauen –
# der zweite Lauf ohne Build-Cache (-a) – und die SHA-256 der Pakete vergleichen.
# Aufruf: scripts/repro-check.sh [GOOS/GOARCH] [module]
set -eu
target=${1:-linux/amd64}
mods=${2:-media,shop}
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export STYRIXA_VERSION=v0.0.0-repro
"$root/scripts/matrix-build.sh" "$target" "$work/a" -check "$mods" >/dev/null
GOFLAGS="${GOFLAGS:-} -a" "$root/scripts/matrix-build.sh" "$target" "$work/b" -check "$mods" >/dev/null
sum() { (cd "$1" && for f in *.tar.gz; do printf '%s ' "$f"; if command -v sha256sum >/dev/null; then sha256sum "$f" | cut -d' ' -f1; else shasum -a 256 "$f" | cut -d' ' -f1; fi; done); }
a=$(sum "$work/a"); b=$(sum "$work/b")
if [ "$a" != "$b" ]; then
  echo "FEHLER: Build nicht reproduzierbar"; echo "$a"; echo "$b"; exit 1
fi
echo "reproduzierbar: $a"
