# Build steps adapted from Deputy's Makefile (itself from Notted and github.com/brienze1/quant, MIT); see NOTICE.md.
export PATH := $(HOME)/.gvm/pkgsets/go1.26.5/global/bin:$(HOME)/.gvm/gos/go1.26.5/bin:$(HOME)/.nvm/versions/node/v24.16.0/bin:$(PATH)
.PHONY: dev build demo release test test-go test-fe voice-smoke stt mic tts
APP := build/bin/Hadron.app
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
# make build REMOTE_SERVER=https://... bakes the phone app's mailbox server into this build.
# Empty means remote access reports itself unavailable.
REMOTE_SERVER ?=

dev:
	wails dev

# VERSION is baked into the binary: make build VERSION=v0.0.1-test
build: stt tts mic
	MACOSX_DEPLOYMENT_TARGET=14.0 CGO_CFLAGS=-mmacosx-version-min=14.0 CGO_LDFLAGS=-mmacosx-version-min=14.0 wails build -platform darwin/arm64 -ldflags "-X github.com/GabiHert/hadron/internal/run.Version=$(VERSION) -X github.com/GabiHert/hadron/internal/remote.DefaultServer=$(REMOTE_SERVER)"
	touch frontend/dist/.gitkeep
	bash scripts/bundle-voice.sh $(APP)
	if [ -n "$(DEMO)" ]; then bash scripts/demo-bundle.sh $(APP); fi
	bash scripts/sign-bundle.sh $(APP)
	DEMO=$(DEMO) bash scripts/check-bundle.sh $(APP)

# make demo builds the same app as "Hadron Demo" (tech.bhlabs.hadron.demo), so a demo running beside
# the installed Hadron has its own macOS permissions instead of taking the installed app's away.
demo:
	$(MAKE) build DEMO=1

# make release builds Hadron, tags it and publishes a GitHub Release (see scripts/release.sh).
# make release V=v0.1.0 picks the version; without V it is the next patch after the newest tag.
release:
	bash scripts/release.sh $(V)

test-go:
	go vet ./...
	go test -race ./...

test-fe:
	npm --prefix frontend ci
	npm --prefix frontend run typecheck
	npm --prefix frontend test

test: test-go test-fe

# make voice-smoke speaks a test line with each real voice engine (it makes sound). Kokoro is
# tried at KOKORO_URL; set it empty to skip. Uses a temporary HADRON_HOME.
KOKORO_URL ?= http://127.0.0.1:8880
voice-smoke:
	HADRON_HOME=$$(mktemp -d) HADRON_VOICE_SMOKE=1 HADRON_VOICE_KOKORO=$(KOKORO_URL) go test -count=1 -run Smoke -v ./internal/voice

# make stt builds whisper.cpp (once per pinned version, with few parallel jobs) and the speech
# worker with it. make mic builds the microphone helper. Both go into the bundle with make build.
stt:
	bash scripts/build-whisper.sh
	MACOSX_DEPLOYMENT_TARGET=14.0 CGO_CFLAGS=-mmacosx-version-min=14.0 CGO_LDFLAGS=-mmacosx-version-min=14.0 go build -tags whisper -o build/helpers/hadron-stt ./cmd/hadron-stt

mic:
	bash helpers/mic/build.sh

# make tts builds Hadron's own Kokoro voice worker on sherpa-onnx (its dylibs come from the Go
# module cache and are copied into the bundle by scripts/bundle-voice.sh).
tts:
	MACOSX_DEPLOYMENT_TARGET=14.0 CGO_CFLAGS=-mmacosx-version-min=14.0 CGO_LDFLAGS=-mmacosx-version-min=14.0 go build -tags sherpa -o build/helpers/hadron-tts ./cmd/hadron-tts
