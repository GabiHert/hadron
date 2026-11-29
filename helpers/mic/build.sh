#!/usr/bin/env bash
# Builds hadron-mic, the microphone helper for dictation. Adapted from Phonon's audiocap build.
set -euo pipefail
cd "$(dirname "$0")"
mkdir -p build
swiftc -O -swift-version 5 -target arm64-apple-macos14.0 \
  -framework AVFoundation \
  -Xlinker -sectcreate -Xlinker __TEXT -Xlinker __info_plist -Xlinker Info.plist \
  Sources/*.swift -o build/hadron-mic
codesign -f -s - --identifier tech.bhlabs.hadron.mic build/hadron-mic
echo "built $(pwd)/build/hadron-mic"
