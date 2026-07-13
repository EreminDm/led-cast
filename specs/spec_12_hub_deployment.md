# spec_12 — Деплой hub на сервер (публичная раздача pull-плеерам)

Статус: **в работе** (артефакты в `deploy/hub/`).
Связано: spec_6 (hub), spec_7 (pull-раздача), spec_7.3 (NATS-nudge), spec_7.9 (provision), spec_11 (дашборд загрузки).

## 1. Цель и контекст

Плееры **pull-based и за NAT** (spec_7): хаб до них не достучится — они сами ходят
на хаб за планом (`/api/players/{id}/plan`), медиа (`/media`) и шлют отчёты
(`/api/players/{id}/report`). Значит **хаб обязан быть публично доступен каждому
плееру по интернету**. Отсюда — вынос хаба на сервер с публичным адресом.

Целевой сервер (LedCastServer, ID 42078): Ubuntu 24.04 LTS, 2 vCPU / 2 ГБ RAM /
40 ГБ диск, Алматы (kz-ala-1), `46.247.41.250` (+IPv6 `2a00:5da0:1000:1::2839`).
Домен `ledcast.kz` (TLS — фаза 2).

## 2. Что разворачиваем

Один Docker-стек из трёх сервисов + один том данных:

```
                    ledcast.kz (46.247.41.250)
                              │
        :80  ┌────────────────┴───────────────┐  :4222 (public)
             ▼                                 ▼
      ┌──────────────┐   Caddy            ┌──────────┐
      │  ledcast-hub │◄──(rev-proxy)──────│   NATS   │  nudge → плееры
      │    :9090     │  nats://nats:4222  │  :4222   │  (subject ledcast.pl.<id>)
      │ /admin /api  │                    └──────────┘
      │ /media       │
      └──────┬───────┘
             ▼
      volume hub-data ── /data/hub.db + /data/hub-media/
```

- **hub** (`ledcast-hub`) — единый Go-бинарь (spec_6). В него вшиты (`go:embed`)
  админка (`/admin`), api-docs, SQL-миграции. SQLite — чистый Go (CGO off) →
  статический бинарь. Наружу **не публикуется**, только через Caddy.
- **nats** — брокер nudge (spec_7.3). Порт **4222 публичный** (плееры подключаются
  из интернета) → auth обязателен (см. §6).
- **caddy** — реверс-прокси/TLS-термин. Сейчас HTTP `:80`, TLS-ready (§9).

## 3. Артефакты (`deploy/hub/`)

| Файл | Назначение |
|---|---|
| `Dockerfile` | Мультистейдж: admin(node) → бинарь(go, CGO off) → runtime(debian+ffmpeg) |
| `entrypoint.sh` | env → флаги запуска (`--db /data/hub.db`, `--media /data/hub-media`, …) |
| `docker-compose.yml` | Стек hub+nats+caddy, тома, порты |
| `Caddyfile` | Реверс-прокси (HTTP; TLS-блок закомментирован) |
| `nats.conf` | Сервер NATS: `include resolver.conf` (JWT/memory-resolver) |
| `nats/gen-creds.sh` | Чеканка operator/account/creds через `nsc` (в контейнере nats-box) |
| `gen-secrets.sh` | Создать `.env` (случайные токены) + вызвать `nats/gen-creds.sh` |
| `bootstrap.sh` | Голый Ubuntu → Docker + compose + swap 2G + firewall |
| `backup.sh` | Консистентный дамп `hub.db` (`.backup`) + tar медиатеки |
| `Makefile` | `bootstrap` / `secrets` / `build` / `up` / `down` / `logs` / `backup` |
| `.env.example` | Шаблон конфигурации (домен, TZ, токены, NATS) |
| `README.md` | Пошаговый runbook |

## 4. Данные и тома

Всё состояние — в именованном томе `hub-data`, монтируется в `/data`:
- `/data/hub.db` — **ядро**: партнёры, кампании, экраны, брони слотов, pull-токены
  плееров. Потеря = потеря парка. → бэкап обязателен (§8).
- `/data/hub-media/` — библиотека креативов (раздаётся плеерам). Растёт; на 40 ГБ
  диске это ограничивающий ресурс (≈60–70 роликов по 500 МБ).

## 5. Секреты

| Секрет | Где | Назначение |
|---|---|---|
| `LEDCAST_HUB_TOKEN` | `.env` | Bearer для мутирующих `/api` (админ-действия) |
| `LEDCAST_MEDIA_TOKEN` | `.env` | Bearer для `/media` (файл-сервер креативов) |
| `nats/hub.creds` | том hub | JWT-creds публикатора nudge |
| `nats/player.creds` | плееры | JWT-creds подписчика (shared, см. §6) |
| pull-токены плееров | `hub.db` | per-player bearer к `/plan`,`/report`,`/media` (выдаёт hub) |

