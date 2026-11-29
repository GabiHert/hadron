#!/usr/bin/env bash
# Prints the size and sha256 of the speech model files from Hugging Face's listing, for
# internal/voice/models.go. Pins are copied from this output, never typed by hand.
set -euo pipefail
pin() { # repo file
  curl -fsSL "https://huggingface.co/api/models/$1/tree/main" | python3 -c "
import json,sys
for f in json.load(sys.stdin):
    if f['path'] == '$2':
        print('$2', 'size', f['size'], 'sha256', f['lfs']['oid'])"
}
pin ggerganov/whisper.cpp ggml-small.en-q5_1.bin
pin ggml-org/whisper-vad ggml-silero-v5.1.2.bin
# The Kokoro voice, from GitHub's own asset digest.
curl -fsSL "https://api.github.com/repos/k2-fsa/sherpa-onnx/releases/tags/tts-models" | python3 -c "
import json,sys
for a in json.load(sys.stdin)['assets']:
    if a['name'] == 'kokoro-int8-multi-lang-v1_0.tar.bz2':
        print(a['name'], 'size', a['size'], 'sha256', a['digest'].removeprefix('sha256:'))"
