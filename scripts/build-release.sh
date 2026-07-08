#!/usr/bin/env bash
# Релизная сборка плеера: фронты → embed → кросс-компиляция статических бинарей
# (linux/amd64, linux/arm64) → tar.gz + SHA256SUMS в dist/. Бинарь self-contained
# (внутри renderer + admin), CGO не нужен (modernc.org/sqlite). Для GitHub Releases.
#
#   scripts/build-release.sh [версия]        # версия по умолчанию — из git tag или дата
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
GO="${GO:-$HOME/.go-sdk/go/bin/go}"
command -v "$GO" >/dev/null 2>&1 || GO=go

VERSION="${1:-$(git -C "$ROOT" describe --tags --always 2>/dev/null || date -u +%Y.%m.%d)}"
PLATFORMS="${PLATFORMS:-linux/amd64 linux/arm64}"
OUT="$ROOT/dist"
rm -rf "$OUT"; mkdir -p "$OUT"

echo "==> build frontends (renderer + admin)"
( cd "$ROOT/renderer" && npm run build )
( cd "$ROOT/admin" && npm run build )

echo "==> sync dist -> backend embed"
RDEST="$ROOT/backend/internal/static/dist"; ADEST="$ROOT/backend/internal/static/admin"
rm -rf "$RDEST" "$ADEST"; mkdir -p "$RDEST" "$ADEST"
cp -R "$ROOT/renderer/dist/." "$RDEST/"
cp -R "$ROOT/admin/dist/." "$ADEST/"

echo "==> cross-compile ($VERSION): $PLATFORMS"
for platform in $PLATFORMS; do
  os="${platform%/*}"; arch="${platform#*/}"
  bin="ledcast"; [ "$os" = "windows" ] && bin="ledcast.exe"
  work="$OUT/ledcast-$os-$arch"
  mkdir -p "$work"
  ( cd "$ROOT/backend" && CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
      "$GO" build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "$work/$bin" ./cmd/ledcast )
  cp "$ROOT/deploy/docker/entrypoint.sh" "$work/" 2>/dev/null || true
  tar -C "$OUT" -czf "$OUT/ledcast-$VERSION-$os-$arch.tar.gz" "ledcast-$os-$arch"
  rm -rf "$work"
  echo "    ✓ ledcast-$VERSION-$os-$arch.tar.gz"
done

echo "==> checksums"
( cd "$OUT" && shasum -a 256 *.tar.gz > SHA256SUMS && cat SHA256SUMS )
echo "==> done: $OUT (version $VERSION)"
