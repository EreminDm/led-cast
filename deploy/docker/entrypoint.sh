#!/bin/sh
# entrypoint плеера в Docker. Собирает флаги запуска из env и exec'ает бинарь.
#
# Идентичность и креды hub читает сам бинарь из env (spec_5/7.4):
#   LEDCAST_PLAYER_ID, LEDCAST_PLAYER_NAME,
#   LEDCAST_HUB_URL, LEDCAST_HUB_TOKEN,
#   LEDCAST_HUB_NATS_URL, LEDCAST_HUB_NATS_CREDS
# Здесь — только флаг-настройки без env-дефолтов (пути данных + тюнинг pull).
set -eu

# Данные — в /data (смонтированный volume): БД + медиатека переживают рестарты.
DB="${LEDCAST_DB:-/data/ledcast.db}"
MEDIA="${LEDCAST_MEDIA:-/data/media}"
ADDR="${LEDCAST_ADDR:-:8080}"
mkdir -p "$MEDIA" "$(dirname "$DB")"

set -- --addr "$ADDR" --db "$DB" --media "$MEDIA"

# Hub на приватном/loopback IP (LAN/VPN) — снять SSRF-защиту докачки (spec_3 §7,
# spec_7.9 §5). Для публичного hub оставь 0.
if [ "${LEDCAST_TRANSFER_ALLOW_PRIVATE:-0}" = "1" ]; then
  set -- "$@" --transfer-allow-private
fi

# Период heartbeat-репорта в hub (spec_7.7); дефолт бинаря — 30s.
if [ -n "${LEDCAST_HUB_REPORT_EVERY:-}" ]; then
  set -- "$@" --hub-report-every "$LEDCAST_HUB_REPORT_EVERY"
fi

# Явная рекламная зона для pull-ротации (spec_7.6); пусто = авто по kind==ad.
if [ -n "${LEDCAST_HUB_AD_ZONE:-}" ]; then
  set -- "$@" --hub-ad-zone "$LEDCAST_HUB_AD_ZONE"
fi

echo "ledcast: starting id=${LEDCAST_PLAYER_ID:-<hostname>} hub=${LEDCAST_HUB_URL:-<none>} addr=$ADDR"
exec ledcast "$@"
