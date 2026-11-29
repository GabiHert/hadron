#!/usr/bin/env bash
# Signs the built Hadron.app inside-out. Adapted from Deputy's and Phonon's sign-bundle.sh.
#
# With SIGN_IDENTITY set (a "Developer ID Application: ..." name or its SHA-1) it signs the app with
# that identity, the hardened runtime, a secure timestamp and build/darwin/entitlements.plist, which
# notarization needs. Otherwise it signs with "Hadron Local Signing" when the keychain has it
# (scripts/create-signing-identity.sh makes it once), so macOS keeps Hadron's grants across builds,
# and ad hoc when it does not.
set -euo pipefail
cd "$(dirname "$0")/.."
APP="${1:-build/bin/Hadron.app}"
C="$APP/Contents"
if [ -n "${SIGN_IDENTITY:-}" ]; then
  echo "sign-bundle: signing with $SIGN_IDENTITY (hardened runtime)"
  codesign -f -s "$SIGN_IDENTITY" --options runtime --timestamp --entitlements build/darwin/entitlements.plist "$APP"
  exit 0
fi
id="$(bash scripts/signing-identity.sh)"
if [ "$id" = "-" ]; then
  echo 'sign-bundle: signing ad hoc (no "Hadron Local Signing" certificate; macOS asks for its permissions again after each build until bash scripts/create-signing-identity.sh makes one)'
else
  echo 'sign-bundle: signing with "Hadron Local Signing"'
fi
for lib in "$C"/Frameworks/*.dylib; do
  [ -e "$lib" ] || continue
  codesign -f -s "$id" "$lib"
done
for h in tts stt mic; do
  [ -e "$C/MacOS/hadron-$h" ] || continue
  codesign -f -s "$id" --identifier "tech.bhlabs.hadron.$h" "$C/MacOS/hadron-$h"
done
codesign -f -s "$id" "$APP"
