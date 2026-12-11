#!/bin/sh
# Prints release notes for TAG (or HEAD, before the tag exists) from the
# Conventional Commit subjects since the previous tag: features and fixes only.
set -eu

TAG="${1:?usage: scripts/release-notes.sh v0.1.5}"
REPO="${REPO:-Zynoo71/loom}"

if git rev-parse -q --verify "refs/tags/${TAG}" >/dev/null; then
    END="$TAG"
    PREVIOUS="$(git describe --tags --abbrev=0 "${TAG}^" 2>/dev/null || true)"
else
    END=HEAD
    PREVIOUS="$(git describe --tags --abbrev=0 HEAD 2>/dev/null || true)"
fi
RANGE="${PREVIOUS:+${PREVIOUS}..}${END}"

section() {
    title="$1"
    pattern="$2"
    lines="$(git log --no-merges --format=%s "$RANGE" |
        sed -nE "s/^(${pattern})(\(([^)]*)\))?!?: (.*)$/- \3: \4/p" |
        sed 's/^- : /- /')"
    if [ -n "$lines" ]; then
        printf '## %s\n\n%s\n\n' "$title" "$lines"
    fi
}

section Features feat
section Fixes 'fix|perf'

if [ -n "$PREVIOUS" ]; then
    echo "**Full Changelog**: https://github.com/${REPO}/compare/${PREVIOUS}...${TAG}"
fi
