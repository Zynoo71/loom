#!/bin/sh
set -eu

REPO="${REPO:-Zynoo71/loom}"
VERSION="${VERSION:-}"
NOTES="${NOTES:-}"
PUBLISH="${PUBLISH:-0}"
MIN_MACOS="${MIN_MACOS:-26.0}"

if [ -z "$VERSION" ]; then
    echo "usage: VERSION=0.1.0 [NOTES='...'] [PUBLISH=1] scripts/release.sh" >&2
    exit 1
fi
VERSION="${VERSION#v}"
TAG="v${VERSION}"

OUT_DIR="bin/release"
ZIP_NAME="Loom-${VERSION}-arm64.zip"
DMG_NAME="Loom-${VERSION}.dmg"
ZIP_PATH="${OUT_DIR}/${ZIP_NAME}"
DMG_PATH="${OUT_DIR}/${DMG_NAME}"

if [ -z "$NOTES" ]; then
    NOTES="$(sh scripts/release-notes.sh "$TAG")"
fi

make dmg VERSION="$VERSION"
printf '%s\n' "$NOTES" > bin/release-notes.md

rm -rf "$OUT_DIR"
mkdir -p "$OUT_DIR"

ditto -c -k --keepParent bin/Loom.app "$ZIP_PATH"
cp "bin/${DMG_NAME}" "$DMG_PATH"

ZIP_SHA="$(shasum -a 256 "$ZIP_PATH" | awk '{print $1}')"
(cd "$OUT_DIR" && shasum -a 256 "$ZIP_NAME" "$DMG_NAME" > SHA256SUMS.txt)

PUBLISHED_AT="$(date -u +"%Y-%m-%dT%H:%M:%SZ")"
DOWNLOAD_URL="https://github.com/${REPO}/releases/download/${TAG}/${ZIP_NAME}"
RELEASE_URL="https://github.com/${REPO}/releases/tag/${TAG}"

python3 - "$VERSION" "$PUBLISHED_AT" "$MIN_MACOS" "$DOWNLOAD_URL" "$ZIP_SHA" "$NOTES" "$RELEASE_URL" "${OUT_DIR}/latest.json" <<'PY'
import json, sys

version, published_at, min_macos, url, sha256, notes, release_url, out_path = sys.argv[1:]
manifest = {
    "version": version,
    "published_at": published_at,
    "min_macos": min_macos,
    "url": url,
    "sha256": sha256,
    "release_url": release_url,
}
entries = [
    line.removeprefix("- ").strip()
    for line in notes.splitlines()
    if line.strip() and not line.startswith(("#", "**Full Changelog"))
]
if entries:
    manifest["notes"] = "\n".join(entries)
with open(out_path, "w", encoding="utf-8") as handle:
    json.dump(manifest, handle, indent=2, ensure_ascii=False)
    handle.write("\n")
PY

echo "Built release assets in ${OUT_DIR}:"
ls -lh "$OUT_DIR"

if [ "$PUBLISH" = "1" ]; then
    if ! command -v gh >/dev/null 2>&1; then
        echo "gh CLI is required to publish (brew install gh)" >&2
        exit 1
    fi
    if ! git rev-parse -q --verify "refs/tags/${TAG}" >/dev/null; then
        git tag -a "$TAG" -m "Release ${TAG}"
    fi
    git push origin "$TAG"
    gh release create "$TAG" "$ZIP_PATH" "$DMG_PATH" "${OUT_DIR}/SHA256SUMS.txt" "${OUT_DIR}/latest.json" \
        --repo "$REPO" --title "Loom ${TAG}" --notes-file bin/release-notes.md
fi
