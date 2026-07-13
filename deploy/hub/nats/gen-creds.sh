#!/bin/sh
# Генерация NATS-инфраструктуры (spec_12 §6): децентрализованный JWT.
# Запускается ВНУТРИ контейнера natsio/nats-box (в нём есть nsc):
#   docker run --rm -v "$PWD/nats:/work" natsio/nats-box sh /work/gen-creds.sh
# Всё пишем в /work (= ./nats на хосте). Идемпотентно: повторный запуск не
# пересоздаёт оператора, только перечеканивает creds/resolver.
set -eu

WORK=/work
# Держим стор/ключи/конфиг nsc внутри смонтированного каталога (переживают перезапуск).
export XDG_DATA_HOME="$WORK/nsc/data"
export XDG_CONFIG_HOME="$WORK/nsc/config"
export NKEYS_PATH="$WORK/nsc/keys"
mkdir -p "$XDG_DATA_HOME" "$XDG_CONFIG_HOME" "$NKEYS_PATH"

if nsc describe operator LEDCAST >/dev/null 2>&1; then
  echo "==> operator LEDCAST уже есть — пропускаю создание"
else
  echo "==> operator LEDCAST (+ system account)"
  nsc add operator --name LEDCAST --sys
  echo "==> account APP"
  nsc add account --name APP
  echo "==> user hub (publish ledcast.pl.>)"
  nsc add user --account APP --name hub --allow-pub "ledcast.pl.>"
  echo "==> user player (subscribe ledcast.pl.>, publish запрещён) — shared v1"
  nsc add user --account APP --name player --allow-sub "ledcast.pl.>" --deny-pub ">"
fi

echo "==> экспорт creds"
nsc generate creds --account APP --name hub    > "$WORK/hub.creds"
nsc generate creds --account APP --name player > "$WORK/player.creds"

echo "==> server resolver.conf (operator + memory-resolver)"
nsc generate config --mem-resolver > "$WORK/resolver.conf"

chmod 600 "$WORK/hub.creds" "$WORK/player.creds" 2>/dev/null || true
echo "готово: ./nats/{hub.creds, player.creds, resolver.conf}"
echo "  hub.creds     → монтируется в hub (docker-compose.yml)"
echo "  player.creds  → раздать плеерам (LEDCAST_HUB_NATS_CREDS)"
