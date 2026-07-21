#!/usr/bin/env bash
# Собирает флешку-установщик для КОНКРЕТНОГО экрана: бинари linux amd64+arm64
# (renderer и админка вшиты внутрь), скрипты установки из deploy/, конфиг экрана
# и INSTALL.sh. Результат: dist/ledcast-screen-<id>/ + .tar.gz.
#
#   scripts/build-screen-bundle.sh screen-hgjh
#
# Раньше такие папки собирались руками. Проблема ручной сборки не в трудоёмкости,
# а в том, что с приходом spec_17 в неё добавились два шага, забыв которые
# получаешь внешне исправную флешку с выключенным лицензированием:
#   1) вшить публичный ключ подписи аренд (-ldflags -X main.leasePublicKeys);
#   2) положить LEDCAST_LICENSE_KEY в hub.env.
# Оба шага скрипт делает сам и оба проверяет на выходе.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
GO="${GO:-$HOME/.go-sdk/go/bin/go}"
command -v "$GO" >/dev/null 2>&1 || GO=go

SCREEN="${1:-}"
[ -n "$SCREEN" ] || { echo "Использование: $0 <player-id>   (напр. screen-hgjh)"; exit 1; }

OUT="$ROOT/dist/ledcast-$SCREEN"
VERSION="${VERSION:-$(git -C "$ROOT" describe --tags --always 2>/dev/null || date -u +%Y.%m.%d)}"

# ── Публичный ключ подписи аренд (spec_17 §10) ────────────────────────────────
# Не секрет, но и не константа: он рождается на сервере при первом старте
# licensed. Берём из окружения; если не задан — тянем из лога сервиса.
LEASE_KEYS="${LEASE_PUBLIC_KEYS:-}"
if [ -z "$LEASE_KEYS" ] && [ -n "${LICENSED_SSH:-}" ]; then
  echo "==> публичный ключ аренд с $LICENSED_SSH"
  LEASE_KEYS="$(ssh "$LICENSED_SSH" \
    'docker logs ledcast-licensed 2>&1 | grep -o "publicKey=[^ ]*" | tail -1 | cut -d= -f2-' \
    | tr -d '"\r\n')"
fi

# Лицензионный ключ экрана — из окружения либо из уже лежащего рядом hub.env
# (перевыпуск флешки не должен требовать повторного ввода того, что уже выдано).
LICENSE_KEY="${LEDCAST_LICENSE_KEY:-}"
if [ -z "$LICENSE_KEY" ] && [ -f "$OUT/screen/hub.env" ]; then
  LICENSE_KEY="$(sed -n 's/^LEDCAST_LICENSE_KEY=//p' "$OUT/screen/hub.env" | tr -d '\r\n')"
fi

# ── Конфиг экрана переживает пересборку ───────────────────────────────────────
# hub.env и player.creds содержат pull-токен и NATS-creds этого экрана. Они
# выдаются хабом и в репозитории их нет — сносить их пересборкой нельзя.
SCREENCFG="$(mktemp -d)"
trap 'rm -rf "$SCREENCFG"' EXIT
if [ -d "$OUT/screen" ]; then
  cp -a "$OUT/screen/." "$SCREENCFG/"
else
  echo "!! $OUT/screen не найден — конфиг экрана (hub.env, player.creds) придётся положить вручную"
fi

echo "==> сборка фронтендов (renderer + admin) → embed"
( cd "$ROOT/renderer" && npm run build --silent )
( cd "$ROOT/admin"    && npm run build --silent )
RDEST="$ROOT/backend/internal/static/dist"; ADEST="$ROOT/backend/internal/static/admin"
rm -rf "$RDEST" "$ADEST"; mkdir -p "$RDEST" "$ADEST"
cp -R "$ROOT/renderer/dist/." "$RDEST/"
cp -R "$ROOT/admin/dist/."    "$ADEST/"

echo "==> кросс-компиляция $VERSION (linux amd64+arm64, CGO off)"
if [ -n "$LEASE_KEYS" ]; then
  echo "    лицензирование: ключ аренд вшит"
else
  echo "    ВНИМАНИЕ: ключ аренд НЕ вшит — лицензирование в этой сборке выключено"
