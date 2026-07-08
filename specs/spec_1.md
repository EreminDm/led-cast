# LED-плеер «ledcast» — техническая спецификация

> Рабочее название: **ledcast**. Документ предназначен для реализации в Claude Code.
> Язык кодовой базы — английский, комментарии и эта спека — русский.

---

## 1. Цель и контекст

Система управления контентом для LED-экрана, подключённого через синхронный/dual-mode бокс Huidu. ПК рендерит композицию в Chromium (kiosk) и отдаёт картинку по HDMI; бокс захватывает прямоугольник размером с панель и гонит его на приёмные карты R500 → LED.

Ключевые возможности:

- Экран разбит на **3 зоны**: информационная (погода/время/пробки), социальная, рекламная.
- Поверх зон — **2 альфа-слоя**: полноэкранный тейковер и слой только над рекламной зоной.
- **Удалённое управление** контентом: заливка файлов, смена наполнения зон и слоёв **на лету**, без перезапуска.
- **Offline-first**: показ работает локально, сеть нужна только для управления.

### Аппаратная цепочка

```
ПК (Chromium kiosk) ──HDMI──> Huidu sync/dual-mode box ──Ethernet──> R500 ──> LED-панели
```

При пропадании HDMI бокс играет свой контент из флеша (бесплатный фолбэк — экран не чёрный).

---

## 2. Архитектура

Три процесса на одном ПК + удалённая админка:

| Компонент | Роль | Технология |
|---|---|---|
| **Backend** | Источник истины: состояние, расписание, заливка, API | Go (один бинарь) |
| **Renderer** | Поверхность отображения: зоны + слои, fullscreen | Chromium kiosk + статический SPA (TS) |
| **Admin UI** | Удалённое управление с ноутбука/телефона | React + TypeScript (Vite) |

- Backend отдаёт renderer'у страницу и ассеты по HTTP и шлёт команды по WebSocket.
- Renderer — «тупой»: получает команды, мутирует зоны/слои, репортит статус.
- Admin общается с backend по REST + WebSocket по сети.
- Модель `Composition` — единая для backend и renderer; renderer её только отрисовывает.

---

## 3. Технологический стек

**Backend (Go)**
- Роутер: `chi` (или `echo`).
- WebSocket: `github.com/coder/websocket` (бывш. nhooyr) или `gorilla/websocket`.
- БД: SQLite через `modernc.org/sqlite` (чистый Go, без cgo).
- Встраивание сборок admin/renderer: `embed.FS` → один бинарь.
- Медиа-обработка: внешний `ffmpeg`/`ffprobe` через `os/exec`.
- Загрузка больших файлов: chunked / `tus` (resumable).

**Renderer (kiosk)**
- Vanilla TypeScript + Vite (без тяжёлого фреймворка — поверхность простая).
- Каждая зона — отдельный `<iframe>` для изоляции.
- WebSocket-клиент, двухбуферный кроссфейд, VP9-alpha видео для анимированных оверлеев.

**Admin UI**
- React + TypeScript + Vite + Tailwind.
- REST + WebSocket-подписка на статус.

**Платформа / деплой**
- ОС киоска: **Ubuntu Server LTS** (рекомендуется для 24/7). Windows возможен, см. §11.
- Kiosk-композитор: **cage** (Wayland single-app) или Xorg + openbox.
- Управление сервисами: systemd.

---

## 4. Модель данных

### 4.1 Доменные сущности