`make secrets` генерит `HUB_TOKEN`/`MEDIA_TOKEN` (`openssl rand -hex 32`) и NATS-creds.
`.env` и `*.creds` — в `.gitignore`, не коммитятся.

## 6. NATS (nudge) — auth-модель

И хаб (`notify/nats.go`), и плеер (`hubagent/nats.go`) подключаются через
`nats.UserCredentials(...)` → это **децентрализованный JWT** (operator/account/user).
Токен-режим плеер не поддерживает — значит только creds-файлы.

**v1 — общий account + shared creds** (выбор оператора):
- Operator `LEDCAST` (+ system account), account `APP`.
- User `hub` — `allow-pub ledcast.pl.>` (публикатор nudge).
- User `player` — `allow-sub ledcast.pl.>`, `deny-pub >` (только слушает; одни creds
  на всех плееров — каждый подписан на свой `ledcast.pl.<id>`).
- Сервер — memory-resolver: `resolver.conf` (operator JWT + preload account JWT)
  генерит `nsc generate config --mem-resolver`.

Nudge — **несекретный сигнал** («проснись, ревизия X»); сам план/медиа плеер
всё равно тянет по аутентифицированному HTTP. Поэтому shared-creds приемлемо.

**Фаза 2 (харденинг):** per-player nkey/JWT (изоляция по subject) через
`--nats-creds-dir` + выдача creds в `/provision` (spec_7.9 §4.1); TLS на 4222.

## 7. Сеть и порты

| Порт | Куда | Публичный? |
|---|---|---|
| 80 | Caddy → hub | да (HTTP; 443 — фаза 2) |
| 4222 | NATS | **да** (плееры подключаются) |
| 9090 | hub | нет (только внутри compose) |
| 8222 | NATS monitor | нет (только localhost) |

firewall (`bootstrap.sh`, ufw): открыть 22/80/443/4222; `ufw enable` — вручную,
чтобы не оборвать SSH.

## 8. Бэкап

- **hub.db** — `make backup`: онлайн `.backup` (консистентный снапшот WAL) + tar
  медиатеки в `./backups/`. Рекомендуется cron (ночью) + выгрузка вне сервера.
- Плюс включить авто-бэкап у провайдера (кнопка «Подключить»).

## 9. TLS — фаза 2

Сейчас Caddy слушает `:80` (HTTP). Включение TLS = замена блока в `Caddyfile`:
`:80 { … }` → `{$HUB_DOMAIN} { reverse_proxy hub:9090 }` + `make restart`. Caddy
сам возьмёт Let's Encrypt (нужны открытые 80/443 и A-запись `ledcast.kz`).
После включения: перепровижинить плееры на `https://ledcast.kz` и NATS — на `tls://`.

## 10. Пост-деплой (обязательно)

1. **DNS**: A `ledcast.kz → 46.247.41.250` (опц. AAAA → IPv6).
2. **publicBaseUrl** в настройках hub (Админка → Настройки) = `http://ledcast.kz` —
   иначе `/provision` отдаёт плеерам пустой `hubUrl` (берётся из настроек, не флага).
3. **Плееры → NATS**: в deploy плеера задать `LEDCAST_HUB_NATS_URL=nats://ledcast.kz:4222`
   и примонтировать `player.creds` (`LEDCAST_HUB_NATS_CREDS=/data/nats.creds`).

## 11. Сайзинг (2 ГБ RAM / 40 ГБ)

- hub + nats + caddy в покое — десятки МБ RAM. Пик — `ffmpeg`-ингест при загрузке
  креатива (транскод). → `bootstrap.sh` создаёт **swapfile 2G** как страховку от OOM.
- 40 ГБ = потолок медиатеки. Мониторить `df -h`; чистить неиспользуемые креативы.

## 12. Runbook (первый запуск)

```
# на сервере, в deploy/hub/
sudo make bootstrap     # docker + compose + swap + firewall (один раз)
make secrets            # .env со случайными токенами + NATS creds
# отредактируй .env при необходимости (домен, TZ, auto-sync)
make up                 # собрать образ и поднять стек
make logs               # проверить старт
```

## 13. Вне scope (v1)

- Per-player NATS-изоляция и TLS на 4222 (фаза 2, §6/§9).
- Внешнее объектное хранилище медиа (код = локальный файл-сервер).
- HA/кластеризация, реплика БД (одна нода; бэкап — §8).
- CI/CD публикация образа в реестр (собираем на сервере через compose).
