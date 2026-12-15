#!/bin/sh
# Installs devsweep from a GitHub release, for people who do not use Homebrew.
#
#   curl -fsSL https://raw.githubusercontent.com/isaacismaelx14/devsweep/main/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/isaacismaelx14/devsweep/main/install.sh | sh -s -- --app
#
# Default: installs the command line tool to ~/.local/bin.
# With --app: installs Devsweep.app to /Applications and links its bundled CLI
# into ~/.local/bin as `devsweep`.
#
# Downloads use HTTPS only. Each one is compared with the release's
# checksums.txt (an integrity check against corrupt or truncated downloads, not a
# signature: the file comes from the same release), and nothing is
# installed if it does not match. sudo is used only if /Applications is not
# writable by you, and the script says so before it does.
set -eu

REPO="isaacismaelx14/devsweep"
# Where releases live. Overridable so the script can be tested against a local
# directory (a file:// URL), never needed otherwise.
BASE_URL="${DEVSWEEP_BASE_URL:-https://github.com/$REPO/releases}"
# HTTPS only, including after redirects. The one exception is a file:// test
# directory chosen with DEVSWEEP_BASE_URL.
case "$BASE_URL" in
  file://*) PROTO='=file' ;;
  *) PROTO='=https' ;;
esac
# Likewise for the app's destination.

MODE=cli
VERSION=""
BIN_DIR="${HOME}/.local/bin"
APP_DIR="${DEVSWEEP_APP_DIR:-/Applications}"

usage() {
  cat <<'USAGE'
Usage: install.sh [--app] [--version X.Y.Z] [--bin-dir DIR]

  --app             install Devsweep.app to /Applications (macOS 26+, Apple silicon)
                    and link its bundled CLI into the bin directory
  --version X.Y.Z   install this release instead of the latest
  --bin-dir DIR     where the `devsweep` command goes (default ~/.local/bin)
  -h, --help        show this help
USAGE
}

# Every request goes through here, so none can fall back to plain http.
fetch_url() { curl --proto "$PROTO" --proto-redir '=https' "$@"; }

say() { printf '%s\n' "$*"; }
die() { printf 'install.sh: %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case "$1" in
    --app) MODE=app ;;
    --version) [ $# -ge 2 ] || die "--version needs a value"; VERSION="${2#v}"; shift ;;
    --bin-dir) [ $# -ge 2 ] || die "--bin-dir needs a value"; BIN_DIR="$2"; shift ;;
    -h | --help) usage; exit 0 ;;
    *) usage >&2; die "unknown option: $1" ;;
  esac
  shift
done

[ "$(uname -s)" = Darwin ] || die "devsweep only supports macOS"
command -v curl >/dev/null 2>&1 || die "curl is required"
command -v shasum >/dev/null 2>&1 || die "shasum is required"

case "$(uname -m)" in
  arm64) ARCH=arm64 ;;
  x86_64) ARCH=amd64 ;;
  *) die "unsupported architecture: $(uname -m)" ;;
esac

if [ "$MODE" = app ]; then
  [ "$ARCH" = arm64 ] || die "the app needs Apple silicon; install the command line tool without --app"
  major="$(sw_vers -productVersion | cut -d. -f1)"
  [ "$major" -ge 26 ] || die "the app needs macOS 26 or later (this is $(sw_vers -productVersion))"
fi

TMP="$(mktemp -d "${TMPDIR:-/tmp}/devsweep-install.XXXXXX")"
MOUNT=""
cleanup() {
  if [ -n "$MOUNT" ]; then hdiutil detach "$MOUNT" -quiet >/dev/null 2>&1 || true; fi
  rm -rf "$TMP"
}
trap cleanup EXIT INT TERM

# Without --version, follow the "latest" redirect to learn the newest tag. That
# is a plain github.com request: no API, no rate limit, nothing parsed.
if [ -z "$VERSION" ]; then
  final="$(fetch_url -fsSL -o /dev/null -w '%{url_effective}' "$BASE_URL/latest")" || die "could not reach GitHub"
  case "$final" in
    */tag/v*) VERSION="${final##*/tag/v}" ;;
    *) die "no release has been published yet" ;;
  esac
fi
say "Installing devsweep $VERSION"

DOWNLOAD="$BASE_URL/download/v$VERSION"

fetch() { # fetch FILE: download it into $TMP and fail with a clear message
  fetch_url -fsSL -o "$TMP/$1" "$DOWNLOAD/$1" || die "could not download $1 from $DOWNLOAD"
}

