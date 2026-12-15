#!/usr/bin/env bash
# Submits an artifact to Apple's notary service, waits for the verdict, and
# staples the ticket.
#
#   scripts/notarize.sh <artifact-to-submit> [<path-to-staple>]
#
# For an app, submit a zip of it and staple the .app. For a DMG, submit and
# staple the same file (the default).
#
# Environment: NOTARY_APPLE_ID, NOTARY_PASSWORD (an app-specific password) and
# NOTARY_TEAM_ID, and NOTARY_KEYCHAIN, the path of a keychain that is already
# unlocked (CI's temporary one). The credentials are saved there as a notarytool
# profile, the password through stdin, so it never appears on a command line.
set -euo pipefail

[[ $# -ge 1 && $# -le 2 ]] || { echo "usage: $0 <artifact-to-submit> [<path-to-staple>]" >&2; exit 2; }
SUBMIT="$1"
STAPLE="${2:-$1}"
: "${NOTARY_APPLE_ID:?}" "${NOTARY_PASSWORD:?}" "${NOTARY_TEAM_ID:?}" "${NOTARY_KEYCHAIN:?}"
PROFILE="devsweep-notary"

# With --apple-id and --team-id given and no --password, notarytool asks for the
# password; piping it answers that prompt.
printf '%s\n' "$NOTARY_PASSWORD" | xcrun notarytool store-credentials "$PROFILE" \
  --apple-id "$NOTARY_APPLE_ID" --team-id "$NOTARY_TEAM_ID" --keychain "$NOTARY_KEYCHAIN" >/dev/null
unset NOTARY_PASSWORD

LOG="$(mktemp)"
trap 'rm -f "$LOG"' EXIT
xcrun notarytool submit "$SUBMIT" --wait --keychain-profile "$PROFILE" --keychain "$NOTARY_KEYCHAIN" | tee "$LOG"
# notarytool can exit 0 for a rejected submission, so read the verdict itself.
if ! grep -q 'status: Accepted' "$LOG"; then
  echo "error: Apple did not accept $SUBMIT" >&2
  exit 1
fi
xcrun stapler staple "$STAPLE"