```go
// Композиция — то, что показано на экране целиком.
type Composition struct {
    ID     string `json:"id"`
    Name   string `json:"name"`
    Canvas Size   `json:"canvas"` // ровно физическое разрешение панели, px
    Zones  []Zone `json:"zones"`  // фиксированные прямоугольники
    Layers []Layer `json:"layers"` // альфа-слои поверх зон (z-order)
}

type Size struct{ W, H int }
type Rect struct{ X, Y, W, H int } // в пикселях canvas

type ZoneKind string // "info" | "social" | "ad"

type Zone struct {
    ID       string   `json:"id"`
    Kind     ZoneKind `json:"kind"`
    Rect     Rect     `json:"rect"`
    Playlist string   `json:"playlist"` // id плейлиста, крутящегося в зоне
}

type LayerKind string // "fullscreen" | "ad_overlay"

type Layer struct {
    ID      string    `json:"id"`
    Kind    LayerKind `json:"kind"`
    Z       int       `json:"z"`       // z-index; fullscreen > ad_overlay
    Target  string    `json:"target"`  // "" = весь экран | zone_id
    Source  string    `json:"source"`  // asset_id (video/image) или пусто (translucent)
    Opacity float64   `json:"opacity"` // 0..1, текущая прозрачность
    Visible bool      `json:"visible"`
    Enter   Transition `json:"enter"`
    Exit    Transition `json:"exit"`
}

type Transition struct {
    Kind     string `json:"kind"`     // "cut" | "fade" | "slide"
    DurMs    int    `json:"durMs"`
}

// Плейлист — последовательность элементов, крутящихся в зоне.
type Playlist struct {
    ID    string         `json:"id"`
    Items []PlaylistItem `json:"items"`
    Loop  bool           `json:"loop"`
}

type PlaylistItem struct {
    AssetID  string `json:"assetId"`
    DurSec   int    `json:"durSec"`   // для картинок/виджетов; видео = своя длина
    Fit      string `json:"fit"`      // "cover" | "contain"
}

// Ассет — медиа или виджет.
type AssetKind string // "video" | "image" | "alpha_video" | "widget"

type Asset struct {
    ID        string    `json:"id"`
    Kind      AssetKind `json:"kind"`
    Path      string    `json:"path"`      // относительный путь в библиотеке
    Thumb     string    `json:"thumb"`
    Width     int       `json:"width"`
    Height    int       `json:"height"`
    DurationS float64   `json:"durationS"`
    WidgetURL string    `json:"widgetUrl"` // для kind=widget (weather/clock/traffic)
    CreatedAt time.Time `json:"createdAt"`
}

// Расписание — когда какая композиция/оверлей активны.
type Schedule struct {
    ID            string `json:"id"`
    CompositionID string `json:"compositionId"`
    Window        Window `json:"window"`
    Priority      int    `json:"priority"` // выше приоритет прерывает
}

type Window struct {
    Days  []int  `json:"days"`  // 0..6
    Start string `json:"start"` // "HH:MM"
    End   string `json:"end"`
}
```

### 4.2 Схема SQLite

```sql
CREATE TABLE assets (
  id TEXT PRIMARY KEY, kind TEXT NOT NULL, path TEXT NOT NULL,
  thumb TEXT, width INTEGER, height INTEGER, duration_s REAL,
  widget_url TEXT, created_at TEXT NOT NULL
);
CREATE TABLE playlists (id TEXT PRIMARY KEY, loop INTEGER NOT NULL DEFAULT 1);
CREATE TABLE playlist_items (
  id INTEGER PRIMARY KEY AUTOINCREMENT, playlist_id TEXT NOT NULL,
  asset_id TEXT NOT NULL, position INTEGER NOT NULL,
  dur_sec INTEGER, fit TEXT,
  FOREIGN KEY(playlist_id) REFERENCES playlists(id)
);
CREATE TABLE compositions (id TEXT PRIMARY KEY, name TEXT, canvas_w INTEGER, canvas_h INTEGER);
CREATE TABLE zones (
  id TEXT PRIMARY KEY, composition_id TEXT NOT NULL, kind TEXT NOT NULL,
  x INTEGER, y INTEGER, w INTEGER, h INTEGER, playlist_id TEXT,
  FOREIGN KEY(composition_id) REFERENCES compositions(id)
);
CREATE TABLE layers (
  id TEXT PRIMARY KEY, composition_id TEXT NOT NULL, kind TEXT NOT NULL,
  z INTEGER, target TEXT, source TEXT, opacity REAL, visible INTEGER,
  enter_kind TEXT, enter_dur INTEGER, exit_kind TEXT, exit_dur INTEGER,
  FOREIGN KEY(composition_id) REFERENCES compositions(id)
);
CREATE TABLE schedules (
  id TEXT PRIMARY KEY, composition_id TEXT NOT NULL,
  days TEXT, start TEXT, end TEXT, priority INTEGER DEFAULT 0
);
```

---

## 5. Renderer (киоск)

### 5.1 Структура страницы

```
.screen  (grid, размер = canvas, pinned top-left)
 ├── iframe[data-zone=info]     grid-area: info
 ├── iframe[data-zone=social]   grid-area: social
 ├── iframe[data-zone=ad]       grid-area: ad
 ├── .layer.ad-overlay          z-index: 50   (поверх зоны ad)
 └── .layer.fullscreen          z-index: 100  (поверх всего)
```

