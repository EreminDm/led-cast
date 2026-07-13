#!/usr/bin/env bash
# Watchdog (§11): следит за heartbeat рендерера через GET /api/status.
# Если последний heartbeat старше THRESHOLD секунд — перезапускает киоск.
# Киоск поднимается автологином на tty1, поэтому UNIT по умолчанию = getty@tty1:
# его рестарт убивает cage+chromium, а автологин запускает kiosk-start.sh заново.
set -uo pipefail

URL="${LEDCAST_URL:-http://localhost:8080/api/status}"
THRESHOLD="${THRESHOLD:-30}"          # секунд без heartbeat до рестарта
UNIT="${UNIT:-getty@tty1.service}"
POLL="${POLL:-5}"

echo "watchdog: url=$URL threshold=${THRESHOLD}s unit=$UNIT"
while true; do
  sleep "$POLL"
  json="$(curl -sf "$URL" 2>/dev/null)" || continue
  hb="$(printf '%s' "$json" | python3 -c 'import sys,json;print(json.load(sys.stdin)["renderer"]["lastHeartbeat"])' 2>/dev/null)" || continue
  [ "${hb:-0}" -gt 0 ] 2>/dev/null || continue   # ещё ни одного heartbeat — ждём

  now_ms="$(($(date +%s) * 1000))"
  age=$(( (now_ms - hb) / 1000 ))
  if [ "$age" -gt "$THRESHOLD" ]; then
    echo "watchdog: heartbeat stale ${age}s > ${THRESHOLD}s — restart $UNIT"
    systemctl restart "$UNIT" || echo "watchdog: restart failed"
    sleep 20   # дать киоску подняться и отрепортить heartbeat
  fi
done
