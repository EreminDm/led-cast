# Деплой hub (spec_12)

Публичная раздача pull-плеерам: хаб на сервере, плееры за NAT сами ходят на него
за планом/медиа и шлют отчёты. Стек — один Docker Compose: **hub + nats + caddy**.

```
ledcast.kz :80 ─Caddy→ hub:9090 (/admin /api /media)
           :4222 ────────────────→ nats (nudge, subject ledcast.pl.<id>)
                    том hub-data → /data/hub.db + /data/hub-media/
```

## Требования

- Сервер: Ubuntu 24.04, публичный IP. (Целевой: `46.247.41.250`, 2vCPU/2GB/40GB.)
- Домен `ledcast.kz` с A-записью на IP сервера (TLS — фаза 2, пока HTTP).
- Каталог репозитория на сервере (нужны `hub/admin` + `hub/backend` для сборки).

## Быстрый старт

```bash
cd deploy/hub

sudo make bootstrap   # Docker + compose + swap 2G + firewall (голый Ubuntu, 1 раз)
make secrets          # .env со случайными токенами + NATS creds (nsc в nats-box)
# при желании поправь .env (домен, TZ, auto-sync)
make up               # собрать образ hub и поднять стек
make logs             # проверить старт (hub: "http listening", nats: "Server is ready")
```

Проверка: `http://<IP-или-домен>/admin` — админка hub; `http://<IP>/api/time` — health.

## Обязательные пост-деплой шаги

1. **DNS**: `A ledcast.kz → 46.247.41.250` (опц. `AAAA` → IPv6).
2. **publicBaseUrl**: в Админка → Настройки задай `http://ledcast.kz`. Иначе
   `/provision` отдаёт плеерам пустой `hubUrl` (значение из настроек, не из флага).
3. **Подключение плееров к NATS** — в deploy каждого плеера (`deploy/docker/.env`):
   ```
   LEDCAST_HUB_URL=http://ledcast.kz
   LEDCAST_HUB_TOKEN=<pull-токен из «Экраны → Конфиг»>
   LEDCAST_HUB_NATS_URL=nats://ledcast.kz:4222
   LEDCAST_HUB_NATS_CREDS=/data/nats.creds
   ```
   и примонтировать общий `nats/player.creds` в `/data/nats.creds`
   (в `deploy/docker/docker-compose.yml` уже есть закомментированная строка mount).

## Команды (`make help`)

| Команда | Что делает |
|---|---|
| `make bootstrap` | Docker + compose + swap + firewall (sudo, один раз) |
| `make secrets` | `.env` (случайные токены) + NATS creds |
| `make up` / `down` | поднять / остановить стек (тома сохраняются) |
| `make logs` / `ps` | логи / статус |
| `make backup` | дамп `hub.db` + tar медиатеки в `./backups/` |

## NATS (nudge)

JWT-режим (operator/account/user), см. spec_12 §6. `make secrets` через
`natsio/nats-box` чеканит:
- `nats/hub.creds` — публикатор (монтируется в hub), `nats/player.creds` — подписчик
  (раздать плеерам), `nats/resolver.conf` — конфиг сервера (operator + memory-resolver).

v1 — **shared** `player.creds` на всех плееров (каждый слушает свой subject).
Фаза 2 — per-player nkey/JWT + TLS на 4222.

> Если `make secrets` упал на генерации creds — команды `nsc` можно выполнить
> вручную в nats-box (см. `nats/gen-creds.sh`).

## Бэкап

`hub.db` — ядро (партнёры, кампании, экраны, pull-токены). `make backup` делает
консистентный снапшот. Настрой cron (ночью) и включи провайдерский авто-бэкап;
копии выгружай вне сервера.

## TLS

`Caddyfile` править НЕ нужно — адрес площадки берётся из `.env`. Раскомментируй
и заполни:

```
HUB_SITE=ledcast.kz
LICENSED_SITE=<поддомен>.ledcast.kz
LICENSED_SECURE_COOKIE=1
```

затем `make restart`. Caddy сам возьмёт Let's Encrypt — нужны открытые 80/443 и
A-записи ОБОИХ имён на этот сервер (wildcard `*.ledcast.kz` не заведён).