fi
mkdir -p "$OUT/bin"
for arch in amd64 arm64; do
  ( cd "$ROOT/backend" && CGO_ENABLED=0 GOOS=linux GOARCH="$arch" \
      "$GO" build -trimpath \
      -ldflags "-s -w -X main.version=$VERSION -X main.leasePublicKeys=$LEASE_KEYS" \
      -o "$OUT/bin/ledcast-linux-$arch" ./cmd/ledcast )
  echo "    ✓ ledcast-linux-$arch"
done

echo "==> скрипты установки из deploy/"
rm -rf "$OUT/deploy"; mkdir -p "$OUT/deploy"
cp -a "$ROOT/deploy/install-linux.sh" "$ROOT/deploy/watchdog.sh" \
      "$ROOT/deploy/kiosk-start.sh" "$ROOT/deploy/chromium-flags.conf" \
      "$ROOT/deploy/systemd" "$OUT/deploy/"
[ -f "$ROOT/deploy/README.md" ] && cp -a "$ROOT/deploy/README.md" "$OUT/deploy/"

echo "==> конфиг экрана"
mkdir -p "$OUT/screen"
cp -a "$SCREENCFG/." "$OUT/screen/" 2>/dev/null || true
if [ -n "$LICENSE_KEY" ] && [ -f "$OUT/screen/hub.env" ]; then
  # Ключ идёт в hub.env, а не в бинарь: одна сборка обслуживает весь парк,
  # лицензия у каждого экрана своя.
  if grep -q '^LEDCAST_LICENSE_KEY=' "$OUT/screen/hub.env"; then
    sed -i.bak "s|^LEDCAST_LICENSE_KEY=.*|LEDCAST_LICENSE_KEY=$LICENSE_KEY|" "$OUT/screen/hub.env"
    rm -f "$OUT/screen/hub.env.bak"
  else
    cat >> "$OUT/screen/hub.env" <<EOF

# Лицензия экрана (spec_17). Выпускается в суперадминке владельца и привязана
# к этому player_id. Пусто = лицензирование выключено.
LEDCAST_LICENSE_KEY=$LICENSE_KEY
EOF
  fi
  echo "    LEDCAST_LICENSE_KEY проставлен"
fi
chmod 600 "$OUT/screen/"* 2>/dev/null || true
chmod +x "$OUT/INSTALL.sh" "$OUT/bin/"* "$OUT/deploy/"*.sh 2>/dev/null || true

# ── Проверки перед упаковкой ──────────────────────────────────────────────────
# Флешку увозят на объект; ошибку там уже не поправить.
echo "==> проверки"
fail=0
for f in INSTALL.sh bin/ledcast-linux-amd64 bin/ledcast-linux-arm64 \
         deploy/install-linux.sh screen/hub.env screen/player.creds; do
  [ -e "$OUT/$f" ] || { echo "    ✗ нет $f"; fail=1; }
done
# Идентичность в hub.env обязана совпадать с именем папки: перепутанные флешки
# дают два экрана с одним player_id, и это выглядит как конфликт лицензий.
GOTID="$(sed -n 's/^LEDCAST_PLAYER_ID=//p' "$OUT/screen/hub.env" 2>/dev/null | tr -d '\r\n')"
[ "$GOTID" = "$SCREEN" ] || { echo "    ✗ LEDCAST_PLAYER_ID='$GOTID', а собираем '$SCREEN'"; fail=1; }
if [ -n "$LEASE_KEYS" ]; then
  # grep -c, а не -q: при -q grep выходит на первом совпадении, strings получает
  # SIGPIPE, и pipefail выдаёт его смерть за провал всего конвейера — проверка
  # падала бы ровно в случае УСПЕХА. -c дочитывает вход до конца.
  [ "$(strings "$OUT/bin/ledcast-linux-amd64" | grep -cF "$LEASE_KEYS")" -gt 0 ] \
    || { echo "    ✗ ключ аренд не найден в бинаре"; fail=1; }
fi
[ "$fail" -eq 0 ] && echo "    ✓ всё на месте" || { echo "!! сборка неполная"; exit 1; }

echo "==> упаковка"
( cd "$ROOT/dist" && tar czf "ledcast-$SCREEN.tar.gz" "ledcast-$SCREEN" \
    && shasum -a 256 "ledcast-$SCREEN.tar.gz" | tee "ledcast-$SCREEN.tar.gz.sha256" )
echo "==> готово: dist/ledcast-$SCREEN.tar.gz"
