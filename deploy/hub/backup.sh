#!/usr/bin/env bash
# Бэкап состояния hub (spec_12 §8): консистентный дамп hub.db (SQLite .backup,
# безопасно при WAL) + tar медиатеки. Кладёт в ./backups/. Не требует остановки.
# Запуск: make backup  (или bash backup.sh). Для cron — вызывать по абсолютному пути.
set -euo pipefail
cd "$(dirname "$0")"

# Имя тома: project (name: ledcast-hub в compose) + volume (hub-data).
VOL="ledcast-hub_hub-data"
TS="$(date -u +%Y%m%d-%H%M%S)"
OUT="backups"
mkdir -p "$OUT"

if ! docker volume inspect "$VOL" >/dev/null 2>&1; then
  echo "том $VOL не найден — стек ещё не поднимался? (make up)" >&2
  exit 1
fi

echo "== дамп hub.db (.backup) + tar медиатеки → $OUT/"
# Том монтируем rw (не :ro): online .backup при WAL-режиме требует доступа к
# -wal/-shm; сам дамп исходную БД не изменяет (SQLite backup API безопасен при
# конкурентном hub-писателе).
docker run --rm \
  -v "${VOL}:/data" \
  -v "$(pwd)/${OUT}:/out" \
  alpine:3.20 sh -c "
    set -e
    apk add --no-cache sqlite >/dev/null
    sqlite3 /data/hub.db \".backup '/out/hub-${TS}.db'\"
    tar czf /out/media-${TS}.tgz -C /data hub-media
  "

echo "готово:"
echo "  $OUT/hub-${TS}.db     (база)"
echo "  $OUT/media-${TS}.tgz  (медиатека)"
echo "Рекомендуется выгружать копии вне сервера (провайдерский бэкап / внешнее хранилище)."
