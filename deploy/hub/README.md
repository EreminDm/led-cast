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

## TLS (фаза 2)

В `Caddyfile`: закомментировать блок `:80`, раскомментировать `{$HUB_DOMAIN}`,
затем `make restart`. Caddy сам возьмёт Let's Encrypt (нужны открытые 80/443 и
корректная A-запись). После — перепровижинить плееры на `https://ledcast.kz`,
NATS — на `tls://ledcast.kz:4222`.

## Сайзинг (2 ГБ RAM / 40 ГБ)

- swap 2G (`bootstrap`) — страховка от OOM при ffmpeg-ингесте крупных роликов.
- 40 ГБ — потолок медиатеки (~60–70 роликов по 500 МБ). Следи за `df -h`.
