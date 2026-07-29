#!/bin/sh
# Генерация NATS-инфраструктуры (spec_12 §6): децентрализованный JWT.
# Запускается ВНУТРИ контейнера natsio/nats-box (в нём есть nsc):
#   docker run --rm -v "$PWD/nats:/work" natsio/nats-box sh /work/gen-creds.sh
# Всё пишем в /work (= ./nats на хосте). Идемпотентно: повторный запуск не
# пересоздаёт оператора, только перечеканивает creds/resolver.
set -eu

WORK=/work
# Готовые creds лежат ОТДЕЛЬНО от стора nsc — в $WORK/creds. Именно этот
# подкаталог монтируется в хаб (docker-compose.yml), и только он: рядом, в
# $WORK/nsc/keys, лежит приватный ключ оператора, которым чеканятся любые креды
# к брокеру. Смонтировать ./nats целиком означало бы отдать этот ключ сервису,
# смотрящему в интернет, — при том что хабу нужны лишь сами creds-файлы.
CREDS="$WORK/creds"
# Держим стор/ключи/конфиг nsc внутри смонтированного каталога (переживают перезапуск).
export XDG_DATA_HOME="$WORK/nsc/data"
export XDG_CONFIG_HOME="$WORK/nsc/config"
export NKEYS_PATH="$WORK/nsc/keys"
mkdir -p "$XDG_DATA_HOME" "$XDG_CONFIG_HOME" "$NKEYS_PATH" "$CREDS"

if nsc describe operator LEDCAST >/dev/null 2>&1; then
  echo "==> operator LEDCAST уже есть — пропускаю создание"
else
  echo "==> operator LEDCAST (+ system account)"
  nsc add operator --name LEDCAST --sys
  echo "==> account APP"
  nsc add account --name APP
  # Хаб публикует во всё пространство ledcast.> — он один и он владелец.
  echo "==> user hub (publish ledcast.>)"
  nsc add user --account APP --name hub --allow-pub "ledcast.>"
  # ⚠️ Общий player-креденшл ОСТАВЛЕН только на переходный период
  # (spec_18 §6.6.2): пока парк не перепровижинен, экраны подписаны на старую
  # схему ledcast.pl.<id>, и хаб публикует в оба subject'а.
  #
  # Подписка ledcast.pl.> — это подписка НА ВЕСЬ ПАРК: экран одного клиента
  # видит nudge'ы всех остальных и узнаёт, какие экраны есть у конкурента и
  # когда у них меняется план. Снять этот креденшл — обязательный шаг после
  # перепровижининга (см. хвост скрипта).
  echo "==> user player (переходный, subscribe ledcast.pl.> — ВЕСЬ ПАРК)"
  nsc add user --account APP --name player --allow-sub "ledcast.pl.>" --deny-pub ">"
fi

# Права хаба сверяем НА КАЖДОМ запуске, а не только при создании оператора.
#
# До spec_18 хабу выдавалось ledcast.pl.> — ровно старая схема. На новой
# установке блок выше выдаёт уже ledcast.>, а на существующей он пропускается
# целиком, и хаб остаётся с прежними правами. Брокер тогда отбрасывает КАЖДЫЙ
# nudge в ledcast.<tenant>.pl.<id>, причём молча: nats.go сообщает о нарушении
# прав асинхронно, а Publish возвращает nil. Внешне это «планы перестали
# приезжать» без единой строчки в логе хаба.
echo "==> сверка прав публикации хаба (ledcast.>)"
nsc edit user --account APP --name hub --allow-pub "ledcast.>" >/dev/null

# Креды НА КЛИЕНТА (spec_18 §6.6.2). Идентификаторы клиентов передаются
# аргументами: ./gen-creds.sh t_7K4NP9WQ2MXR t_9M680GTDRK6W
#
# Граница проведена по клиенту, а не по экрану: per-player креды потребовали бы
# чеканить и ротировать их на каждый экран ради защиты клиента от самого себя.
for TENANT in "$@"; do
  case "$TENANT" in
    t_*) ;;
    *) echo "!! пропускаю %s: идентификатор клиента начинается с t_" "$TENANT"; continue ;;
  esac
  if nsc describe user --account APP --name "$TENANT" >/dev/null 2>&1; then
    echo "==> креды клиента $TENANT уже есть"
  else
    echo "==> user $TENANT (subscribe ledcast.$TENANT.pl.>, publish запрещён)"
    nsc add user --account APP --name "$TENANT" \
      --allow-sub "ledcast.$TENANT.pl.>" --deny-pub ">"
  fi
  nsc generate creds --account APP --name "$TENANT" > "$CREDS/$TENANT.creds"
  chmod 600 "$CREDS/$TENANT.creds" 2>/dev/null || true
  echo "    → ./nats/creds/$TENANT.creds (уедет плеерам этого клиента через /provision)"
done

echo "==> экспорт creds"
nsc generate creds --account APP --name hub    > "$CREDS/hub.creds"
nsc generate creds --account APP --name player > "$CREDS/player.creds"

# resolver.conf — НЕ в creds: он монтируется в контейнер брокера, а не в хаб.
echo "==> server resolver.conf (operator + memory-resolver)"
nsc generate config --mem-resolver > "$WORK/resolver.conf"

chmod 600 "$CREDS/hub.creds" "$CREDS/player.creds" 2>/dev/null || true
echo "готово: ./nats/creds/{hub.creds, player.creds, <tenant>.creds} + ./nats/resolver.conf"
echo "  hub.creds        → монтируется в hub (docker-compose.yml)"
echo "  <tenant>.creds   → уезжают плеерам через /provision (LEDCAST_HUB_NATS_CREDS)"
echo "  player.creds     → ПЕРЕХОДНЫЙ, подписка на весь парк"
echo
echo "После перепровижининга всего парка обязательно:"
echo "  1) снять LEDCAST_NUDGE_DUAL_PUBLISH в .env и перезапустить hub;"
echo "  2) nsc revocations add-user --account APP --name player"
echo "     — пока этот креденшл жив, экран любого клиента слышит весь парк."
