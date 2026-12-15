#!/usr/bin/env bash
# Fails unless the Sparkle private key in $SPARKLE_PRIVATE_KEY is the pair of the
# public key committed in app/macos/sparkle-public-ed-key. It signs a scratch
# file with the private key and verifies the signature against the committed
# public key, so a wrong secret is caught before a release is built, not after
# users' apps reject its feed.
#
#   SPARKLE_PRIVATE_KEY=... scripts/check-sparkle-key.sh <sign_update> [public-key-file]
#
# The private key is only ever passed on a pipe. It is never printed, never put
# on a command line and never written to disk.
set -euo pipefail

SIGN_UPDATE="${1:?usage: $0 <path-to-sign_update> [public-key-file]}"
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
KEY_FILE="${2:-$HERE/../app/macos/sparkle-public-ed-key}"
: "${SPARKLE_PRIVATE_KEY:?SPARKLE_PRIVATE_KEY is not set}"

PUBLIC="$(awk '!/^[[:space:]]*(#|$)/ { gsub(/[[:space:]]/, ""); print; exit }' "$KEY_FILE")"
if [[ -z "$PUBLIC" || "$PUBLIC" == REPLACE_* ]]; then
  echo "error: $KEY_FILE still holds the placeholder; commit your Sparkle public key first" >&2
  exit 1
fi

SCRATCH="$(mktemp -d)"
trap 'rm -rf "$SCRATCH"' EXIT
printf 'devsweep sparkle key check\n' > "$SCRATCH/data"

# 2>/dev/null: sign_update's complaints about a bad key must not echo anything derived from it.
if ! SIGNATURE="$(printf '%s' "$SPARKLE_PRIVATE_KEY" | "$SIGN_UPDATE" --ed-key-file - -p "$SCRATCH/data" 2>/dev/null)" || [[ -z "$SIGNATURE" ]]; then
  echo "error: SPARKLE_PRIVATE_KEY could not be used to sign (is it the output of generate_keys -x?)" >&2
  exit 1
fi

if ! swift "$HERE/verify-ed25519.swift" "$PUBLIC" "$SIGNATURE" "$SCRATCH/data"; then
  echo "error: SPARKLE_PRIVATE_KEY does not match app/macos/sparkle-public-ed-key." >&2
  echo "       Installed apps would reject this release's update feed. Fix the secret or the committed key." >&2
  exit 1
fi
echo "SPARKLE_PRIVATE_KEY matches app/macos/sparkle-public-ed-key"
