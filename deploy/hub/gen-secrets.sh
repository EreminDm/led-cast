#!/usr/bin/env bash
# Генерация секретов деплоя hub (spec_12 §5): .env со случайными bearer-токенами
# + NATS creds (через nats-box/nsc). Идемпотентно: существующий .env не трогает.
set -euo pipefail
cd "$(dirname "$0")"

# ── .env ──
if [ -f .env ]; then
  echo "== .env уже есть — не трогаю (для перегенерации токенов удали .env вручную)"
else
  echo "== создаю .env со случайными токенами"
  HUB_TOKEN="$(openssl rand -hex 32)"
  MEDIA_TOKEN="$(openssl rand -hex 32)"
  LICENSED_TOKEN="$(openssl rand -hex 32)"
  sed -e "s|__HUB_TOKEN__|${HUB_TOKEN}|" \
      -e "s|__MEDIA_TOKEN__|${MEDIA_TOKEN}|" \
      -e "s|__LICENSED_TOKEN__|${LICENSED_TOKEN}|" \
      .env.example > .env
  chmod 600 .env
  echo "   → .env готов (HUB_TOKEN/MEDIA_TOKEN заполнены). Проверь домен/TZ."
fi

# ── NATS creds ──
if [ -f nats/resolver.conf ] && [ -f nats/creds/hub.creds ]; then
  echo "== NATS creds уже есть — пропускаю (удали nats/nsc для полной перегенерации)"
else
  echo "== генерю NATS creds (natsio/nats-box → nsc)…"
  # Аргументы — идентификаторы клиентов (spec_18 §6.6.2): под каждого выпускается
  # свой креденшл с подпиской только на его контур. Без аргументов создаётся
  # только инфраструктура и ПЕРЕХОДНЫЙ общий player.creds.
  docker run --rm -v "$(pwd)/nats:/work" natsio/nats-box:latest sh /work/gen-creds.sh "$@"
fi

echo
echo "Секреты готовы. Дальше: проверь .env → make up"
echo
echo "Отдельно по spec_17 (лицензирование):"
echo "  1. Панель поднимется на http://<этот-сервер>:8081 (LICENSED_PORT)."
echo "     Для перехода на домен с TLS: LICENSED_SITE в .env + A-запись,"
echo "     затем LICENSED_SECURE_COOKIE=1 и снять публикацию порта."
echo "  2. После первого 'make up' настрой вход владельца:"
echo "       docker compose exec licensed ledcast-licensed init -db /data/licensed.db"
echo "     Секрет TOTP и коды восстановления показываются ОДИН раз — сохрани сразу."
echo "  3. Проверь восстановление ДО того, как закроешь себе вход (spec_17 §9.4):"
echo "       docker compose exec licensed ledcast-licensed break-glass -db /data/licensed.db"
