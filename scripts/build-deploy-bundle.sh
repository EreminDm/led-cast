#!/usr/bin/env bash
# Собирает самодостаточный bundle для РУЧНОГО деплоя плеера (без репозитория и
# GitHub на целевой машине): прекомпилированные бинари (linux amd64+arm64) +
# runtime-Dockerfile + compose + entrypoint из deploy/docker/bundle/.
# Результат: dist/ledcast-player-deploy-<ver>.tar.gz — перенести и `up -d --build`.
#
#   scripts/build-deploy-bundle.sh [версия]
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
GO="${GO:-$HOME/.go-sdk/go/bin/go}"
command -v "$GO" >/dev/null 2>&1 || GO=go

VERSION="${1:-$(git -C "$ROOT" describe --tags --always 2>/dev/null || date -u +%Y.%m.%d)}"
SRC="$ROOT/deploy/docker/bundle"
OUT="$ROOT/dist/ledcast-player-deploy"
rm -rf "$OUT"; mkdir -p "$OUT"

echo "==> build frontends (renderer + admin) -> embed"
( cd "$ROOT/renderer" && npm run build )
( cd "$ROOT/admin" && npm run build )
RDEST="$ROOT/backend/internal/static/dist"; ADEST="$ROOT/backend/internal/static/admin"
rm -rf "$RDEST" "$ADEST"; mkdir -p "$RDEST" "$ADEST"
cp -R "$ROOT/renderer/dist/." "$RDEST/"
cp -R "$ROOT/admin/dist/." "$ADEST/"

echo "==> cross-compile ($VERSION) linux amd64+arm64 (self-contained, CGO off)"
for arch in amd64 arm64; do
  ( cd "$ROOT/backend" && CGO_ENABLED=0 GOOS=linux GOARCH="$arch" \
      "$GO" build -trimpath -ldflags "-s -w -X main.version=$VERSION" \
      -o "$OUT/ledcast-linux-$arch" ./cmd/ledcast )
  echo "    ✓ ledcast-linux-$arch"
done

echo "==> собрать bundle из deploy/docker/bundle/"
cp "$SRC/Dockerfile" "$SRC/docker-compose.yml" "$SRC/entrypoint.sh" \
   "$SRC/.env.example" "$SRC/README.md" "$OUT/"
chmod +x "$OUT/entrypoint.sh" "$OUT/ledcast-linux-amd64" "$OUT/ledcast-linux-arm64"

echo "==> упаковка"
( cd "$ROOT/dist" && tar czf "ledcast-player-deploy-$VERSION.tar.gz" ledcast-player-deploy \
    && shasum -a 256 "ledcast-player-deploy-$VERSION.tar.gz" | tee "ledcast-player-deploy-$VERSION.tar.gz.sha256" )
echo "==> done: dist/ledcast-player-deploy-$VERSION.tar.gz"
