#!/usr/bin/env bash
# Builds build/Devsweep.app: the Go CLI as a bundled helper, the SwiftUI app, the
# icon, Info.plist and fixtures for demo mode, then signs helper and app with the
# hardened runtime. One command, no Xcode GUI.
#
#   app/macos/build.sh                      # release build, signed
#   DEVSWEEP_SIGN_IDENTITY="<SHA-1 or name>" build.sh  # sign with a specific identity
#   DEVSWEEP_SIGN_IDENTITY=- build.sh       # force an ad-hoc signature
#   DEVSWEEP_VERSION=0.6.0 DEVSWEEP_BUILD=42 build.sh  # stamp a release version
#
# Environment:
#   DEVSWEEP_VERSION          CFBundleShortVersionString, and the CLI's version (default 0.0.0 / dev)
#   DEVSWEEP_BUILD            CFBundleVersion, a monotonic integer that Sparkle compares (default 1)
#   DEVSWEEP_SIGN_IDENTITY    certificate SHA-1 or name, or "-" for ad-hoc
#   DEVSWEEP_SIGN_KEYCHAIN    keychain that holds the identity (CI)
#   DEVSWEEP_SIGN_TIMESTAMP   1 to use Apple's secure timestamp, required for notarization
#   DEVSWEEP_RELEASE          1 for a release build: fail on the placeholder key, and never
#                             disable library validation (needs a signing identity with a team)
#   DEVSWEEP_FEED_URL         override SUFeedURL (testing only)
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(cd "$HERE/../.." && pwd)"
BUILD="$HERE/build"
APP="$BUILD/Devsweep.app"
BUNDLE_ID="dev.isaacmartinez.devsweep"
VERSION="${DEVSWEEP_VERSION:-0.0.0}"
BUILD_NUMBER="${DEVSWEEP_BUILD:-1}"
FEED_URL="${DEVSWEEP_FEED_URL:-https://github.com/isaacismaelx14/devsweep/releases/latest/download/appcast.xml}"
KEY_FILE="$HERE/sparkle-public-ed-key"
# Preferred default: the maintainer's "Apple Development" certificate (public
# SHA-1). Used only when it is in this keychain; otherwise sign ad-hoc so the
# build works on any Mac.
PREFERRED_IDENTITY="7D7B8E062E105A870141D4CD09A2809516F7FA54"
if [[ -n "${DEVSWEEP_SIGN_IDENTITY:-}" ]]; then
  SIGN_IDENTITY="$DEVSWEEP_SIGN_IDENTITY"
elif security find-identity -v -p codesigning 2>/dev/null | grep -q "$PREFERRED_IDENTITY"; then
  SIGN_IDENTITY="$PREFERRED_IDENTITY"
else
  SIGN_IDENTITY="-"
fi

step() { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33mwarning:\033[0m %s\n' "$*" >&2; }
die() { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }

[[ "$BUILD_NUMBER" =~ ^[0-9]+$ ]] || die "DEVSWEEP_BUILD must be an integer, got '$BUILD_NUMBER'"
[[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.-]+)?$ ]] || die "DEVSWEEP_VERSION must look like 1.2.3, got '$VERSION'"

# The Sparkle public key is committed. A placeholder means the maintainer has not
# generated the key pair yet: the build still works, but without in-app updates.
SPARKLE_KEY="$(awk '!/^[[:space:]]*(#|$)/ { gsub(/[[:space:]]/, ""); print; exit }' "$KEY_FILE" 2>/dev/null || true)"
if [[ -z "$SPARKLE_KEY" || "$SPARKLE_KEY" == REPLACE_* ]]; then
  [[ "${DEVSWEEP_RELEASE:-0}" != 1 ]] || die "app/macos/sparkle-public-ed-key is still the placeholder; see docs/releasing.md"
  warn "app/macos/sparkle-public-ed-key is the placeholder: this build has no in-app updates."
  SPARKLE_KEY=""
fi

step "Go CLI"
mkdir -p "$BUILD/helper"
# The bundled CLI reports the app's version; without one it stays "dev".
LDFLAGS="-s -w"
if [[ -n "${DEVSWEEP_VERSION:-}" ]]; then
  LDFLAGS="$LDFLAGS -X github.com/isaacismaelx14/devsweep/internal/version.Version=$VERSION"
fi
(cd "$REPO" && CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "$LDFLAGS" -o "$BUILD/helper/devsweep" ./cmd/devsweep)

step "Swift app"
swift build -c release --package-path "$HERE/Devsweep" --arch arm64
BIN_DIR="$(swift build -c release --package-path "$HERE/Devsweep" --arch arm64 --show-bin-path)"

step "Icon"
ICON_DIR="$BUILD/icon"
if [[ ! -f "$ICON_DIR/AppIcon.icns" || "$HERE/scripts/make-icon.swift" -nt "$ICON_DIR/AppIcon.icns" ]]; then
  rm -rf "$ICON_DIR" && mkdir -p "$ICON_DIR/AppIcon.iconset"
  swift "$HERE/scripts/make-icon.swift" "$ICON_DIR/icon_1024.png" >/dev/null
  for s in 16 32 128 256 512; do
    sips -z $s $s "$ICON_DIR/icon_1024.png" --out "$ICON_DIR/AppIcon.iconset/icon_${s}x${s}.png" >/dev/null
    d=$((s * 2))
    sips -z $d $d "$ICON_DIR/icon_1024.png" --out "$ICON_DIR/AppIcon.iconset/icon_${s}x${s}@2x.png" >/dev/null
  done
  iconutil -c icns "$ICON_DIR/AppIcon.iconset" -o "$ICON_DIR/AppIcon.icns"
