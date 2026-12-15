#!/usr/bin/env bash
# Renders the Homebrew formula and cask templates for one release.
#
#   scripts/render-homebrew.sh <version> <checksums.txt> <output-dir>
#
# Writes <output-dir>/Formula/devsweep.rb and <output-dir>/Casks/devsweep-app.rb,
# the layout of a tap repository. The sha256 values come from the release's
# checksums.txt, so they are the ones users' downloads are verified against.
set -euo pipefail

[[ $# -eq 3 ]] || { echo "usage: $0 <version> <checksums.txt> <output-dir>" >&2; exit 2; }
VERSION="${1#v}"
CHECKSUMS="$2"
OUT="$3"
TEMPLATES="$(cd "$(dirname "${BASH_SOURCE[0]}")/../packaging/homebrew" && pwd)"

sum_for() {
  local sum
  sum="$(awk -v f="$1" '$2 == f || $2 == "*" f { print $1; exit }' "$CHECKSUMS")"
  [[ "$sum" =~ ^[0-9a-f]{64}$ ]] || { echo "error: no sha256 for $1 in $CHECKSUMS" >&2; exit 1; }
  printf '%s' "$sum"
}

ARM64="$(sum_for "devsweep_${VERSION}_darwin_arm64.tar.gz")"
AMD64="$(sum_for "devsweep_${VERSION}_darwin_amd64.tar.gz")"
DMG="$(sum_for "Devsweep-${VERSION}.dmg")"

render() {
  sed -e "s/@VERSION@/$VERSION/g" \
      -e "s/@SHA256_DARWIN_ARM64@/$ARM64/g" \
      -e "s/@SHA256_DARWIN_AMD64@/$AMD64/g" \
      -e "s/@SHA256_DMG@/$DMG/g" "$1" > "$2"
  if grep -q '@[A-Z0-9_]*@' "$2"; then echo "error: unreplaced placeholder in $2" >&2; exit 1; fi
}

mkdir -p "$OUT/Formula" "$OUT/Casks"
render "$TEMPLATES/devsweep.rb.in" "$OUT/Formula/devsweep.rb"
render "$TEMPLATES/devsweep-app.rb.in" "$OUT/Casks/devsweep-app.rb"
echo "Rendered $OUT/Formula/devsweep.rb and $OUT/Casks/devsweep-app.rb for $VERSION"