```css
html, body { margin: 0; background: #000; overflow: hidden; }
.screen {
  position: absolute; top: 0; left: 0;       /* левый-верхний угол HDMI-кадра */
  display: grid;
  grid-template-areas: "info info" "social ad";
  grid-template-rows: var(--info-h) 1fr;
  grid-template-columns: 1fr var(--ad-col);
  /* width/height = canvas.w/canvas.h, задаются из конфига */
}
.screen > iframe { border: 0; width: 100%; height: 100%; }
.layer { position: absolute; opacity: 0; transition: opacity var(--fade, .4s) ease; pointer-events: none; }
.layer.fullscreen { inset: 0; }
.layer.ad-overlay { /* координаты из rect зоны ad */ }
.layer.visible { opacity: 1; }
```

### 5.2 Зоны

- Каждая зона — отдельный `<iframe>` → изоляция: падение/перезагрузка одной зоны не трогает другие.
- Внутри зоны крутится свой плейлист (логика в самом iframe; backend шлёт зоне обновлённый плейлист).
- Типы контента зоны:
  - **info** — виджеты данных (погода, часы, пробки) как HTML, тянут внешние API; см. §13 (источники — параметр).
  - **social** — лента/посты (HTML).
  - **ad** — видео (`<video>` H.264/MP4) и картинки, плейлист креативов.

### 5.3 Hot-swap без мигания

- Видео/картинка: новый ассет грузится в скрытый элемент → по `canplaythrough`/`onload` кроссфейд по `opacity` → старый удаляется. Не менять `src` на видимом элементе.
- Текст/данные виджетов: патч DOM напрямую, без перезагрузки медиа.
- По команде `preload` renderer кэширует ассет заранее (blob), свапает по `swap`.

### 5.4 Альфа-слои

- `fullscreen` — перекрывает `inset:0`, `z-index:100`. Используется для тейковера (спонсор, экстренное объявление). Держится всегда смонтированным сверху → мгновенный триггер.
- `ad_overlay` — спозиционирован по `rect` зоны ad, `z-index:50`.
- Источник слоя:
  - пусто + `background: rgba(...)` → полупрозрачная плашка/затемнение;
  - `image` (PNG с альфой);
  - `alpha_video` → `<video>` с **VP9-alpha WebM** (Chromium играет нативно, композитится с прозрачностью).
- Включение/затухание — класс `.visible` + `--fade`, по команде из backend.

### 5.5 Разрешение и HDMI

- `canvas` = физический размер панели в пикселях (W×H). Параметр конфига.
- HDMI-выход ПК ставится в режим, который **принимает бокс** (напр. 1280×720). Бокс захватывает из кадра прямоугольник W×H **от левого-верхнего угла**.
- `.screen` пиннится в `top:0; left:0` и имеет размер ровно W×H; остальная часть HDMI-кадра — чёрная.
- Никакого масштабирования: рендер 1:1.

---

## 6. Backend API

Базовый префикс `/api`. Аутентификация — токен в заголовке (для admin); renderer ходит локально.

### 6.1 REST