verify() { # verify FILE: compare its sha256 with the release's checksums.txt
  want="$(awk -v f="$1" '$2 == f || $2 == "*" f { print $1; exit }' "$TMP/checksums.txt")"
  [ -n "$want" ] || die "checksums.txt has no entry for $1"
  got="$(shasum -a 256 "$TMP/$1" | awk '{ print $1 }')"
  [ "$want" = "$got" ] || die "checksum mismatch for $1 (expected $want, got $got); nothing was installed"
}

link_cli() { # link_cli TARGET: point $BIN_DIR/devsweep at the app's bundled CLI
  mkdir -p "$BIN_DIR"
  if [ -e "$BIN_DIR/devsweep" ] && [ ! -L "$BIN_DIR/devsweep" ]; then
    say "Left $BIN_DIR/devsweep alone: it is a regular file, not a link. Remove it to use the app's CLI."
    return
  fi
  ln -sf "$1" "$BIN_DIR/devsweep"
  say "Linked $BIN_DIR/devsweep -> $1"
}

path_hint() {
  case ":$PATH:" in
    *":$BIN_DIR:"*) ;;
    *) say "Note: $BIN_DIR is not on your PATH. Add this to your shell profile:"
       say "  export PATH=\"$BIN_DIR:\$PATH\"" ;;
  esac
}

fetch checksums.txt

if [ "$MODE" = cli ]; then
  TARBALL="devsweep_${VERSION}_darwin_${ARCH}.tar.gz"
  fetch "$TARBALL"
  verify "$TARBALL"
  tar -xzf "$TMP/$TARBALL" -C "$TMP" devsweep
  mkdir -p "$BIN_DIR"
  # Write next to the destination, then rename: the swap is atomic.
  cp "$TMP/devsweep" "$BIN_DIR/.devsweep.new"
  chmod 0755 "$BIN_DIR/.devsweep.new"
  mv -f "$BIN_DIR/.devsweep.new" "$BIN_DIR/devsweep"
  say "Installed $BIN_DIR/devsweep"
  path_hint
  "$BIN_DIR/devsweep" version
  exit 0
fi

DMG="Devsweep-$VERSION.dmg"
fetch "$DMG"
verify "$DMG"
MOUNT="$TMP/mount"
mkdir "$MOUNT"
hdiutil attach "$TMP/$DMG" -nobrowse -readonly -quiet -mountpoint "$MOUNT" || die "could not open $DMG"
[ -d "$MOUNT/Devsweep.app" ] || die "$DMG does not contain Devsweep.app"

if pgrep -x Devsweep >/dev/null 2>&1; then
  die "Devsweep is running. Quit it from its menu bar icon and run this again."
fi

if [ -w "$APP_DIR" ]; then
  SUDO=""
else
  say "$APP_DIR is not writable by your user, so installing the app needs administrator rights."
  say "sudo will ask for your password, and is used only to copy Devsweep.app into $APP_DIR."
  SUDO="sudo"
fi

# Copy to a staging name first, move the old app aside, then move the new one in.
# If any step fails, the old app is put back, so a failed install never leaves
# you without an app. (A hard kill in the middle can leave the old app under its
# hidden .Devsweep.app.old name.)
STAGING="$APP_DIR/.Devsweep.app.new"
BACKUP="$APP_DIR/.Devsweep.app.old"
FINAL="$APP_DIR/Devsweep.app"
$SUDO rm -rf "$STAGING" "$BACKUP"
if ! $SUDO ditto "$MOUNT/Devsweep.app" "$STAGING"; then
  $SUDO rm -rf "$STAGING"
  die "could not copy Devsweep.app into $APP_DIR; nothing was changed"
fi
if [ -e "$FINAL" ] && ! $SUDO mv "$FINAL" "$BACKUP"; then
  $SUDO rm -rf "$STAGING"
  die "could not move the existing Devsweep.app aside; nothing was changed"
fi
if ! $SUDO mv "$STAGING" "$FINAL"; then
  $SUDO rm -rf "$STAGING"
  if [ -e "$BACKUP" ]; then $SUDO mv "$BACKUP" "$FINAL" || true; fi
  die "could not move the new Devsweep.app into place; the previous one was restored"
fi
$SUDO rm -rf "$BACKUP"
say "Installed $FINAL"

link_cli "$FINAL/Contents/Helpers/devsweep"
path_hint
say "Open Devsweep from Applications."
