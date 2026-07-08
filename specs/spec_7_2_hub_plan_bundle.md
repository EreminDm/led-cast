# Спека 7.2 — Hub: план-эндпоинт + сборка недельного бандла

> Часть серии **spec_7 — pull-раздача через брокер** (экраны без белого IP).
> Зависит от **7.1** (`hubclock`, `serverTime`). Даёт авторитетный HTTP-источник
> плана, который плеер сам забирает (7.4) и раскатывает по дням (7.5/7.6).
> NATS здесь **не** участвует — это чистый HTTP-контракт; nudge-слой — в **7.3**.
>
> **Статус: реализовано** (T7.2.1–T7.2.5 ✅). Режим `push|pull` (миграция
> `0007_player_mode.sql`), `store.CompileBundle` (контент-адрес по sha256, дедуп-
> манифест, стабильная `revision`), `GET /api/players/{id}/plan`, настройки
> `public_base_url`/`plan_horizon_days` + раздел «Настройки» админки, радио
> push/pull и чипы режима в реестре. Push-раздача (`SyncAll`/`SyncPlayer`)
> исключает pull. Доки [`docs/api-hub-plan.md`](../docs/api-hub-plan.md) + Swagger
> (`/plan`, `PlanBundle`). Проверено: `go test ./...` (hub) зелёный, vet чист;
> e2e-smoke (curl: bundle/serverTime/revision, 404/400, pull→skipped, дефолт push,
> invalid mode→400) и headless-скрины (Настройки с pull-секцией, чипы push/pull).

## 1. Цель

Дать каждому плееру забрать **свой план на неделю вперёд** одним HTTP-запросом:

- у плеера в реестре появляется режим **`mode: push | pull`** — «не убираем IP,
  добавляем вторую опцию» (постановка). `push` — прежний путь `distribute.go`
  (hub ходит на плеер, spec_6 §8) без изменений; `pull` — hub **не ходит** на
  плеер, только отдаёт план по HTTP и медиа через `/media/`;
- `GET /api/players/{id}/plan` → **бандл** `[сегодня..+7]`: плейлисты по дням +
  дедуплицированный **манифест медиа по sha256** + `serverTime` + стабильная
  `revision`;
