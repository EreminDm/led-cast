#!/usr/bin/env bash
# Запуск Chromium kiosk под cage (Wayland single-app, §10).
# Читает флаги из chromium-flags.conf, ждёт backend.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# Конфиг от установщика (путь к chromium, URL): /etc/default/ledcast.
[ -f /etc/default/ledcast ] && . /etc/default/ledcast
FLAGS_FILE="${LEDCAST_FLAGS:-$HERE/chromium-flags.conf}"
CHROMIUM="${CHROMIUM:-chromium}"
BACKEND_URL="${LEDCAST_URL:-http://localhost:8080/api/health}"

# Ждём backend (renderer тянет с него страницу и WS).
until curl -sf "$BACKEND_URL" >/dev/null 2>&1; do
  echo "kiosk: waiting for backend at $BACKEND_URL ..."
  sleep 1
done

# Собираем флаги (без пустых строк и комментариев).
mapfile -t FLAGS < <(grep -vE '^\s*(#|$)' "$FLAGS_FILE")

# cage запускает один GUI-апп на весь экран (-d: без client-side decorations).
# Курсор мыши прячется в рендерере (cursor:none в styles.css) — cage его не скрывает.
exec cage -d -- "$CHROMIUM" "${FLAGS[@]}"
