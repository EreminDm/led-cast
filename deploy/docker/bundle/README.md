# ledcast player — ручной деплой (bundle)

Самодостаточный набор для запуска **плеера** на удалённой машине **без
репозитория и без GitHub**. Внутри — прекомпилированные бинари (linux amd64 +
arm64), крошечный Dockerfile (ставит только ffmpeg и копирует бинарь) и compose с
автоперезапуском. Go/Node на целевой машине не нужны.

## Что в bundle

```
ledcast-player-deploy/
├── ledcast-linux-amd64      # бинарь (self-contained: renderer + admin внутри)
├── ledcast-linux-arm64      # бинарь для ARM (нужный выбирается автоматически)
├── Dockerfile               # base debian + ffmpeg + COPY бинаря
├── docker-compose.yml       # сборка + запуск, restart: unless-stopped
├── entrypoint.sh            # флаги из env → бинарь
├── .env.example             # конфиг (id/hub/token)
└── README.md
```

## Требования на целевой машине

- Docker + Docker Compose.
- Интернет **на первый `up --build`** — подтянуть базовый образ `debian:bookworm-slim`
  и `ffmpeg` из apt (разово; дальше слои кэшируются). Дисплей не нужен.
- Сетевой доступ **от** плеера к hub (HTTP/TLS) и, опц., NATS.

## Запуск

```bash
# 1) перенести bundle на машину (scp/USB/rsync) и распаковать
tar xzf ledcast-player-deploy-*.tar.gz && cd ledcast-player-deploy

# 2) заполнить конфиг из hub → «Экраны → Конфиг»
cp .env.example .env
#   LEDCAST_PLAYER_ID  — id экрана (как в реестре hub)
#   LEDCAST_HUB_URL    — адрес hub
#   LEDCAST_HUB_TOKEN  — pull-токен (секрет)

# 3) собрать локальный образ и запустить (нужный arch подставится сам)
docker compose up -d --build

# 4) проверить
docker compose ps                       # healthy через ~30с
docker compose logs -f                   # plan applied → media ready → activated day
curl -s http://localhost:8080/api/health
```

В админке hub → «Раздача» экран станет `online` с играемым днём и медиа `100%`.
Экран/kiosk смотрит на `http://<host>:8080/`.

## Автоперезапуск

`restart: unless-stopped` — контейнер поднимается после падения процесса и после
ребута хоста; не встаёт только при ручном `docker compose stop`. `HEALTHCHECK` по
`/api/health` виден в `docker ps` (`healthy`/`unhealthy`). Для авто-пересоздания
при `unhealthy` — добавь [autoheal](https://github.com/willfarrell/docker-autoheal).

## Обновление версии

Замени бинари (`ledcast-linux-*`) на новые из свежего bundle и:

```bash
docker compose up -d --build     # пересоберёт образ, данные в volume целы
```

## Обслуживание

```bash
docker compose logs -f            # логи
docker compose stop / start       # пауза/старт (данные целы)
docker compose down               # остановить и удалить контейнер (volume цел)
docker compose down -v            # + сбросить данные экрана (БД + медиа)
```

## Ротация токена

Ротация pull-токена в hub («Экраны → Конфиг → Ротировать») мгновенно убивает
старый — плеер начнёт получать `403`. Обнови `LEDCAST_HUB_TOKEN` в `.env` и
`docker compose up -d` (пересоздаст контейнер).

## Диагностика

| симптом | причина |
|---|---|
| логи `hub ... status 401/403` | неверный/протухший `LEDCAST_HUB_TOKEN` |
| `status 404` на `/plan` | `LEDCAST_PLAYER_ID` не совпадает с id в hub |
| медиа не качается, `private`/`SSRF` в логах | hub на приватном IP → `LEDCAST_TRANSFER_ALLOW_PRIVATE=1` |
| `unhealthy` | плеер не отвечает на `:8080` — смотри `docker compose logs` |

## Полностью офлайн-машина?

Если на целевой машине нет интернета даже для базового образа/ffmpeg — не
собирай там, а сделай готовый образ на машине с Docker и перенеси одним файлом:

```bash
# на машине с Docker (в этой папке):
docker compose build
docker save ledcast-player:local | gzip > ledcast-player-image.tar.gz
# на целевой машине:
docker load < ledcast-player-image.tar.gz
docker compose up -d            # без --build (образ уже загружен)
```