Не оставляй переменную пустой (`HUB_SITE=`): пустое имя площадки — ошибка
разбора конфига, и Caddy не поднимется вовсе, уронив заодно второй контур.

После включения: убрать публикацию `LICENSED_PORT` из `docker-compose.yml`
(снаружи должен остаться только 443), перепровижинить плееров на
`https://ledcast.kz`, NATS — на `tls://ledcast.kz:4222`.

## Сайзинг (2 ГБ RAM / 40 ГБ)

- swap 2G (`bootstrap`) — страховка от OOM при ffmpeg-ингесте крупных роликов.
- 40 ГБ — потолок медиатеки (~60–70 роликов по 500 МБ). Следи за `df -h`.

---

## Лицензирование и суперадминка (spec_17)

Отдельный сервис `licensed`: реестр лицензий, детектор конфликтов и панель
владельца. Портов наружу не публикует — снаружи доступен только через Caddy на
**отдельном поддомене**, через хаб пути туда нет.

### Разворачивание

**1. Поддомен.** Второй домен покупать не нужно — поддомен `ledcast.kz`
бесплатен. Заведите A-запись в панели ps.kz на `46.247.41.250`
(wildcard `*.ledcast.kz` не настроен) и впишите имя в `.env`:

```
LICENSED_DOMAIN=<поддомен>.ledcast.kz
```

Имя не должно быть пустым: пустая площадка ломает разбор Caddyfile, и Caddy не
поднимется вовсе, уронив заодно основной контур.

Имя поддомена попадёт в публичные CT-логи и станет находимым через crt.sh — это
ожидаемо. Скрытность входа никогда не была защитой; защита — пароль и TOTP.

**2. Поднять стек.**

```
make secrets   # заполнит LICENSED_HUB_TOKEN
make up
```

**3. Настроить вход владельца.**

```
docker compose exec licensed ledcast-licensed init -db /data/licensed.db
```

Команда покажет TOTP-секрет и восемь кодов восстановления **один раз**.
Перенесите секрет в аутентификатор, коды распечатайте и держите отдельно от
ноутбука.

**4. Проверить восстановление — до того, как закроете себе вход.**

```
docker compose exec licensed ledcast-licensed break-glass \
    -db /data/licensed.db -url https://<поддомен>.ledcast.kz
```

Ссылка одноразовая, живёт 15 минут. Убедитесь, что она открывается и позволяет
сменить пароль. Проверять восстановление **после** включения дополнительных
рубежей (например mTLS, §9.4) поздно.

### Выпуск лицензии

Через панель (`https://<поддомен>.ledcast.kz`) или из CLI:

```
docker compose exec licensed ledcast-licensed client-add -db /data/licensed.db -name "ТОО Клиент"
docker compose exec licensed ledcast-licensed mint -db /data/licensed.db \
    -client "ТОО Клиент" -label "ТРЦ Достык, фасад"
```

Ключ вписывается экрану в `LEDCAST_LICENSE_KEY` (`/etc/ledcast/hub.env`) — либо
вручную, либо через поле «Лицензия» в карточке экрана в админке хаба, откуда он
уедет в «Конфиг» вместе с остальной конфигурацией.

### Сборка плеера с проверкой аренды

Плеер обязан знать публичный ключ подписи. Он печатается лицензионным сервисом
при каждом старте:

```
docker compose logs licensed | grep publicKey
```

И вшивается при сборке плеера:

```
go build -ldflags "-X main.leasePublicKeys=<base64>" ./cmd/ledcast
```

Через запятую можно указать два ключа — текущий и следующий. Это нужно для
ротации: парк обновляется не одномоментно, и в момент смены обе подписи должны
приниматься.

Если ключ лицензии задан, а публичные ключи в бинарь не вшиты, плеер напишет в
лог предупреждение и продолжит работать **без** лицензирования. Это сделано
намеренно: молча вести себя так, будто всё в порядке, значило бы выключить
лицензирование ровно там, где его включали.

### Что обязательно бэкапить

`make backup` забирает базу лицензий и `lease-key.ed25519`.

**Ключ подписи аренд невосстановим.** Медиатеку можно перезалить, базу
пересобрать, пароль сбросить через break-glass — а этот файл взять неоткуда.
Его потеря означает, что ни один экран в мире больше не получит аренду.
Держите копию офлайн, отдельно от сервера и от ноутбука.
