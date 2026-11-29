#!/usr/bin/env bash
# Turns a built Hadron.app into "Hadron Demo" (make demo): its own name and bundle identifier, so
# macOS keeps its permissions (Documents folder, microphone, notifications) apart from the installed
# Hadron's. With one identifier for both, allowing either one took the grant away from the other.
# A demo never updates itself into a release: the updater refuses another identifier.
set -euo pipefail
APP="${1:-build/bin/Hadron.app}"
P="$APP/Contents/Info.plist"
plutil -replace CFBundleIdentifier -string tech.bhlabs.hadron.demo "$P"
plutil -replace CFBundleName -string "Hadron Demo" "$P"
plutil -replace CFBundleDisplayName -string "Hadron Demo" "$P"
echo "demo-bundle: $APP is Hadron Demo (tech.bhlabs.hadron.demo)"
