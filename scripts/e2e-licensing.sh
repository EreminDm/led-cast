#!/usr/bin/env bash
# e2e лицензирования (spec_17 §15).
#
# Поднимает лицензионный сервис, хаб и ДВА реальных процесса плеера с одним
# ключом — как два экрана, залитых из одного образа диска. Проверяет всю цепочку
# целиком: выпуск ключа → аренда → обнаружение клона → блокировка обоих →
# самоисцеление → перезапуск без ложного конфликта → отзыв → падение сервиса.
#
# Запуск:  bash scripts/e2e-licensing.sh
# Занимает ~2 минуты. Всё живёт во временном каталоге, репозиторий не трогает.
#
# ВАЖНО про --license-poll 4s: в проде хартбит идёт раз в 5 минут, и обнаружение
# конфликта занимает столько же. Здесь интервал урезан, иначе один прогон длился
# бы полчаса. Логика от интервала не зависит — только скорость реакции.
set -uo pipefail
cd "$(dirname "$0")/.."
export PATH="$HOME/.go-sdk/go/bin:$PATH"
REPO="$(pwd)"
SP="$(mktemp -d)"
trap 'rm -rf "$SP"' EXIT
cd "$SP"

LIC_PORT=9791
HUB_PORT=9790
P1_PORT=8791
P2_PORT=8792
SCREEN=screen-e2e

pass=0; fail=0
ok()   { printf "  \033[32m✓\033[0m %s\n" "$1"; pass=$((pass+1)); }
bad()  { printf "  \033[31m✗\033[0m %s\n" "$1"; fail=$((fail+1)); }
step() { printf "\n\033[1m%s\033[0m\n" "$1"; }

cleanup() {
  pkill -f "e2e-licensed --addr" 2>/dev/null
  pkill -f "e2e-hub --addr" 2>/dev/null
  pkill -f "e2e-player --addr" 2>/dev/null
  sleep 0.5
}
trap 'cleanup; rm -rf "$SP"' EXIT
cleanup
rm -rf work && mkdir -p work/lic work/hub work/p1 work/p2

# ── Сборка ────────────────────────────────────────────────────────────────────
step "Сборка"
(cd "$REPO/hub/licensed" && go build -o "$SP/e2e-licensed" ./cmd/ledcast-licensed) || exit 1
(cd "$REPO/hub/backend"  && go build -o "$SP/e2e-hub"      ./cmd/ledcast-hub)      || exit 1
ok "licensed и hub собраны"

# ── Лицензионный сервис ───────────────────────────────────────────────────────
step "1. Лицензионный сервис"
LICENSED_HUB_TOKEN=e2e-hub-secret ./e2e-licensed \
  --addr 127.0.0.1:$LIC_PORT --db work/lic/licensed.db \
  --lease-key work/lic/lease-key.ed25519 --active-window 20s > work/lic.log 2>&1 &
sleep 2
PUBKEY=$(grep -o 'publicKey=[^ ]*' work/lic.log | head -1 | cut -d= -f2- | tr -d '"')
[ -n "$PUBKEY" ] && ok "поднят, публичный ключ получен" || { bad "не поднялся"; cat work/lic.log; exit 1; }

# Плеер собираем С ЭТИМ ключом — иначе аренду проверить нечем.
(cd "$REPO/backend" && go build -ldflags "-X main.leasePublicKeys=$PUBKEY" -o "$SP/e2e-player" ./cmd/ledcast) || exit 1
ok "плеер собран с вшитым ключом подписи"

# ── Клиент и лицензия ─────────────────────────────────────────────────────────
step "2. Выпуск ключа (§15.1)"
./e2e-licensed client-add -db work/lic/licensed.db -name "ТОО E2E" >/dev/null
KEY=$(./e2e-licensed mint -db work/lic/licensed.db -client "ТОО E2E" -label "Стенд" | grep -o 'LC-[0-9A-Z-]*' | head -1)
[ -n "$KEY" ] && ok "ключ выпущен: $KEY" || { bad "ключ не выпущен"; exit 1; }

# ── Хаб ───────────────────────────────────────────────────────────────────────
step "3. Хаб"
LICENSED_URL=http://127.0.0.1:$LIC_PORT LICENSED_HUB_TOKEN=e2e-hub-secret \
  ./e2e-hub --addr 127.0.0.1:$HUB_PORT --db work/hub/hub.db --media work/hub/media \
  --ping-every 0 > work/hub.log 2>&1 &
sleep 2
curl -sf "http://127.0.0.1:$HUB_PORT/api/health" >/dev/null && ok "поднят" || { bad "не поднялся"; cat work/hub.log; exit 1; }