- плеер ссылается на медиа **по контент-адресу (sha256)**, а не по hub-id —
  никакого маппинга hub-id→player-id (в отличие от push, [distribute.go:60](../hub/backend/internal/distribute/distribute.go#L60)).

Компиляция одного дня уже есть — `store.CompilePlaylist(playerID, date)`
([compile.go:11](../hub/backend/internal/store/compile.go#L11)); бандл её
переиспользует по каждому дню горизонта.

## 2. Контекст и связь со спеками

- **7.1** — `serverTime`/`date` в бандле берутся из `hubclock`; горизонт считается
  от `hubclock.Today()`.
- **7.3** — при изменении плана pull-плеера hub шлёт крошечный nudge
  `ledcast.pl.<id> = {revision}`; плеер, увидев новую `revision`, идёт за бандлом
  сюда. `revision` из этой спеки — тот же идентификатор.
- **7.4** — плеер забирает бандл (поллинг + on-nudge + on-reconnect), сравнивает
  `revision` с применённой (идемпотентность).
- **7.5** — манифест медиа = **окно ретеншна**: плеер держит только эти файлы,
  тянет недостающие pull-передачей (spec_3), остальное hub-медиа вычищает.
- **spec_6 §6** — существующий `GET /api/players/{id}/playlist?date=` (превью
  одного дня) остаётся; новый `/plan` — многодневный бандл для раздачи.

## 3. Модель данных

### 3.1 Режим плеера

Миграция `0007_player_mode.sql`: `ALTER TABLE players ADD COLUMN mode TEXT NOT
NULL DEFAULT 'push'`. В `model.Player` — поле `Mode string` (`push`|`pull`).

```
const PlayerModePush = "push"   // hub ходит на плеер (spec_6 §8) — прежнее поведение
const PlayerModePull = "pull"   // плеер сам забирает план + медиа (spec_7)
```

- Дефолт `push` — обратная совместимость: существующие плееры не меняют поведение.
- У `pull`-плеера `baseUrl` **необязателен** (hub на него не ходит).
- **Push-раздача исключает pull-плееров:** `distribute.SyncAll/SyncPlayers/
  SyncPlayer` пропускают `mode==pull` (их «раздача» — nudge из 7.3 + этот
  эндпоинт), чтобы hub не пытался достучаться до экрана за NAT.

### 3.2 Настройки (ключи в таблице `settings` из 7.1)

| ключ | смысл | дефолт |
|---|---|---|
| `public_base_url` | публичный базовый URL hub для абсолютных ссылок на медиа в манифесте (напр. `https://hub.example.com`); достижим плеером наружу | `""` |
| `plan_horizon_days` | сколько дней плана отдавать (включая сегодня) | `8` (сегодня + 7) |

Пусто `public_base_url` → в манифесте только относительный `path`; плеер
резолвит его от своей конфигурированной базы hub (7.4).

## 4. Формат бандла

`GET /api/players/{id}/plan?from=YYYY-MM-DD` (`from` опц., дефолт
`hubclock.Today()`; override — для превью/тестов).

```jsonc
{
  "playerId":   "p5",
  "revision":   "9f86d0818...",              // sha256 контента плана (см. §4.2)
  "generatedAt":"2026-07-07T18:34:56+05:00", // hubclock.Now(), информативно
  "serverTime": {                            // ровно как GET /api/time (7.1)
    "now": "2026-07-07T18:34:56+05:00", "utc": "2026-07-07T13:34:56Z",
    "unixMs": 1783440896000, "tz": "Asia/Almaty", "offsetSec": 0,
    "date": "2026-07-07"
  },
  "horizonDays": 8,
  "days": [
    {
      "date": "2026-07-07",
      "playlist": {
        "id": "hub-ad", "loop": true,
        "items": [
          { "assetSha": "ab12…", "durSec": 15, "fit": "cover",
            "creativeId": "cr1", "partnerId": "pepsi", "contractSlotId": "K-1" },
          { "assetSha": "cd34…", "overlaySha": "ef56…", "overlayTarget": "ad_overlay",
            "durSec": 10, "fit": "cover",
            "creativeId": "cr2", "partnerId": "fanta", "contractSlotId": "K-2" }
        ]
      }
    },
    { "date": "2026-07-08", "playlist": { "id": "hub-ad", "loop": true, "items": [] } }
    // … всего horizonDays дней, включая пустые
  ],
  "media": [
    { "sha256": "ab12…", "size": 5242880, "kind": "video", "name": "promo.mp4",
      "path": "lib/ab/12/promo.mp4",
      "url": "https://hub.example.com/media/lib/ab/12/promo.mp4",
      "durSec": 15, "width": 1920, "height": 1080 },
    { "sha256": "cd34…", "size": 3145728, "kind": "video", "name": "hero.mp4",
      "path": "lib/cd/34/hero.mp4", "url": "…", "durSec": 10, "width": 1920, "height": 1080 },
    { "sha256": "ef56…", "size": 1048576, "kind": "alpha_video", "name": "over.webm",
      "path": "lib/ef/56/over.webm", "url": "…", "durSec": 10, "width": 1920, "height": 1080 }
  ]
}
```

### 4.1 Правила сборки

1. **Дни.** Для `d` в `[from .. from+horizonDays-1]` вызвать
   `CompilePlaylist(playerID, d)`. Пустой день → `items: []` (день **присутствует**
   в бандле, чтобы плеер отличал «пусто по плану» от «дня нет»).
2. **Контент-адрес.** Каждый `CompiledItem.AssetID`/`Overlay` (hub-id) заменяется
   на `assetSha`/`overlaySha` через `assets.sha256`. Из слота, уходящего плееру,
   **убраны** hub-контекстные поля (`slotPos/campaignId/campaignName/partnerName`,
   [model.go:127](../hub/backend/internal/model/model.go#L127)); оставлены
   `durSec/fit/overlayTarget` и атрибуция `creativeId/partnerId/contractSlotId`
   (для proof-of-play, spec_5).
3. **Манифест.** Уникальные sha (основной + оверлей) по всем дням → одна запись:
   `sha256/size/kind/name/path` (+ `url`, если задан `public_base_url`) + метаданные
   (`durSec/width/height`). Манифест — **объединение медиа за весь горизонт** (вход
   ретеншна 7.5).
4. **Медиа-авторизация** не кладётся в манифест: плеер сам подставит свой токен к
   hub в `source.headers` pull-передачи (spec_3 §6.1). Харднинг файл-сервера — 7.9.

### 4.2 Revision (стабильный идентификатор плана)

`revision = sha256(canonicalJSON({ days, media, horizonDays }))` — **только
контент плана**, без `serverTime`/`generatedAt` (иначе менялся бы каждый запрос).

- Контент не изменился → `revision` тот же при каждом запросе (идемпотентность
  плеера, 7.4).
- Изменилась кампания/креатив/бронь на любой день горизонта, сдвинулось окно
  (ролловер) или сменилась TZ → `revision` меняется.
- Тот же `revision` hub кладёт в nudge (7.3), чтобы плеер решал, идти ли за
  бандлом.

## 5. API-контракт

| Метод | Путь | Назначение |
|---|---|---|
| GET | `/api/players/{id}/plan?from=` | недельный бандл плеера (§4) |

- Неизвестный плеер → `404`.
- `from` не-дата → `400`.
- Дефолт `from` = `hubclock.Today()`; `horizonDays` = настройка `plan_horizon_days`.
- **Авторизация:** сейчас (как прочие GET, spec_6 §requireToken) — открыт; в
  проде план плеера должен читаться только владельцем — **per-player аутентификация
  выносится в 7.9** (здесь помечено как долг, контракт тела не меняется).

## 6. Задачи (поэтапно)

### T7.2.1 — Режим плеера `push|pull`
- Миграция `0007_player_mode.sql`, поле `Player.Mode`, CRUD + поле в форме
  реестра админки (радио push/pull; для pull `baseUrl` необязателен).
- `distribute.SyncAll/SyncPlayers/SyncPlayer` пропускают `mode==pull`.
- **Готово:** плеер заводится как pull без baseUrl; push-раздача его не трогает;
  push-плеер работает как раньше.

### T7.2.2 — `store.CompileBundle`
- `CompileBundle(playerID, from string, days int) (model.PlanBundle, error)`:
  цикл `CompilePlaylist` по горизонту → замена hub-id на sha → дедуп-манифест
  (path + опц. абсолютный url из `public_base_url`) → стабильная `revision`
  (§4.2). Пустые дни включаются.
- **Готово:** юнит-тест: два дня с разными кампаниями, общий ассет
  дедуплицируется в манифесте; revision стабилен на одинаковом контенте, меняется
  при смене кампании/окна.

### T7.2.3 — Эндпоинт `GET /api/players/{id}/plan`
- Хендлер: `from` (дефолт `hubclock.Today()`), `horizonDays` из настроек,
  `serverTime` из `hubclock` (форма 7.1), сборка через `CompileBundle`. `404`
  неизвестный плеер, `400` кривой `from`.
- **Готово:** `curl .../plan` отдаёт бандл на 8 дней с манифестом по sha и
  serverTime; `from=` переключает окно.

### T7.2.4 — Настройки `public_base_url` / `plan_horizon_days`
- Ключи в `settings` (7.1) + поля в разделе «Настройки» админки; при заданном
  `public_base_url` — абсолютные `url` в манифесте.
- **Готово:** с заданным base_url в манифесте абсолютные достижимые URL; без него
  — относительные `path`; горизонт настраивается.

### T7.2.5 — Доки, Swagger, тесты
- OpenAPI hub (`/plan`, поле `mode`), строка в `docs/`.
- Тесты: форма бандла, дедуп медиа, стабильность/смена `revision`, исключение
  pull из push-раздачи.
- **Готово:** `go test ./...` (hub) зелёный, vet чист; Swagger описывает `/plan`.

## 7. Критерии приёмки

1. У плеера есть режим `push|pull`; pull-плееры исключены из push-раздачи и не
   требуют `baseUrl`; push-плееры работают как в spec_6.
2. `GET /api/players/{id}/plan` отдаёт недельный бандл `[сегодня..+7]`: плейлисты
   по дням (включая пустые) + дедуплицированный манифест медиа по sha256 +
   `serverTime` (7.1) + стабильная `revision`.
3. Слоты ссылаются на медиа **по sha256**; манифест = объединение медиа за
   горизонт с `sha/size/kind/path` (+ абсолютный `url` при `public_base_url`).
4. `revision` стабилен при неизменном контенте и меняется при изменении
   кампании/креатива/брони/окна — совпадает с тем, что уйдёт в nudge (7.3).
5. Атрибуция `creativeId/partnerId/contractSlotId` сохранена в слотах; hub-контекст
   (slotPos/campaign*) плееру не отправляется.
