# ledcast player в Docker (pull-режим за NAT)

Запуск **плеера** (backend + renderer `/` + admin `/admin/`) в контейнере с
автоперезапуском. Hub и NATS разворачиваются отдельно. Плеер за NAT — только
исходящие соединения к hub (spec_7): регистрируешь экран в hub, берёшь его
конфиг, поднимаешь контейнер.

Один бинарь внутри: своя SQLite + ingest (ffmpeg встроен в образ). Дисплей
контейнеру не нужен — LED-экран/kiosk смотрит на `http://<host>:8080/` снаружи.

---

## Два пути

- **Вариант A — готовый образ из ghcr (репозиторий на машине НЕ нужен).**
  Рекомендуется. Образ собирает GitHub Actions по тегу, машина плеера только
  тянет его. См. [«Релиз через GitHub»](#релиз-через-github) ниже.
- **Вариант Б — сборка образа из исходников** на самой машине (нужен репозиторий).
  См. [«Сборка из исходников»](#3-собрать-и-запустить).

---

## Релиз через GitHub

### Один раз: залить репозиторий и настроить релизы

Workflow [`.github/workflows/release.yml`](../../.github/workflows/release.yml) по
тегу `vX.Y.Z` собирает **multi-arch** образ (amd64+arm64) в `ghcr.io` и кладёт
статические бинари в GitHub Release.

```bash
# в корне репозитория (на машине разработки)
git init && git add -A && git commit -m "ledcast player"
gh repo create <owner>/ledcast --private --source=. --push   # или через веб + git remote add
git tag v0.9.0 && git push origin v0.9.0                      # запускает сборку релиза
```

После сборки образ доступен как `ghcr.io/<owner>/ledcast-player:v0.9.0`
(и `:latest`). Приватный пакет — открой доступ или используй `docker login ghcr.io`
с токеном (scope `read:packages`).

### На удалённой машине: только образ, без репозитория

```bash
mkdir ledcast && cd ledcast
# скопировать сюда 2 файла: docker-compose.release.yml и .env
cp /path/to/deploy/docker/docker-compose.release.yml .
cp /path/to/deploy/docker/.env.example .env      # заполнить (см. §2), выставить LEDCAST_IMAGE
docker login ghcr.io                              # если образ приватный
docker compose -f docker-compose.release.yml up -d
```

Обновление на новую версию: поменять тег в `LEDCAST_IMAGE` (или `:latest`) →
`docker compose -f docker-compose.release.yml pull && up -d`.

Без GitHub можно и вручную: `scripts/build-release.sh` собирает те же бинари
локально в `dist/` (tar.gz + SHA256SUMS) — раскладываются как systemd-сервис
([`deploy/install-linux.sh`](../install-linux.sh)).

---

## 0. Что нужно (Вариант Б — сборка из исходников)

- Docker + Docker Compose на удалённой машине (**больше ничего** — Go/Node не нужны,
  всё собирается в образе; арх amd64/arm64 определяется автоматически).
- Доступ по сети от машины плеера **к** hub (HTTP/TLS) и, опц., NATS. Входящих к
  плееру не требуется.
- Исходники репозитория на машине сборки (или собери образ у себя и `docker save`/
  `push` на удалённую).

## 1. Зарегистрировать экран в hub и взять конфиг

В админке hub → **Экраны** → создать экран, режим **pull**, id `subject-safe`
(`^[A-Za-z0-9_-]+$`, напр. `abaya-5`). Затем **Экраны → Конфиг**: скопируй
`Hub URL`, `pull-токен`, (опц.) `NATS URL` и скачай `<id>.creds`, если hub ими
управляет.

## 2. Настроить `.env`

```bash
cd deploy/docker
cp .env.example .env
# заполни LEDCAST_PLAYER_ID / LEDCAST_HUB_URL / LEDCAST_HUB_TOKEN (и NATS при наличии)
```

Ключевое:

| переменная | значение |
|---|---|
| `LEDCAST_PLAYER_ID` | id экрана из hub (должен совпадать) |
| `LEDCAST_HUB_URL` | `Hub URL` из конфига |
| `LEDCAST_HUB_TOKEN` | pull-токен (секрет) |
| `LEDCAST_HUB_NATS_URL` | `NATS URL` или пусто (только поллинг) |
| `LEDCAST_TRANSFER_ALLOW_PRIVATE` | `1`, если hub на приватном IP/VPN; иначе `0` |

## 3. Собрать и запустить

```bash
docker compose up -d --build
```

Первый билд качает зависимости и собирает фронты+бинарь (несколько минут). Дальше
слои кэшируются. Проверка:

```bash
docker compose ps                       # healthy через ~30с
docker compose logs -f player           # видно: plan applied → media ready → activated day
curl -s http://localhost:8080/api/health
```

В админке hub → **Раздача** экран станет `online`, с играемым днём и медиа `100%`.

## 4. Автоперезапуск

`restart: unless-stopped` (в compose): контейнер поднимается **после падения
процесса и после ребута хоста**; не поднимается только если остановлен вручную
(`docker compose stop`). Плюс `HEALTHCHECK` по `/api/health` — статус видно в
`docker ps` (`healthy`/`unhealthy`).

Альтернативы (поправить `restart:` в compose): `always` (даже после ручной
остановки — при рестарте демона), `on-failure[:N]` (только при ненулевом выходе,
без подъёма после ребута).

Хочешь ещё и авто-пересоздание при `unhealthy` — добавь внешний вотчдог или
[Docker autoheal](https://github.com/willfarrell/docker-autoheal); healthcheck уже
готов.

## 5. Экран/kiosk

Контейнер headless. На устройстве с дисплеем запусти браузер-kiosk на
`http://<host>:8080/` (тот же хост — `http://localhost:8080/`). Для bare-metal
Linux есть [`deploy/kiosk-start.sh`](../kiosk-start.sh) (cage + chromium) и
[`deploy/install-linux.sh`](../install-linux.sh) — kiosk можно держать вне Docker,
он просто ходит на порт контейнера.

## 6. Обновление / обслуживание

```bash
git pull                                 # новый код плеера
docker compose up -d --build             # пересобрать и перезапустить
docker compose down                      # остановить (данные в volume целы)
docker volume inspect docker_ledcast-data  # где лежат БД+медиа
```

Данные (`ledcast.db`, `media/`) — в volume `ledcast-data` (`/data` в контейнере),
переживают пересборку. Полный сброс экрана: `docker compose down -v`.

## 7. Ротация токена

Если в hub ротировать pull-токен (**Экраны → Конфиг → Ротировать**), старый
немедленно умирает — плеер начнёт получать `403`. Обнови `LEDCAST_HUB_TOKEN` в
`.env` и `docker compose up -d` (пересоздаст контейнер с новым токеном).

## Диагностика

| симптом | причина |
|---|---|
| логи `hub ... status 401/403` | неверный/протухший `LEDCAST_HUB_TOKEN` (сверь с hub) |
| `status 404` на `/plan` | `LEDCAST_PLAYER_ID` не совпадает с id в реестре hub |
| медиа не качается, `SSRF`/`private` в логах | hub на приватном IP → `LEDCAST_TRANSFER_ALLOW_PRIVATE=1` |
| `unhealthy` | плеер не отвечает на `:8080` — смотри `docker compose logs` |
