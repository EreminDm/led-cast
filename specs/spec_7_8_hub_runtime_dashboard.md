# Спека 7.8 — Hub: приём репортов + дашборд рантайма

> Часть серии **spec_7 — pull-раздача через брокер** (экраны без белого IP).
> Приёмная сторона к **7.7**: hub принимает снапшот-репорты плееров, хранит
> последний по каждому, подсвечивает в админке, **что играет** на каждом экране, и
> считает онлайн pull-плееров по свежести репорта (пинг для них недоступен).
>
> **Статус: реализовано** (T7.8.1–T7.8.5 ✅). Миграция `0008_player_runtime.sql`
> + `model.PlayerRuntime` + store (`UpsertRuntime/GetRuntime/ListRuntime`,
> `CampaignIDsForPlayerDate`); `POST /api/players/{id}/report` (404/`409 NOT_PULL`,
> upsert, online+lastSeen, кампании дня `scheduled→active` при подтверждённой
> ревизии); онлайн-по-свежести (`--pull-offline-after`, sweep в `pingLoop`) +
> `GET /api/runtime` и `/players/{id}/runtime` (производные online/ageSec/media%).
> Дашборд «Раздача»: колонка режима, для pull — онлайн/играемый день·плейлист·слоты/
> медиа-бар %/ревизия/возраст; push — прежний sync-вид. OpenAPI (`PlayerReport`/
> `RuntimeView`, `/report`+`/runtime`), доки [`docs/api-hub-runtime.md`](../docs/api-hub-runtime.md).
> Проверено: `go test ./...` (hub) зелёный, vet чист; unit (приём/404/409, upsert,
> свежесть→offline на чтении, кампании active по репорту) и **полный e2e** (pull-плеер
> репортит в реальный hub: `/api/runtime` показал playing active + media 1/1 +
> online, кампания перешла в **active**) + headless-скрин дашборда (pull-рантайм и
> push-строка рядом).

## 1. Цель

Постановка: «в хабе подсвечивается, какой плейлист проигрывается на каждом
плеере». Для парка pull-экранов hub не может пинговать — статус и «что играет»
приходят репортами (7.7), а hub их агрегирует:

- эндпоинт `POST /api/players/{id}/report` кладёт снапшот в `player_runtime`;
- **онлайн/оффлайн pull-плеера** выводится из свежести репорта (не из пинга);
- **дашборд** по каждому экрану: режим (push/pull), онлайн, играемый день/плейлист,
  готовность медиа `%`, применённая ревизия, возраст репорта;
- **статус кампаний** для pull: `scheduled → active`, когда плеер **сообщил**, что
  играет день с их слотами (паритет с push, где active ставит факт активации на
  экране — [distribute.go MarkCampaignsActive](../hub/backend/internal/distribute/distribute.go)).

## 2. Контекст и связь со спеками

- **7.7** — контракт тела репорта (ack/playing/media/health).
- **spec_6 §8/§9** — существующий дашборд «Раздача» (sync-state) для push; здесь
  добавляется рантайм pull; push-плееры сохраняют прежний вид.
- **7.2** — `mode` (push/pull) в реестре; репорты принимаются от pull-плееров.
- Онлайн push-плееров по-прежнему из `pingLoop`; онлайн pull — из свежести
  репорта (эта спека).

## 3. Модель данных (hub)

Миграция `0008_player_runtime.sql` — последний снапшот по плееру (upsert по
`player_id`):

```sql
CREATE TABLE player_runtime (
  player_id          TEXT PRIMARY KEY REFERENCES players(id) ON DELETE CASCADE,
  applied_revision   TEXT,
  playing_date       TEXT,     -- YYYY-MM-DD, текущий день ротации плеера
  playing_playlist   TEXT,     -- "hub-ad"
  playing_items      INTEGER,
  playing_active     INTEGER,  -- 0/1: ad-зона реально играет
  current_creative_id TEXT,
  media_ready        INTEGER,
  media_total        INTEGER,
  disk_free_bytes    INTEGER,
  transfers_active   INTEGER,
  agent_version      TEXT,
  hub_now            TEXT,
  reported_at        TEXT NOT NULL   -- когда hub принял репорт (UTC)
);
```

`model.PlayerRuntime` + репозиторий: `UpsertRuntime`, `GetRuntime(id)`,
`ListRuntime()`.

## 4. Приём репорта

`POST /api/players/{id}/report` (тело — 7.7 §3):

1. Плеер неизвестен → `404`; `mode != pull` → `409 NOT_PULL` (репорты только от
   pull-плееров).