curl -s -X POST "http://127.0.0.1:$HUB_PORT/api/players" -H 'content-type: application/json' \
  -d "{\"id\":\"$SCREEN\",\"name\":\"Стенд\",\"city\":\"Almaty\",\"mode\":\"pull\",\"adSlots\":14,\"licenseKey\":\"$KEY\"}" >/dev/null
TOKEN=$(curl -s "http://127.0.0.1:$HUB_PORT/api/players/$SCREEN/provision" | python3 -c "import json,sys;print(json.load(sys.stdin)['pullToken'])")
PKEY=$(curl -s "http://127.0.0.1:$HUB_PORT/api/players/$SCREEN/provision" | python3 -c "import json,sys;print(json.load(sys.stdin).get('licenseKey',''))")
[ -n "$TOKEN" ] && ok "экран заведён, pull-токен получен" || bad "экран не заведён"
[ "$PKEY" = "$KEY" ] && ok "ключ уехал в провижн-бандл (§11.2)" || bad "ключа нет в бандле: '$PKEY'"

# ── Плеер №1 ──────────────────────────────────────────────────────────────────
step "4. Первый плеер получает аренду (§15.1)"
LEDCAST_LICENSE_KEY="$KEY" ./e2e-player --addr 127.0.0.1:$P1_PORT \
  --db work/p1/ledcast.db --media work/p1/media \
  --hub-url "http://127.0.0.1:$HUB_PORT" --hub-token "$TOKEN" \
  --player-id "$SCREEN" --license-poll 4s > work/p1.log 2>&1 &
sleep 6

lic_state() { sqlite3 work/lic/licensed.db "SELECT state FROM licenses WHERE key='$KEY';"; }
has_lease() { sqlite3 "work/$1/ledcast.db" "SELECT COUNT(*) FROM license_lease;" 2>/dev/null || echo 0; }
plan_code() { curl -s -o /dev/null -w "%{http_code}" -H "Authorization: Bearer $TOKEN" \
                "http://127.0.0.1:$HUB_PORT/api/players/$SCREEN/plan"; }

[ "$(has_lease p1)" = "1" ] && ok "аренда получена и сохранена" || bad "аренды нет ($(has_lease p1))"
[ "$(lic_state)" = "ok" ] && ok "состояние лицензии: ok" || bad "состояние: $(lic_state)"
[ "$(plan_code)" = "200" ] && ok "план отдаётся" || bad "план: HTTP $(plan_code)"
grep -q "license-agent enabled" work/p1.log && ok "агент включился" || bad "агент не включился"

# ── Клон ──────────────────────────────────────────────────────────────────────
step "5. Клон: второй процесс, тот же ключ и тот же ID (§15.3)"
LEDCAST_LICENSE_KEY="$KEY" ./e2e-player --addr 127.0.0.1:$P2_PORT \
  --db work/p2/ledcast.db --media work/p2/media \
  --hub-url "http://127.0.0.1:$HUB_PORT" --hub-token "$TOKEN" \
  --player-id "$SCREEN" --license-poll 4s > work/p2.log 2>&1 &
sleep 6

I1=$(grep -o 'instance=[a-f0-9]*' work/p1.log | head -1 | cut -d= -f2)
I2=$(grep -o 'instance=[a-f0-9]*' work/p2.log | head -1 | cut -d= -f2)
[ -n "$I1" ] && [ -n "$I2" ] && [ "$I1" != "$I2" ] \
  && ok "instance_id различаются: ${I1:0:8}… vs ${I2:0:8}…" \
  || bad "instance_id совпали или не найдены: '$I1' / '$I2'"

# Первый хартбит клона проходит (презумпция перезапуска), конфликт объявляется,
# когда прежний инстанс отзовётся снова. Ждём его хартбит.
step "6. Конфликт подтверждается вторым хартбитом оригинала"
for i in $(seq 1 40); do
  [ "$(lic_state)" = "conflict" ] && break
  sleep 3
done
[ "$(lic_state)" = "conflict" ] && ok "конфликт объявлен" || bad "конфликт не объявлен: $(lic_state)"

sleep 3
CODE=$(plan_code)
[ "$CODE" = "409" ] && ok "план заблокирован ОБОИМ: HTTP 409 (§8.1)" || bad "план: HTTP $CODE, ждали 409"
curl -s -H "Authorization: Bearer $TOKEN" "http://127.0.0.1:$HUB_PORT/api/players/$SCREEN/plan" \
  | grep -q LICENSE_BLOCKED && ok "причина названа: LICENSE_BLOCKED" || bad "нет кода причины"

