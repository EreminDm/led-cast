#!/usr/bin/env bash
# Собирает Windows-bundle плеера (pull-режим, без Docker): ledcast.exe (windows/
# amd64, self-contained) + PowerShell-установщик из deploy/windows/bundle/ →
# dist/ledcast-player-win-<ver>.zip. Перенести на Windows, install.ps1 создаёт
# задачу автозапуска при загрузке.
#
#   scripts/build-win-bundle.sh [версия]
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
GO="${GO:-$HOME/.go-sdk/go/bin/go}"
command -v "$GO" >/dev/null 2>&1 || GO=go

VERSION="${1:-$(git -C "$ROOT" describe --tags --always 2>/dev/null || date -u +%Y.%m.%d)}"
SRC="$ROOT/deploy/windows/bundle"
OUT="$ROOT/dist/ledcast-player-win"
rm -rf "$OUT"; mkdir -p "$OUT"

echo "==> build frontends (renderer + admin) -> embed"
( cd "$ROOT/renderer" && npm run build )
( cd "$ROOT/admin" && npm run build )
RDEST="$ROOT/backend/internal/static/dist"; ADEST="$ROOT/backend/internal/static/admin"
rm -rf "$RDEST" "$ADEST"; mkdir -p "$RDEST" "$ADEST"
cp -R "$ROOT/renderer/dist/." "$RDEST/"
cp -R "$ROOT/admin/dist/." "$ADEST/"

echo "==> cross-compile ledcast.exe (windows/amd64, $VERSION)"
( cd "$ROOT/backend" && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 \
    "$GO" build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "$OUT/ledcast.exe" ./cmd/ledcast )

echo "==> собрать bundle"
cp "$SRC/install.ps1" "$SRC/run-backend.ps1" "$SRC/config.example.ps1" "$SRC/README.md" "$OUT/"
cp "$ROOT/deploy/windows/kiosk-start.ps1" "$OUT/"   # опциональный fullscreen-браузер

# UTF-8 BOM на все .ps1: без него PowerShell на русской (не-UTF8) локали читает
# файл как CP1251 — кириллица и рамочные символы ломают парсинг. С BOM — UTF-8
# однозначно на любой Windows/PowerShell (5.1 и 7.x).
echo "==> UTF-8 BOM на .ps1"
for f in "$OUT"/*.ps1; do
  if [ "$(head -c3 "$f" | od -An -tx1 | tr -d ' ')" != "efbbbf" ]; then
    printf '\357\273\277' | cat - "$f" > "$f.bom" && mv "$f.bom" "$f"
  fi
done

echo "==> упаковка zip"
( cd "$ROOT/dist" && rm -f "ledcast-player-win-$VERSION.zip" \
    && zip -rq "ledcast-player-win-$VERSION.zip" ledcast-player-win \
    && shasum -a 256 "ledcast-player-win-$VERSION.zip" | tee "ledcast-player-win-$VERSION.zip.sha256" )
echo "==> done: dist/ledcast-player-win-$VERSION.zip"
