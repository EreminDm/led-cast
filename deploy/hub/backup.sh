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

# ── Лицензии (spec_17 §10) ────────────────────────────────────────────────────
# Здесь же забираем lease-key.ed25519. Это САМОЕ ценное в стеке: его потеря
# необратима — ни один экран в мире больше не получит аренду, и починить это
# нечем, ключ не восстанавливается ниоткуда. Медиатеку можно перезалить, базу
# пересобрать, а этот файл — нет.
LIC_VOL="ledcast-hub_licensed-data"
if docker volume inspect "$LIC_VOL" >/dev/null 2>&1; then
  echo "== дамп licensed.db + ключ подписи аренд → $OUT/"
  docker run --rm \
    -v "${LIC_VOL}:/data" \
    -v "$(pwd)/${OUT}:/out" \
    alpine:3.20 sh -c "
      set -e
      apk add --no-cache sqlite >/dev/null
      sqlite3 /data/licensed.db \".backup '/out/licensed-${TS}.db'\"
      cp /data/lease-key.ed25519 /out/lease-key-${TS}.ed25519
    "
  chmod 600 "$OUT/lease-key-${TS}.ed25519" 2>/dev/null || true
  LIC_DONE=1
else
  echo "== том $LIC_VOL не найден — лицензирование не развёрнуто, пропускаю"
  LIC_DONE=0
fi

echo "готово:"
echo "  $OUT/hub-${TS}.db     (база hub)"
echo "  $OUT/media-${TS}.tgz  (медиатека)"
if [ "$LIC_DONE" = "1" ]; then
  echo "  $OUT/licensed-${TS}.db          (база лицензий)"
  echo "  $OUT/lease-key-${TS}.ed25519    (КЛЮЧ ПОДПИСИ АРЕНД — храни офлайн)"
fi
echo
echo "Рекомендуется выгружать копии вне сервера (провайдерский бэкап / внешнее хранилище)."
if [ "$LIC_DONE" = "1" ]; then
  echo "Ключ подписи держи ОТДЕЛЬНО от сервера и от ноутбука: он единственный"
  echo "невосстановимый артефакт всей системы (spec_17 §9.5, уровень 3)."
fi
