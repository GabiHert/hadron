#!/usr/bin/env bash
# Puts the voice helpers into Hadron.app: the Kokoro voice worker (hadron-tts) with the
# sherpa-onnx and onnxruntime dylibs it needs in Contents/Frameworks, the speech worker
# (hadron-stt) and the microphone helper (hadron-mic). Each is signed ad hoc before the app is.
# The idea of copying the dylibs and pointing the rpath at Frameworks comes from quant's
# fixup-macos-dylibs.sh (MIT, see NOTICE.md).
set -euo pipefail
cd "$(dirname "$0")/.."
APP="${1:-build/bin/Hadron.app}"
MACOS="$APP/Contents/MacOS"
FW="$APP/Contents/Frameworks"
LIB="$(go env GOMODCACHE)/github.com/k2-fsa/sherpa-onnx-go-macos@v1.13.3/lib/aarch64-apple-darwin"

mkdir -p "$FW"
cp build/helpers/hadron-tts build/helpers/hadron-stt helpers/mic/build/hadron-mic "$MACOS/"
for d in libsherpa-onnx-c-api.dylib libonnxruntime.1.24.4.dylib; do
  cp "$LIB/$d" "$FW/$d"
  chmod u+w "$FW/$d"
  codesign -f -s - "$FW/$d"
done
# The worker was linked with an rpath into the Go module cache; point it at Frameworks instead.
for rp in $(otool -l "$MACOS/hadron-tts" | awk '/LC_RPATH/{f=1} f&&/ path /{print $2; f=0}'); do
  install_name_tool -delete_rpath "$rp" "$MACOS/hadron-tts"
done
install_name_tool -add_rpath "@executable_path/../Frameworks" "$MACOS/hadron-tts"
codesign -f -s - --identifier tech.bhlabs.hadron.tts "$MACOS/hadron-tts"
codesign -f -s - --identifier tech.bhlabs.hadron.stt "$MACOS/hadron-stt"
codesign -f -s - --identifier tech.bhlabs.hadron.mic "$MACOS/hadron-mic"
echo "bundle-voice: helpers in $MACOS, dylibs in $FW"
