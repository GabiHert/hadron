#!/usr/bin/env bash
# Prints the SHA-1 of the "Hadron Local Signing" code-signing identity, or "-" (ad hoc) when the
# keychain does not have it. Adapted from Phonon's signing-identity.sh.
set -uo pipefail
hash="$(security find-identity -v -p codesigning 2>/dev/null | awk -v n='"Hadron Local Signing"' 'index($0, n) {print $2; exit}')"
echo "${hash:--}"
