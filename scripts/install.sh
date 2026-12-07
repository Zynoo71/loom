#!/bin/sh
set -eu

REPO="${LOOM_REPO:-Zynoo71/loom}"
MANIFEST_URL="${LOOM_MANIFEST_URL:-https://github.com/${REPO}/releases/latest/download/latest.json}"
TARGET_APP="/Applications/Loom.app"
BIN_DIR="${HOME}/.local/bin"
LOGIN_ITEM="${HOME}/Library/LaunchAgents/io.github.zynoo71.loom.plist"

if [ "$(uname -s)" != "Darwin" ]; then
    echo "loom: this installer is for macOS; on Linux build the CLI with 'make build'." >&2
    exit 1
fi
if [ "$(uname -m)" != "arm64" ]; then
    echo "loom: Loom.app requires Apple Silicon (arm64)." >&2
    exit 1
fi

TMP_DIR="$(mktemp -d /tmp/loom-install.XXXXXX)"
cleanup() { rm -rf "$TMP_DIR"; }
trap cleanup EXIT INT TERM

echo "Fetching latest Loom release…"
curl -fsSL "$MANIFEST_URL" -o "${TMP_DIR}/latest.json"

VERSION="$(plutil -extract version raw -o - "${TMP_DIR}/latest.json")"
DOWNLOAD_URL="$(plutil -extract url raw -o - "${TMP_DIR}/latest.json")"
EXPECTED_SHA="$(plutil -extract sha256 raw -o - "${TMP_DIR}/latest.json" | tr '[:upper:]' '[:lower:]')"

echo "Downloading Loom v${VERSION}…"
curl -fL --progress-bar "$DOWNLOAD_URL" -o "${TMP_DIR}/Loom.zip"

ACTUAL_SHA="$(shasum -a 256 "${TMP_DIR}/Loom.zip" | awk '{print $1}' | tr '[:upper:]' '[:lower:]')"
if [ "$ACTUAL_SHA" != "$EXPECTED_SHA" ]; then
    echo "loom: SHA-256 mismatch (got ${ACTUAL_SHA}, want ${EXPECTED_SHA})" >&2
    exit 1
fi

ditto -x -k "${TMP_DIR}/Loom.zip" "${TMP_DIR}/unpacked"
STAGED_APP="${TMP_DIR}/unpacked/Loom.app"
codesign --verify --deep --strict "$STAGED_APP"

if pgrep -x Loom >/dev/null 2>&1; then
    pkill -x Loom || true
    i=0
    while pgrep -x Loom >/dev/null 2>&1 && [ "$i" -lt 100 ]; do
        sleep 0.1
        i=$((i + 1))
    done
fi

BACKUP_APP=""
if [ -e "$TARGET_APP" ]; then
    BACKUP_APP="${TARGET_APP}.previous.$$"
    mv "$TARGET_APP" "$BACKUP_APP"
fi

if mv "$STAGED_APP" "$TARGET_APP"; then
    [ -n "$BACKUP_APP" ] && rm -rf "$BACKUP_APP"
else
    [ -n "$BACKUP_APP" ] && mv "$BACKUP_APP" "$TARGET_APP"
    echo "loom: failed to install into ${TARGET_APP}" >&2
    exit 1
fi

mkdir -p "$BIN_DIR"
ln -sf "${TARGET_APP}/Contents/Helpers/loom" "${BIN_DIR}/loom"

if [ -f "$LOGIN_ITEM" ]; then
    launchctl bootout "gui/$(id -u)/io.github.zynoo71.loom" 2>/dev/null || true
    launchctl bootstrap "gui/$(id -u)" "$LOGIN_ITEM"
else
    open "$TARGET_APP"
fi

echo "Installed Loom v${VERSION} to ${TARGET_APP} (CLI: ${BIN_DIR}/loom)."
