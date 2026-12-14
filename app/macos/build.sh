#!/usr/bin/env bash
# Builds build/Devsweep.app: the Go CLI as a bundled helper, the SwiftUI app, the
# icon, Info.plist and fixtures for demo mode, then signs helper and app with the
# hardened runtime. One command, no Xcode GUI.
#
#   app/macos/build.sh                      # release build, signed
#   DEVSWEEP_SIGN_IDENTITY="<SHA-1 or name>" build.sh  # sign with a specific identity
#   DEVSWEEP_SIGN_IDENTITY=- build.sh       # force an ad-hoc signature
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(cd "$HERE/../.." && pwd)"
BUILD="$HERE/build"
APP="$BUILD/Devsweep.app"
BUNDLE_ID="dev.isaacmartinez.devsweep"
VERSION="${DEVSWEEP_VERSION:-0.1.0}"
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

step "Go CLI"
mkdir -p "$BUILD/helper"
(cd "$REPO" && CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o "$BUILD/helper/devsweep" ./cmd/devsweep)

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
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Helpers" "$APP/Contents/Resources/Fixtures"
cp "$BIN_DIR/Devsweep" "$APP/Contents/MacOS/Devsweep"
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
  <key>CFBundleVersion</key><string>${VERSION}</string>
  <key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
  <key>CFBundleDevelopmentRegion</key><string>en</string>
  <key>LSMinimumSystemVersion</key><string>26.0</string>
  <key>LSUIElement</key><true/>
  <key>LSApplicationCategoryType</key><string>public.app-category.developer-tools</string>
  <key>NSPrincipalClass</key><string>NSApplication</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSHumanReadableCopyright</key><string>Devsweep</string>
</dict>
</plist>
PLIST

step "Sign (helper first, then app) with identity: $SIGN_IDENTITY"
codesign --force --options runtime --timestamp=none \
  --identifier "${BUNDLE_ID}.helper" --sign "$SIGN_IDENTITY" "$APP/Contents/Helpers/devsweep"
codesign --force --options runtime --timestamp=none \
  --identifier "$BUNDLE_ID" --sign "$SIGN_IDENTITY" "$APP"
codesign --verify -vv --deep --strict "$APP"

step "Done: $APP"
