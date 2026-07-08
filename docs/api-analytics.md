# ledcast — Analytics / Proof-of-Play API

Доказательство проигрывания и рекламная атрибуция: события показов, скриншоты
всего экрана, share of voice по партнёрам. Реализует
[`specs/spec_5_analytics.md`](../specs/spec_5_analytics.md).

- **База:** `http://<host>:8080`, префикс `/api`.
- **Интерактивно:** Swagger UI на `/api/docs/` (теги **analytics**, **partners**).
- **Аутентификация:** мутации — bearer-токен; **приём событий** от локального
  renderer'а (`/api/analytics/play*`) — без токена, но **только с loopback**.

---

## 1. Что фиксируется

На каждый показ элемента плейлиста создаётся `PlayEvent`:
- уникальный `id` + **монотонный `sequence`** в рамках плеера (по дыркам ловятся
  потерянные события);
- что играло: `assetId` (+ `overlayAssetId` для альфа-оверлея — **два ролика**);
- **рекламная привязка** (снапшот из слота): `creativeId`, **`partnerId`**,
  `contractSlotId` + `partnerName`;
- плеер: `playerId`/`playerName` (из конфига, см. §4 спеки);
- `startedAt`, фактическая `durationS`;
- до **3 скриншотов всего экрана**: `start` (+3c), `middle`, `end` (−3c).

Ретенция 30 дней (`--analytics-retention`); скриншоты — файлы в
`<media>/analytics/<eventId>/`, отдаются через `/media/`.

## 2. Идентичность плеера

`GET /api/player` → `{ "id", "name" }`. Задаётся `player.json` рядом с БД или
флагами `--player-id` / `--player-name` (env `LEDCAST_PLAYER_ID/NAME`); дефолт —
hostname.

## 3. Партнёры

| Метод | Путь | |
|---|---|---|
| GET | `/api/partners` | список |
| POST | `/api/partners` | создать/переименовать `{id, name}` |
| DELETE | `/api/partners/{id}` | удалить |

Привязка партнёра/креатива/контракта к **слотам плейлиста** — через сохранение
плейлиста (поля `partnerId`/`creativeId`/`contractSlotId` у `PlaylistItem`).

## 4. Приём событий (renderer → backend, loopback)

| Метод | Путь | |
|---|---|---|
| GET | `/api/analytics/config` | `{shotWidth, sampleEveryN}` для renderer'а |
| POST | `/api/analytics/play` | регистрация показа → `{eventId, sequence}` |
| POST | `/api/analytics/play/{id}/shot` | скриншот фазы (multipart: `phase` + `image`) |
| POST | `/api/analytics/play/{id}/end` | конец показа `{endedAt, durationS}` |

> Эти эндпоинты вызывает сам плеер (renderer на том же хосте). Снаружи без токена —
> `401`. Подделать loopback заголовком `X-Forwarded-For` нельзя: используется
> реальный TCP-адрес пира (захват до RealIP).

## 5. Чтение (admin)

| Метод | Путь | Назначение |
|---|---|---|
| GET | `/api/analytics/plays` | история показов (со скриншотами) |
| GET | `/api/analytics/counts` | сколько раз проигран ролик/слот |
| GET | `/api/analytics/screentime` | **экранное время + share of voice по партнёрам** |

Фильтры `/plays`: `from`, `to`, `name` (подстрока имени ролика), `partner`,
`player`, `playlist`, `zone`, `limit`, `offset`.

`/screentime` → по партнёрам: `plays`, `screenTimeS` (сумма фактических
длительностей), `sharePct` (доля экранного времени).

## 6. Примеры

```bash
B=http://host:8080
# что и сколько крутилось
curl -s "$B/api/analytics/counts"
# экранное время / share of voice
curl -s "$B/api/analytics/screentime"
# история по партнёру Pepsi за период
curl -s "$B/api/analytics/plays?partner=pepsi&from=2026-06-01T00:00:00Z"
```

## 7. Объём и крутилки

3 кадра на показ при плотном лупе — десятки ГБ/мес. Флаги backend:
`--analytics-shot-width` (640 px), `--analytics-retention` (720h),
`--analytics-sample-every-n` (скриншоты для каждого N-го показа; событие пишется
всегда).
