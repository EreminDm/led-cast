#!/bin/sh
# entrypoint hub в Docker (spec_12). Собирает флаги запуска из env и exec'ает бинарь.
#
# Секреты/NATS бинарь читает сам из env (spec_6/7.3):
#   LEDCAST_HUB_TOKEN     → --api-token  (мутирующие /api)
#   LEDCAST_MEDIA_TOKEN   → --media-token (/media)
#   LEDCAST_NATS_URL      → --nats-url    (внутр. брокер, задаётся в compose)
#   LEDCAST_NATS_CREDS    → --nats-creds  (creds публикатора, ro-mount)
# Здесь — пути данных + флаги без env-дефолтов в бинаре.
set -eu

# Данные — в /data (смонтированный volume): БД + медиатека переживают рестарты.
DB="${LEDCAST_DB:-/data/hub.db}"
MEDIA="${LEDCAST_MEDIA:-/data/hub-media}"
ADDR="${LEDCAST_ADDR:-:9090}"
mkdir -p "$MEDIA" "$(dirname "$DB")"

set -- --addr "$ADDR" --db "$DB" --media "$MEDIA"

# Публичный URL брокера для плееров в /provision (у флага нет env-дефолта).
if [ -n "${LEDCAST_NATS_PUBLIC_URL:-}" ]; then
  set -- "$@" --nats-public-url "$LEDCAST_NATS_PUBLIC_URL"
fi

# Авто-раздача затронутых плееров при изменении кампании (spec_6 §8).
if [ "${LEDCAST_AUTO_SYNC:-0}" = "1" ]; then
  set -- "$@" --auto-sync
fi

# Суточная пересборка+раздача парка в HH:MM (пусто = выкл).
if [ -n "${LEDCAST_DAILY_ROLLOVER:-}" ]; then
  set -- "$@" --daily-rollover "$LEDCAST_DAILY_ROLLOVER"
fi

echo "ledcast-hub: starting addr=$ADDR db=$DB media=$MEDIA nats=${LEDCAST_NATS_URL:-<none>}"
exec ledcast-hub "$@"
