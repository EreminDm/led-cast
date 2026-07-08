# ledcast — проигрыватель

LED-плеер для синхронного бокса Huidu. Этот репозиторий — **проигрыватель**: backend (источник
истины + API/WS), renderer (Chromium kiosk) и admin UI. Спека: [specs/spec_1.md](specs/spec_1.md).

**Удалённое управление (API):**
- [docs/api-playlists.md](docs/api-playlists.md) — плейлисты (CRUD, проверка медиа
  `MISSING_ASSETS`, bearer-токен). Спека: [spec_2](specs/spec_2_remote_playlists.md).
- [docs/api-media-sync.md](docs/api-media-sync.md) — торрент-подобная загрузка медиа
  (анонс → чанки pull/push → sha256 → ingest). Спека: [spec_3](specs/spec_3_remote_media_sync.md).
- [docs/api-activation.md](docs/api-activation.md) — активация/деактивация плейлиста
  на зону (гейт по медиа `MISSING_ASSETS`). Спека: [spec_4](specs/spec_4_remote_activation.md).
- [docs/api-analytics.md](docs/api-analytics.md) — аналитика / proof-of-play
  (события + скриншоты экрана, партнёры, share of voice). Спека: [spec_5](specs/spec_5_analytics.md).

Интерактивно в браузере (Swagger UI, встроен в бинарь): **`/api/docs/`**;
OpenAPI-спека — **`/api/openapi.yaml`**.

**Централизованное управление парком (control plane):**
- [docs/api-campaigns.md](docs/api-campaigns.md) — кампании: отдельный сервис `hub/`
  над ~100 экранами. Реестр плееров, планнер кампаний с позиционными слотами
  (14/плеер) и движком конфликтов, сборка дневного плейлиста и раздача на плееры
  через spec_2/3/4. Плееры остаются исполнителями. Спека: [spec_6](specs/spec_6_campaigns.md).
  Swagger UI hub: **`http://<hub>:9090/api/docs/`**.
- [docs/api-pull-distribution.md](docs/api-pull-distribution.md) — **pull-раздача**
  для экранов **без белого IP** (за NAT): плеер сам исходящим HTTP тянет недельный
  план (spec_7.2) и медиа по sha (spec_7.5), будится nudge'ом по NATS (spec_7.3),
  ротирует день по времени hub (spec_7.1/7.6), шлёт репорты (spec_7.7) — hub
  подсвечивает рантайм (spec_7.8). Безопасность (per-player токены, авторизация
  `/media`, NATS-креды, лимиты, провижининг) и e2e — spec_7.9. Обзор серии
  **spec_7.1–7.9** и деплой-модель — в этом документе.

Бэкенд и фронтенды разнесены по директориям:

```
player/
├── backend/    # Go: REST API, WebSocket-хаб, SQLite, ingest, планировщик, embed статики
├── renderer/   # Kiosk-SPA (Vite + TS): зоны (iframes) + альфа-слои, рендер 1:1
├── admin/      # React + TS + Tailwind: панель управления (отдаётся на /admin/)
├── hub/        # control-plane над парком (spec_6): backend (Go) + admin (React)
├── deploy/     # systemd, chromium-flags (M7)
├── scripts/    # dev.sh, build.sh, build-hub.sh
└── specs/
```

Плеер и hub — **разные бинари** и **разные Go-модули** (hub не импортирует
internal-пакеты плеера; связь только по HTTP). Сборка hub:

```bash
scripts/build-hub.sh        # hub/admin → embed → bin/ledcast-hub
bin/ledcast-hub --addr :9090
# открой http://localhost:9090/admin/  (Swagger: /api/docs/)
```

В проде один бинарь отдаёт renderer на `/`, admin на `/admin/`, медиа на `/media/`.

## Требования

- **Go** (тулчейн в `~/.go-sdk/go`, добавлен в PATH через `~/.zshrc`)
- **Node** ≥ 20 / npm
- **ffmpeg / ffprobe** (ingest, M4) — статичные сборки в `~/.ffmpeg-bin`, в PATH через `~/.zshrc`.
  Бинарь принимает `--ffmpeg` / `--ffprobe`, по умолчанию ищет в PATH.

## Запуск (dev)

```bash
scripts/dev.sh          # backend :8080 + renderer dev :5173 (HMR)
# открой http://localhost:5173
```

Renderer в dev проксирует `/api` и `/ws` на backend `:8080`.

## Сборка (single-binary)

```bash
scripts/build.sh        # renderer build -> embed в backend -> bin/ledcast
bin/ledcast --addr :8080
# открой http://localhost:8080
```

## Статус по milestones (§14 спеки)

- [x] **M0** — скелет: backend `chi` + `/api/health` + статика; renderer `.screen` с зонами-заглушками.
- [x] **M1** — WebSocket-хаб + bootstrap: `hello → setComposition`, heartbeat, reconnect с бэкоффом.
- [x] **M2** — SQLite + миграции + seed; CRUD плейлистов; ad-зона (iframe) крутит плейлист с hot-swap
      кроссфейдом; `setZonePlaylist` на лету по REST; info — часы, social — заглушка. `/media/*` отдаётся backend'ом.
- [x] **M3** — альфа-слои `fullscreen`/`ad_overlay`: `showLayer/hideLayer/patchLayer` + fade по `transition`;
      translucent-плашка, PNG/alpha-картинка, VP9-alpha видео (код); состояние слоёв персистится и едет в `setComposition`.
- [x] **M4** — ingest `POST /api/assets` (multipart): ffprobe-валидация → ffmpeg-нормализация
      (H.264/mp4 faststart · VP9-alpha webm · даунскейл картинок) → thumbnail → регистрация; библиотека `lib/`.
- [x] **M5** — планировщик (dayparting + приоритеты, окно через полночь) переключает активную композицию
      по тику и рассылает сцену; тейковер `POST/DELETE /api/takeover` — мгновенный fullscreen поверх расписания.
- [x] **M6** — admin UI (React+TS+Tailwind, отдаётся на `/admin/`): эфир (зоны/слои/тейковер/статус),
      библиотека+загрузка, редактор плейлистов, расписание. Поллинг `GET /api/status` (clients/heartbeat/зоны/ошибки).
- [x] **M7** — деплой/харднинг: single-binary (renderer+admin embed), systemd-юниты (backend/kiosk/watchdog),
      `cage`+Chromium, watchdog по heartbeat, ночная перезагрузка зон (`--night-reload`); кросс-компиляция Linux amd64/arm64.
      См. [deploy/README.md](deploy/README.md).
