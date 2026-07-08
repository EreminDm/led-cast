#!/usr/bin/env bash
# Сборка single-binary: renderer (+admin позже) → embed в backend → бинарь.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
GO="${GO:-$HOME/.go-sdk/go/bin/go}"
command -v "$GO" >/dev/null 2>&1 || GO=go

echo "==> build renderer"
( cd "$ROOT/renderer" && npm run build )

echo "==> sync renderer dist -> backend embed"
DEST="$ROOT/backend/internal/static/dist"
rm -rf "$DEST"
mkdir -p "$DEST"
cp -R "$ROOT/renderer/dist/." "$DEST/"

echo "==> build admin"
( cd "$ROOT/admin" && npm run build )

echo "==> sync admin dist -> backend embed"
ADEST="$ROOT/backend/internal/static/admin"
rm -rf "$ADEST"
mkdir -p "$ADEST"
cp -R "$ROOT/admin/dist/." "$ADEST/"

echo "==> build backend binary"
VERSION="$(date -u +%Y%m%d-%H%M%S)"
# .exe для Windows-таргета (GOOS=windows ./scripts/build.sh).
EXT=""; [ "$("$GO" env GOOS)" = "windows" ] && EXT=".exe"
OUT="$ROOT/bin/ledcast$EXT"
( cd "$ROOT/backend" && "$GO" build -ldflags "-X main.version=$VERSION" -o "$OUT" ./cmd/ledcast )

echo "==> done: $OUT (version $VERSION)"
