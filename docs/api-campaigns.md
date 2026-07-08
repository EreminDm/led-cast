# ledcast hub — Campaigns / Planner API

Централизованное управление парком плееров: реестр экранов, кампании с
**позиционными слотами** и движком конфликтов, сборка дневного плейлиста и
раздача на плееры. Реализует [`specs/spec_6_campaigns.md`](../specs/spec_6_campaigns.md).

Hub — **отдельный сервис** (`hub/`, бинарь `bin/ledcast-hub`), поверх плееров.
Плеерами управляет только через их удалённые API (spec_2/3/4).

- **База:** `http://<hub-host>:9090`, префикс `/api`.
- **Интерактивно:** Swagger UI на `/api/docs/` (offline, встроен); спека —
  `/api/openapi.yaml`.
- **Аутентификация:** мутации — bearer-токен (`--api-token` / `LEDCAST_HUB_TOKEN`);
  чтения (GET) открыты. Токены **плееров** hub хранит в реестре и шлёт им сам.

---

## 1. Реестр плееров (§4.1)

| Метод | Путь | |
|---|---|---|
| GET | `/api/players` | список (со статусом online/offline) |
| POST | `/api/players` | создать/обновить `{id,name,city,baseUrl,apiToken,adZoneId,adSlots}` |
| GET | `/api/players/{id}` | один |
| PUT | `/api/players/{id}` | обновить |
| DELETE | `/api/players/{id}` | удалить |
| POST | `/api/players/{id}/ping` | пинг (обновить статус) |

`id` совпадает с `player.json.id` плеера (spec_5) — сквозная привязка аналитики.
`adSlots` по умолчанию **14**. `adZoneId` пусто → hub определит зону `kind==ad`
сам (spec_4 `GET /api/zones`).

## 2. Партнёры и медиатека

| Метод | Путь | |
|---|---|---|
| GET/POST | `/api/partners` | рекламодатели (ключ share of voice) |
| DELETE | `/api/partners/{id}` | |
| GET | `/api/assets` | медиатека креативов hub |
| POST | `/api/assets` | загрузка (multipart `file`,`kind`) — ffprobe+sha256+thumb |
| DELETE | `/api/assets/{id}` | |

Креатив хранится **как есть** — плеер нормализует его один раз при приёме (spec_3).

## 3. Кампании (§4.2) и гейт конфликтов (§5)

| Метод | Путь | |
|---|---|---|
| GET | `/api/campaigns` | список (с креативом, целями, именем партнёра) |
| POST | `/api/campaigns/validate` | **dry-run** гейта → поплеерный отчёт (для планнера) |
| POST | `/api/campaigns` | создать/обновить (с гейтом) |
| GET/PUT/DELETE | `/api/campaigns/{id}` | |

Кампания: `{name, partnerId, contractSlotId, startDate, endDate, slotsPerPlayer,
status, creative, targets}`. Даты — `YYYY-MM-DD` включительно. `creative.kind` ∈
`standard | alpha_overlay | alpha_fullscreen`. `targets[].slotPos`: **0 = авто**
(младшая свободная позиция), **>0 = явная** (премиум-место).

**Позиционная модель:** у плеера 14 слотов `#1..#14`. Две кампании конфликтуют,
если претендуют на **одну позицию** на **одном плеере** в **пересекающиеся даты**.
Авто-назначение раздаёт пересекающимся кампаниям **разные** позиции — они
сосуществуют; `409 SLOT_CONFLICT` возникает, когда плеер полон или явная позиция
занята.

Гейт применяется к статусам `scheduled/active` (draft не бронирует). Отказ:

```json
{ "error": "targeted players have no free ad slot ...", "code": "SLOT_CONFLICT",
  "ok": false, "players": [
    { "playerId": "p5", "ok": false, "assigned": [], "free": 12,
      "conflicts": [ { "partnerName": "Pepsi", "slotPos": 1, "dates": "2026-07-01..2026-07-31" } ] } ] }
```

Неизвестный целевой плеер → `422 UNKNOWN_PLAYER`.

## 4. Компиляция дневного плейлиста (§6)

`GET /api/players/{id}/playlist?date=YYYY-MM-DD` (по умолч. сегодня) — активные на
день кампании → порядок по позиции слота → элементы с атрибуцией. `date` вне
сроков → пусто. `kind` креатива маппится в overlay-поля слота (`ad_overlay` /
`fullscreen`).

## 5. Раздача на плееры (§8)

| Метод | Путь | |
|---|---|---|
| POST | `/api/players/{id}/sync?date=` | раздать на плеер |
| GET | `/api/players/{id}/sync` | состояние раздачи плеера |
| POST | `/api/sync?date=` | раздать весь парк |
| GET | `/api/sync` | дашборд состояний |

Раздача: доставка медиа (spec_3 push, с кэшем соответствия hub-id → player-id) →
`PUT /api/playlists/hub-ad` (spec_2) → активация ad-зоны (spec_4). Триггеры:
ручной sync, `--auto-sync` (пересборка затронутых плееров при изменении кампании),
`--daily-rollover HH:MM` (суточная пересборка парка).

> **Деплой-нюанс:** hub — клиент, инициирует соединения к плеерам в LAN (приватные
> IP). SSRF-защита плеера (spec_3) на push не влияет (она на pull-стороне). Токены
> плееров в реестре hub — беречь как секреты.

## 6. Пример

```bash
B=http://hub:9090
curl -s -X POST $B/api/players -d '{"id":"p5","name":"Экран №5","baseUrl":"http://10.0.0.5:8080","apiToken":"...","adSlots":14}' -H 'content-type: application/json'
curl -s -X POST $B/api/partners -d '{"id":"pepsi","name":"Pepsi"}' -H 'content-type: application/json'
AID=$(curl -s -X POST $B/api/assets -F file=@pepsi.mp4 | jq -r .id)
# проверить конфликты до создания
curl -s -X POST $B/api/campaigns/validate -H 'content-type: application/json' \
  -d "{\"name\":\"Pepsi\",\"startDate\":\"2026-07-01\",\"endDate\":\"2026-07-31\",\"targets\":[{\"playerId\":\"p5\"}]}"
# создать (авто-назначение позиции) и раскатать
curl -s -X POST $B/api/campaigns -H 'content-type: application/json' \
  -d "{\"name\":\"Pepsi\",\"partnerId\":\"pepsi\",\"startDate\":\"2026-07-01\",\"endDate\":\"2026-07-31\",\"status\":\"scheduled\",\"creative\":{\"kind\":\"standard\",\"assetId\":\"$AID\"},\"targets\":[{\"playerId\":\"p5\"}]}"
curl -s -X POST "$B/api/players/p5/sync?date=2026-07-15"
```
