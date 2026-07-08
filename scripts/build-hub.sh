#!/usr/bin/env bash
# Сборка single-binary hub (spec_6): admin → embed в hub/backend → bin/ledcast-hub.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
GO="${GO:-$HOME/.go-sdk/go/bin/go}"
command -v "$GO" >/dev/null 2>&1 || GO=go

echo "==> build hub admin"
( cd "$ROOT/hub/admin" && npm run build )

echo "==> sync hub admin dist -> hub backend embed"
ADEST="$ROOT/hub/backend/internal/static/admin"
rm -rf "$ADEST"
mkdir -p "$ADEST"
cp -R "$ROOT/hub/admin/dist/." "$ADEST/"

echo "==> build hub backend binary"
VERSION="$(date -u +%Y%m%d-%H%M%S)"
EXT=""; [ "$("$GO" env GOOS)" = "windows" ] && EXT=".exe"
OUT="$ROOT/bin/ledcast-hub$EXT"
( cd "$ROOT/hub/backend" && "$GO" build -ldflags "-X main.version=$VERSION" -o "$OUT" ./cmd/ledcast-hub )

echo "==> done: $OUT (version $VERSION)"