fi

step "Bundle"
rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Helpers" "$APP/Contents/Frameworks" "$APP/Contents/Resources/Fixtures"
cp "$BIN_DIR/Devsweep" "$APP/Contents/MacOS/Devsweep"
# ditto keeps the framework's symlinks (Versions/Current, ...) intact; cp -R would not.
ditto "$BIN_DIR/Sparkle.framework" "$APP/Contents/Frameworks/Sparkle.framework"
# The helper must live here and be launched by the app: it inherits the app's Full Disk Access.
cp "$BUILD/helper/devsweep" "$APP/Contents/Helpers/devsweep"
cp "$ICON_DIR/AppIcon.icns" "$APP/Contents/Resources/AppIcon.icns"
cp "$REPO"/contract/fixtures/*.json "$REPO"/contract/fixtures/*.ndjson "$APP/Contents/Resources/Fixtures/"

cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleIdentifier</key><string>${BUNDLE_ID}</string>
  <key>CFBundleName</key><string>Devsweep</string>
  <key>CFBundleDisplayName</key><string>Devsweep</string>
  <key>CFBundleExecutable</key><string>Devsweep</string>
  <key>CFBundleIconFile</key><string>AppIcon</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>${VERSION}</string>
  <key>CFBundleVersion</key><string>${BUILD_NUMBER}</string>
  <key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
  <key>CFBundleDevelopmentRegion</key><string>en</string>
  <key>LSMinimumSystemVersion</key><string>26.0</string>
  <key>LSUIElement</key><true/>
  <key>LSApplicationCategoryType</key><string>public.app-category.developer-tools</string>
  <key>NSPrincipalClass</key><string>NSApplication</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSHumanReadableCopyright</key><string>Devsweep</string>
  <key>SUFeedURL</key><string>${FEED_URL}</string>
  <!-- SUEnableAutomaticChecks is deliberately absent: Sparkle asks the user on the second launch. -->
</dict>
</plist>
PLIST
if [[ -n "$SPARKLE_KEY" ]]; then
  /usr/libexec/PlistBuddy -c "Add :SUPublicEDKey string $SPARKLE_KEY" "$APP/Contents/Info.plist"
fi

step "Sign with identity: $SIGN_IDENTITY"
SIGN=(codesign --force --options runtime --sign "$SIGN_IDENTITY")
if [[ "${DEVSWEEP_SIGN_TIMESTAMP:-0}" == 1 ]]; then SIGN+=(--timestamp); else SIGN+=(--timestamp=none); fi
[[ -n "${DEVSWEEP_SIGN_KEYCHAIN:-}" ]] && SIGN+=(--keychain "$DEVSWEEP_SIGN_KEYCHAIN")

# Inside out: Sparkle's nested code first, as its documentation describes, then
# the helper, then the app. Signing the outer bundle last seals the inner ones.
SPARKLE="$(cd "$APP/Contents/Frameworks/Sparkle.framework/Versions/Current" && pwd -P)"
"${SIGN[@]}" "$SPARKLE/XPCServices/Installer.xpc"
"${SIGN[@]}" --preserve-metadata=entitlements "$SPARKLE/XPCServices/Downloader.xpc"
"${SIGN[@]}" "$SPARKLE/Autoupdate"
"${SIGN[@]}" "$SPARKLE/Updater.app"
"${SIGN[@]}" "$APP/Contents/Frameworks/Sparkle.framework"
"${SIGN[@]}" --identifier "${BUNDLE_ID}.helper" "$APP/Contents/Helpers/devsweep"

# The hardened runtime only loads frameworks signed by the same team as the app.
# An identity without a team (ad-hoc, or a self-signed certificate) cannot satisfy
# that, so such a build, which could never be notarized anyway, opts out of library
# validation. Developer ID and Apple Development builds do not need this.
APP_SIGN=("${SIGN[@]}" --identifier "$BUNDLE_ID")
if codesign -dv "$APP/Contents/Frameworks/Sparkle.framework" 2>&1 | grep -q 'TeamIdentifier=not set'; then
  [[ "${DEVSWEEP_RELEASE:-0}" != 1 ]] || die "a release build needs a signing identity with a team (Developer ID or Apple Development); an ad-hoc or self-signed build would have to disable library validation"
  warn "the signing identity has no team, so library validation is disabled for this build. Local use only."
  ENTITLEMENTS="$BUILD/no-team.entitlements"
  cat > "$ENTITLEMENTS" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>com.apple.security.cs.disable-library-validation</key><true/>
</dict>
</plist>
PLIST
  APP_SIGN+=(--entitlements "$ENTITLEMENTS")
fi
"${APP_SIGN[@]}" "$APP"
codesign --verify -vv --deep --strict "$APP"

step "Done: $APP (version $VERSION, build $BUILD_NUMBER)"