2. `UpsertRuntime` со снапшотом, `reported_at = hubclock.Now().UTC()`.
3. `SetPlayerStatus(id, online, lastSeen=reported_at)` — pull-плеер онлайн.
4. Если `playing.active` и `applied_revision` совпадает с текущей ревизией плана
   плеера (7.2) → пометить кампании этого экрана на `playing.date` как `active`
   (собрать campaignIDs по `(player, playing.date)`, `MarkCampaignsActive`).
5. Ответ `200`.

Идемпотентно: повторный/устаревший репорт просто перезаписывает снапшот
(источник истины — последний).

## 5. Онлайн/оффлайн pull-плеера

- **Свежесть:** pull-плеер `online`, если `now − reported_at ≤
  --pull-offline-after` (дефолт `90s` ≈ 3× периода heartbeat 7.7).
- **Sweep:** фоновый цикл (переиспользует каденс `pingLoop`) помечает pull-плееров
  `offline`, у кого репорт устарел; для push-плееров логика пинга не меняется
  ([pingLoop](../hub/backend/cmd/ledcast-hub/main.go#L136) уже пропускает пустой
  baseURL).
- Дашборд может дополнительно считать свежесть на чтении (чтобы не ждать sweep).

## 6. API чтения

| Метод | Путь | Назначение |
|---|---|---|
| POST | `/api/players/{id}/report` | приём снапшота (§4) |
| GET | `/api/runtime` | рантайм по всему парку (для дашборда) |
| GET | `/api/players/{id}/runtime` | рантайм одного плеера |

`GET /api/runtime` возвращает по каждому плееру: `mode`, производный `online`,
`playing` (день/плейлист/items/active), `media` (ready/total + `%`),
`appliedRevision`, `reportedAt`/возраст, `health`.

## 7. Админка

Дашборд парка (расширение вкладки «Раздача», spec_6 §9):

- **колонка режима** push/pull;
- для **pull**: онлайн-индикатор (по свежести), **играемый день + плейлист +
  число слотов**, бейдж медиа `ready/total` (`%`, красный при неполном),
  короткая `appliedRevision`, возраст последнего репорта;
- для **push**: прежний sync-state (synced/failed/устарел) + «раздать»;
- визуально видно, «что играет на каждом плеере прямо сейчас» (постановка).

## 8. Задачи (поэтапно)

### T7.8.1 — `player_runtime` + репозиторий
- Миграция `0008_player_runtime.sql`, `model.PlayerRuntime`, `UpsertRuntime/
  GetRuntime/ListRuntime`.
- **Готово:** снапшот пишется/читается; upsert по `player_id`.

### T7.8.2 — Приём `POST /api/players/{id}/report`
- Валидация (`404`/`409 NOT_PULL`), upsert, `online`+`lastSeen`, пометка кампаний
  active по `playing.date` (§4).
- **Готово:** репорт плеера сохраняется; экран становится online; кампании его дня
  переходят в active при `playing.active`.

### T7.8.3 — Онлайн по свежести + чтение
- `--pull-offline-after`; sweep оффлайна для pull; `GET /api/runtime` и
  `/api/players/{id}/runtime`.
- **Готово:** молчащий pull-плеер через таймаут становится offline; свежий —
  online; runtime отдаётся парком.

### T7.8.4 — Дашборд
- Вкладка «Раздача»: колонка режима, для pull — играемый день/плейлист/медиа
  `%`/онлайн/ревизия/возраст; для push — прежний вид.
- **Готово:** headless-скрин: видно, что играет на каждом pull-плеере, медиа-
  прогресс и онлайн; push-плееры не изменились.

### T7.8.5 — Доки, Swagger, тесты
- OpenAPI (`/report`, `/runtime`), строка в `docs/`; тесты: приём/ошибки, upsert,
  свежесть→offline, кампании active по репорту.
- **Готово:** `go test ./...` (hub) зелёный; Swagger описывает эндпоинты.

## 9. Критерии приёмки

1. Hub принимает репорты плееров и хранит последний по каждому; в админке по
   каждому экрану видно режим, онлайн, **играемый день/плейлист**, готовность
   медиа `%` и применённую ревизию.
2. Онлайн pull-плеера выводится из свежести репорта (без пинга); молчание дольше
   `--pull-offline-after` → offline.
3. «Что играет на каждом плеере сейчас» подсвечивается в реальном времени
   (постановка).
4. Кампании pull-экрана переходят `scheduled → active`, когда плеер сообщил, что
   играет их день (паритет с push).
5. Push-плееры сохраняют прежний sync-дашборд; pull используют рантайм-репорты.