# Оба плеера ПРОДОЛЖАЮТ работать — это главное свойство режима freeze.
P1_ALIVE=$(curl -s -o /dev/null -w "%{http_code}" "http://127.0.0.1:$P1_PORT/api/health")
P2_ALIVE=$(curl -s -o /dev/null -w "%{http_code}" "http://127.0.0.1:$P2_PORT/api/health")
[ "$P1_ALIVE" = "200" ] && [ "$P2_ALIVE" = "200" ] \
  && ok "оба плеера живы и играют (freeze, а не гашение)" \
  || bad "плееры не отвечают: $P1_ALIVE / $P2_ALIVE"

# ── Самоисцеление ─────────────────────────────────────────────────────────────
step "7. Самоисцеление после выключения клона (§15.4)"
P2_PID=$(pgrep -f "e2e-player --addr 127.0.0.1:$P2_PORT" | head -1)
kill "$P2_PID" 2>/dev/null
ok "клон выключен"
for i in $(seq 1 30); do
  [ "$(lic_state)" = "ok" ] && break
  sleep 3
done
[ "$(lic_state)" = "ok" ] && ok "конфликт снят автоматически" || bad "не снялся: $(lic_state)"
sleep 8
CODE=$(plan_code)
[ "$CODE" = "200" ] && ok "план снова отдаётся" || bad "план: HTTP $CODE"

# ── Перезапуск ≠ конфликт ─────────────────────────────────────────────────────
step "8. Перезапуск выжившего не создаёт конфликт (§15.5)"
P1_PID=$(pgrep -f "e2e-player --addr 127.0.0.1:$P1_PORT" | head -1)
kill "$P1_PID" 2>/dev/null; sleep 2
LEDCAST_LICENSE_KEY="$KEY" ./e2e-player --addr 127.0.0.1:$P1_PORT \
  --db work/p1/ledcast.db --media work/p1/media \
  --hub-url "http://127.0.0.1:$HUB_PORT" --hub-token "$TOKEN" \
  --player-id "$SCREEN" --license-poll 4s > work/p1b.log 2>&1 &
sleep 8
[ "$(lic_state)" != "conflict" ] && ok "конфликт не объявлен (состояние: $(lic_state))" \
  || bad "перезапуск породил конфликт — главная поломка наивной реализации"
grep -q "аренда восстановлена" work/p1b.log \
  && ok "аренда пережила перезапуск (§7.3)" || bad "аренда не восстановлена из базы"

# ── Отзыв ─────────────────────────────────────────────────────────────────────
step "9. Отзыв лицензии (§15.8)"
./e2e-licensed revoke -db work/lic/licensed.db -key "$KEY" -reason "e2e" >/dev/null
for i in $(seq 1 25); do
  [ "$(plan_code)" = "409" ] && break
  sleep 3
done
[ "$(plan_code)" = "409" ] && ok "план заблокирован после отзыва" || bad "план: HTTP $(plan_code)"

./e2e-licensed resume -db work/lic/licensed.db -key "$KEY" >/dev/null
for i in $(seq 1 25); do
  [ "$(plan_code)" = "200" ] && break
  sleep 3
done
[ "$(plan_code)" = "200" ] && ok "возобновление вернуло раздачу" || bad "план: HTTP $(plan_code)"

# ── Падение лицензирования ────────────────────────────────────────────────────
step "10. Падение лицензионного сервиса не останавливает раздачу (§15.6)"
pkill -f "e2e-licensed --addr" 2>/dev/null; sleep 2
CODE=$(plan_code)
[ "$CODE" = "200" ] && ok "план отдаётся при недоступном лицензировании" || bad "план: HTTP $CODE"
BEAT=$(curl -s -o /dev/null -w "%{http_code}" -X POST -H "Authorization: Bearer $TOKEN" \
  -H 'content-type: application/json' -d '{"instanceId":"x"}' \
  "http://127.0.0.1:$HUB_PORT/api/players/$SCREEN/license")
[ "$BEAT" = "503" ] && ok "хартбит честно отвечает 503, а не выдумывает вердикт" || bad "хартбит: HTTP $BEAT"

# ── Итог ──────────────────────────────────────────────────────────────────────
step "Итог"
printf "  пройдено: %d, провалено: %d\n" "$pass" "$fail"
[ "$fail" -eq 0 ] && printf "\n\033[32mВСЁ СОШЛОСЬ\033[0m\n" || printf "\n\033[31mЕСТЬ ПРОВАЛЫ\033[0m\n"
exit "$fail"