| Метод | Путь | Назначение |
|---|---|---|
| GET | `/api/health` | Здоровье процесса |
| GET | `/api/state` | Текущая композиция целиком (для bootstrap renderer'а) |
| GET/POST | `/api/assets` | Список / загрузка ассета (multipart или tus) |
| DELETE | `/api/assets/{id}` | Удалить ассет |
| GET/PUT | `/api/compositions/{id}` | Получить / обновить композицию |
| PUT | `/api/zones/{id}/playlist` | Назначить/обновить плейлист зоны |
| GET/POST/PUT | `/api/playlists` | CRUD плейлистов |
| POST | `/api/layers/{id}/show` | Показать слой (с transition) |
| POST | `/api/layers/{id}/hide` | Скрыть слой |
| PATCH | `/api/layers/{id}` | Патч свойств слоя (opacity, source) |
| GET/POST | `/api/schedules` | CRUD расписания |

Загрузка ассета возвращает запись `Asset` после прохождения ingest-пайплайна (§7).

### 6.2 WebSocket-протокол

Эндпоинт `/ws`. Конверт сообщения:

```json
{ "type": "string", "target": "string|null", "payload": { } }
```

**Server → Renderer** (команды):

| type | payload | действие |
|---|---|---|
| `setComposition` | `Composition` | Полная пересборка (на bootstrap/reconnect) |
| `setZonePlaylist` | `{ zoneId, playlist }` | Обновить плейлист зоны |
| `preload` | `{ assetId, url }` | Закэшировать ассет заранее |
| `swapZone` | `{ zoneId, assetId }` | Сменить текущий элемент зоны (кроссфейд) |
| `showLayer` | `{ layerId, transition }` | Показать альфа-слой |
| `hideLayer` | `{ layerId, transition }` | Скрыть альфа-слой |
| `patchLayer` | `{ layerId, opacity?, source? }` | Живой патч слоя |
| `reloadZone` | `{ zoneId }` | Хард-перезагрузка iframe зоны |

**Renderer → Server** (статус):

| type | payload |
|---|---|
| `hello` | `{ rendererVersion, canvas }` |
| `heartbeat` | `{ ts, fps?, mem? }` |
| `zoneStatus` | `{ zoneId, playingAssetId, ok }` |
| `error` | `{ zoneId?, message }` |

На `hello` сервер отвечает `setComposition` (полное состояние). При reconnect renderer всегда подтягивает полное состояние, затем применяет дельты.

---

## 7. Ingest-пайплайн

```
upload(staging) → ffprobe(validate) → нормализация → thumbnail → register(DB) → emit event
```

- **Видео** → перекодировать в H.264/MP4 (yuv420p, faststart) под целевое разрешение/fps зоны.
- **Альфа-видео** → VP9 + alpha в WebM (`-c:v libvpx-vp9 -pix_fmt yuva420p`).
- **Картинки** → проверить размер, при необходимости даунскейл; сгенерировать thumbnail.
- Кодек критичен: всё видео приводим к гарантированно играбельному в Chromium формату на входе, не надеемся на исходники.
- После регистрации — событие «контент обновлён» (для admin и, при необходимости, `preload` на renderer).

---

## 8. Планировщик

- Тикер (горутина) раз в N секунд вычисляет активную композицию по `Schedule` (dayparting).
- Приоритет: расписание с большим `priority` прерывает текущее (напр. дневной баннер vs. ночной).
- Тейковер (fullscreen-слой) — отдельный механизм поверх расписания, триггерится мгновенно командой, не дожидаясь тика.

---

## 9. Структура репозитория

```
ledcast/
├── backend/
│   ├── cmd/ledcast/main.go         # точка входа, флаги, запуск
│   ├── internal/
│   │   ├── api/                    # REST-хендлеры
│   │   ├── ws/                     # WebSocket-хаб
│   │   ├── store/                  # SQLite, миграции, репозитории
│   │   ├── ingest/                 # ffmpeg/ffprobe пайплайн
│   │   ├── scheduler/              # dayparting
│   │   ├── model/                  # доменные структуры (§4.1)
│   │   └── static/                 # embed.FS сборок renderer/admin
│   ├── migrations/                 # *.sql
│   └── go.mod
├── renderer/                       # киоск-SPA (Vite + TS)
│   ├── src/
│   │   ├── main.ts                 # bootstrap, WS-клиент, диспетчер команд
│   │   ├── compositor.ts           # зоны (iframes) + слои, hot-swap
│   │   ├── zones/                  # info / social / ad iframe-страницы
│   │   └── layers.ts               # альфа-слои, fade, alpha-video
│   └── index.html
├── admin/                          # React + TS + Tailwind
│   └── src/
├── deploy/
│   ├── systemd/                    # юниты (backend, kiosk)
│   ├── chromium-flags.conf
│   └── README.md
└── SPEC.md                         # этот документ
```

---

## 10. Chromium kiosk — запуск

Флаги (Wayland через `cage`, Intel-декод как пример):

```bash
cage -- chromium \
  --kiosk --app=http://localhost:8080/ \
  --ozone-platform=wayland \
  --enable-features=VaapiVideoDecoder \
  --disable-features=Translate \
  --autoplay-policy=no-user-gesture-required \
  --noerrdialogs --disable-infobars \
  --check-for-update-interval=31536000
```

- На NVIDIA путь декодирования отдельный; на Intel — VA-API; уточнить под железо ПК (см. §13).
- `--app` вместо `--kiosk` URL даёт чистое окно без хрома браузера.
- Курсор скрыть (`unclutter` или CSS `cursor:none`).

---

## 11. Надёжность и деплой

- **systemd**: два юнита — `ledcast-backend.service` и `ledcast-kiosk.service`, оба `Restart=always`.
- **Автозапуск** kiosk в fullscreen на нужном выходе при загрузке.
- **Watchdog**: heartbeat renderer'а; если нет N секунд — перезапуск kiosk-юнита.
- **Offline-first**: библиотека ассетов и состояние локальны; сеть только для управления.
- **Async-фолбэк**: при пропадании HDMI бокс Huidu играет свой флеш-контент.
- **Health**: `GET /api/health`; опциональный phone-home статуса для удалённого мониторинга.
- **Логи**: backend — structured (slog); renderer шлёт `error` по WS.
- **Windows-вариант**: Chromium kiosk + автозапуск через Task Scheduler; ffmpeg в PATH; SQLite тот же. Менее предпочтителен для необслуживаемого 24/7, но рабочий (прецедент — Pepsi-сетап на miniPC).

Пример systemd-юнита backend:

```ini
[Unit]
Description=ledcast backend
After=network.target

[Service]
ExecStart=/opt/ledcast/ledcast --addr :8080 --db /var/lib/ledcast/ledcast.db --media /var/lib/ledcast/media
Restart=always
RestartSec=2
User=ledcast

[Install]
WantedBy=multi-user.target
```

---

## 12. Нефункциональные требования

- Работа 24/7 без деградации; периодическая управляемая перезагрузка зон ночью (через `reloadZone`).
- Кроссфейды без визуального мигания.
- Латентность команды «показать слой» → отображение < 200 мс.
- Стабильность памяти: изоляция зон по iframe, мониторинг через heartbeat.
- Восстановление после reconnect: renderer всегда подтягивает полное состояние.

---

## 13. Открытые вопросы и параметры конфигурации

Заполнить до/в процессе реализации:

1. **Физическое разрешение панели** (W×H, px) — определяет `canvas` и режим HDMI.
2. **HDMI-режим бокса** — какие тайминги принимает конкретный бокс (напр. 1280×720@60).
3. **Геометрия зон** — точные `rect` для info/social/ad (доли экрана).
4. **ОС киоска** — Ubuntu (рекомендуется) или Windows.
5. **GPU ПК** — Intel / NVIDIA / др. → флаги аппаратного декодирования.
6. **Источники данных для info-зоны** (Алматы):
   - погода — провайдер API;
   - время — локально;
   - пробки — источник (напр. 2GIS/Yandex; уточнить доступность API).
7. **Нужна ли admin UI в v1** или достаточно REST + ручных вызовов на старте.
8. **Аутентификация admin** — токен/пароль/без (если только в LAN).

---

## 14. План реализации (milestones)

Каждый этап — самодостаточная задача для Claude Code, с проверяемым результатом.

**M0. Скелет**
Монорепо по §9. Backend: `chi` + статика + `/api/health`. Renderer: пустая `.screen` с grid и тремя серыми iframe-заглушками. Запуск под `cage`/Chromium, картинка на экране.

**M1. WebSocket + bootstrap**
WS-хаб. Renderer на `hello` получает `setComposition` (захардкоженная композиция). Отрисовка зон по `rect`, размеры из конфига. Heartbeat.

**M2. Зоны и плейлисты**
SQLite + миграции. CRUD плейлистов. Зона ad крутит плейлист видео/картинок с hot-swap (кроссфейд). info/social — заглушки-виджеты.

**M3. Альфа-слои**
Два слоя (fullscreen, ad_overlay). Команды `showLayer/hideLayer/patchLayer` + fade. Поддержка translucent-плашки, PNG-альфы и VP9-alpha видео.

**M4. Ingest и ассеты**
Загрузка файлов (multipart, затем tus). Пайплайн ffprobe → ffmpeg-нормализация → thumbnail → регистрация. Библиотека ассетов.

**M5. Планировщик**
Расписание (dayparting) + приоритеты. Тейковер-триггер поверх расписания.

**M6. Admin UI**
React: библиотека ассетов, редактор плейлистов зон, кнопки слоёв (show/hide/fade), управление расписанием, статус по WS.

**M7. Деплой и харднинг**
systemd-юниты, watchdog, автозапуск, ночная перезагрузка зон, логирование, health/phone-home. Embed сборок в один бинарь.

---

## 15. Замечания по интеграции с Claude Code

- Идти по milestones последовательно; M0–M3 дают рабочий «скелет с картинкой и переключениями».
- Перед M2 зафиксировать параметры из §13 (минимум: разрешение, режим HDMI, геометрия зон, ОС).
- Доменные структуры из §4.1 и WS-протокол из §6.2 — это контракт; не отклоняться без обновления спеки.
- Рендер 1:1, никакого масштабирования — это инвариант (§5.5).
