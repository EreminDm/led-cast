#!/usr/bin/env bash
# Полная dev-связка одной командой: weather + hub (backend+admin) + плеер
# (backend+renderer+admin). Плеер автоматически привязывается к локальному hub
# (id + pull-токен читаются из hub/backend/hub.db) — экран становится online.
#
# Открой: http://localhost:5175 (hub admin) · http://localhost:5173 (renderer)
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
GO="${GO:-$HOME/.go-sdk/go/bin/go}"
command -v "$GO" >/dev/null 2>&1 || GO=go

# ffmpeg/ffprobe для ingest/медиатеки: если не в PATH — берём из ~/.ffmpeg-bin.
[ -x "$HOME/.ffmpeg-bin/ffmpeg" ] && export PATH="$HOME/.ffmpeg-bin:$PATH"

HUB_DB="$ROOT/hub/backend/hub.db"

# id + pull-токен первого pull-плеера из hub.db — плеер привяжется к hub и будет
# слать репорты. Нет sqlite3/базы/плеера → плеер поднимется без привязки (offline
# в hub, но локально работает).
LINK_ID=""; LINK_TOKEN=""
if command -v sqlite3 >/dev/null 2>&1 && [ -f "$HUB_DB" ]; then
  q="SELECT %s FROM players WHERE mode='pull' AND COALESCE(pull_token,'')<>'' ORDER BY name LIMIT 1"
  LINK_ID="$(sqlite3 "$HUB_DB" "$(printf "$q" id)" 2>/dev/null || true)"
  LINK_TOKEN="$(sqlite3 "$HUB_DB" "$(printf "$q" pull_token)" 2>/dev/null || true)"
fi

cleanup() { kill 0 2>/dev/null || true; }
trap cleanup EXIT INT TERM

echo "==> weather on :8090"
( cd "$ROOT/hub/backend" && WEATHER_ADDR=:8090 "$GO" run ./cmd/weather ) &

echo "==> hub backend on :9090 (weather-url :8090)"
( cd "$ROOT/hub/backend" && "$GO" run ./cmd/ledcast-hub --addr :9090 --weather-url http://localhost:8090 ) &

echo "==> hub admin on :5175  (открой http://localhost:5175)"
( cd "$ROOT/hub/admin" && npm run dev ) &

# Плеер стартует чуть позже — дать hub забиндить :9090 (репортер всё равно ретраит).
sleep 2

if [ -n "$LINK_ID" ] && [ -n "$LINK_TOKEN" ]; then
  echo "==> player backend on :8080 (привязка → hub как $LINK_ID)"
  # --transfer-allow-private: hub на localhost (loopback), иначе SSRF-защита media-sync
  # блокирует скачивание медиа и плеер, будучи online, ничего не играет.
  ( cd "$ROOT/backend" && "$GO" run ./cmd/ledcast --addr :8080 \
      --hub-url http://localhost:9090 --hub-token "$LINK_TOKEN" --player-id "$LINK_ID" \
      --transfer-allow-private ) &
else
  echo "==> player backend on :8080 (БЕЗ привязки: нет pull-плеера в hub.db или sqlite3)"
  ( cd "$ROOT/backend" && "$GO" run ./cmd/ledcast --addr :8080 ) &
fi

echo "==> renderer dev on :5173  (открой http://localhost:5173)"
( cd "$ROOT/renderer" && npm run dev ) &

echo "==> player admin on :5174  (открой http://localhost:5174)"
( cd "$ROOT/admin" && npm run dev ) &

wait
