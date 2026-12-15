#!/usr/bin/env bash
# Prints the install section that is appended to a release's notes.
#
#   scripts/release-notes.sh <version> <notarized|signed>
#
# The marker on the first line lets the workflow tell whether a release already
# has the section, so rebuilding a release does not duplicate it.
set -euo pipefail

[[ $# -eq 2 ]] || { echo "usage: $0 <version> <notarized|signed>" >&2; exit 2; }
VERSION="${1#v}"
TIER="$2"

case "$TIER" in
  notarized) GATEKEEPER="The app is signed with a Developer ID certificate and notarized by Apple, so it opens normally." ;;
  signed)
    GATEKEEPER="This build is **not notarized by Apple**, so macOS will say it cannot verify Devsweep the first time you open it. Open **System Settings > Privacy & Security**, scroll down to the message about Devsweep and click **Open Anyway**. You only do this once per Mac, and updates installed by Devsweep itself do not ask again."
    ;;
  *) echo "unknown tier: $TIER" >&2; exit 2 ;;
esac

cat <<NOTES
<!-- devsweep-install-notes -->
## Install

**App (macOS 26 or later, Apple silicon):** download **Devsweep-$VERSION.dmg**, open it and drag **Devsweep** to **Applications**. The app includes the command line tool and checks for updates itself, after asking you once.

$GATEKEEPER

**Command line only:** download the tarball for your Mac (**devsweep_${VERSION}_darwin_arm64.tar.gz** or **devsweep_${VERSION}_darwin_amd64.tar.gz**), or run the installer, which verifies the checksum for you:

\`\`\`sh
curl -fsSL https://raw.githubusercontent.com/isaacismaelx14/devsweep/v$VERSION/install.sh | sh
\`\`\`

**Homebrew:**

\`\`\`sh
brew install isaacismaelx14/tap/devsweep          # command line tool
brew install --cask isaacismaelx14/tap/devsweep-app   # the app, with the tool
\`\`\`

SHA-256 checksums for every file are in **checksums.txt**. \`devsweep update\` compares them before it replaces anything. They guard against corrupt or truncated downloads; they come from this same release, so they are not a signature. \`appcast.xml\` and \`Devsweep-$VERSION.zip\` are the feed and archive that the app's updater uses.
NOTES
