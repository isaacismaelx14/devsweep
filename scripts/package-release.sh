#!/usr/bin/env bash
# Packages release artifacts into dist/. It never uploads anything; the release
# workflow does that, and you can run this locally to see exactly what it would
# publish.
#
#   VERSION=0.6.0 scripts/package-release.sh cli        # devsweep_<ver>_darwin_{arm64,amd64}.tar.gz
#   VERSION=0.6.0 scripts/package-release.sh zip dmg    # Devsweep-<ver>.zip and .dmg from the built app
#   VERSION=0.6.0 scripts/package-release.sh checksums  # checksums.txt over everything in dist/
#   VERSION=0.6.0 scripts/package-release.sh all
#
# The app steps expect app/macos/build.sh to have produced the app first.
#
# Environment:
#   VERSION         required, without the leading "v"
#   DIST            output directory (default <repo>/dist)
#   APP             the built app (default app/macos/build/Devsweep.app)
#   SIGN_IDENTITY   sign the CLI binaries with this identity; unset or "-" keeps
#                   the ad-hoc signature the Go linker already adds
#   SIGN_KEYCHAIN   keychain that holds the identity
#   SIGN_TIMESTAMP  1 to use Apple's secure timestamp (Developer ID)
set -euo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
VERSION="${VERSION:?Set VERSION, e.g. VERSION=0.6.0}"
DIST="${DIST:-$REPO/dist}"
APP="${APP:-$REPO/app/macos/build/Devsweep.app}"
VERSION_PKG="github.com/isaacismaelx14/devsweep/internal/version.Version"

step() { printf '\033[1;34m==>\033[0m %s\n' "$*"; }

package_cli() {
  step "CLI tarballs"
  local arch stage name
  for arch in arm64 amd64; do
    stage="$(mktemp -d)"
    (cd "$REPO" && CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" go build -trimpath \
      -ldflags "-s -w -X $VERSION_PKG=$VERSION" -o "$stage/devsweep" ./cmd/devsweep)
    if [[ -n "${SIGN_IDENTITY:-}" && "$SIGN_IDENTITY" != "-" ]]; then
      local flags=(--force --sign "$SIGN_IDENTITY" --options runtime)
      if [[ "${SIGN_TIMESTAMP:-0}" == 1 ]]; then flags+=(--timestamp); else flags+=(--timestamp=none); fi
      [[ -n "${SIGN_KEYCHAIN:-}" ]] && flags+=(--keychain "$SIGN_KEYCHAIN")
      codesign "${flags[@]}" "$stage/devsweep"
    fi
    cp "$REPO/LICENSE" "$stage/LICENSE"
    name="devsweep_${VERSION}_darwin_${arch}.tar.gz"
    # COPYFILE_DISABLE keeps macOS from adding ._ AppleDouble entries to the archive.
    COPYFILE_DISABLE=1 tar -czf "$DIST/$name" -C "$stage" devsweep LICENSE
    rm -rf "$stage"
  done
}

package_zip() {
  step "App zip (the Sparkle update archive)"
  [[ -d "$APP" ]] || { echo "error: $APP not found; run app/macos/build.sh first" >&2; exit 1; }
  ditto -c -k --keepParent "$APP" "$DIST/Devsweep-$VERSION.zip"
}

package_dmg() {
  step "App disk image"
  [[ -d "$APP" ]] || { echo "error: $APP not found; run app/macos/build.sh first" >&2; exit 1; }
  local stage
  stage="$(mktemp -d)"
  ditto "$APP" "$stage/Devsweep.app"
  ln -s /Applications "$stage/Applications"
  hdiutil create -volname "Devsweep $VERSION" -srcfolder "$stage" -ov -format UDZO \
    "$DIST/Devsweep-$VERSION.dmg" >/dev/null
  rm -rf "$stage"
}

package_checksums() {
  step "checksums.txt"
  # Everything users download: the CLI tarballs, the DMG and the zip.
  (cd "$DIST" && shasum -a 256 devsweep_*.tar.gz Devsweep-*.dmg Devsweep-*.zip 2>/dev/null | sort -k2 > checksums.txt)
}

mkdir -p "$DIST"
[[ $# -gt 0 ]] || { sed -n '2,/^set -/p' "$0" | sed '$d;s/^# \{0,1\}//' >&2; exit 2; }
for what in "$@"; do
  case "$what" in
    cli) package_cli ;;
    zip) package_zip ;;
    dmg) package_dmg ;;
    checksums) package_checksums ;;
    all) package_cli; package_zip; package_dmg; package_checksums ;;
    *) echo "unknown step: $what (cli, zip, dmg, checksums, all)" >&2; exit 2 ;;
  esac
done
ls -lh "$DIST"
