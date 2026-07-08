# ledcast hub — Pull-раздача: режим плеера + план-бандл

Экраны без белого IP забирают свой план **сами** (инициатива у плеера, он за NAT).
Реализует [`specs/spec_7_2_hub_plan_bundle.md`](../specs/spec_7_2_hub_plan_bundle.md)
(часть серии spec_7). NATS-nudge — отдельно (spec_7.3); здесь чистый HTTP.

- **База:** `http://<hub-host>:9090`, префикс `/api`.
- **Swagger:** `/api/docs/` (тег `players`).
- **Аутентификация:** `GET` открыты (per-player аутентификация плана — долг spec_7.9).

---

## Режим плеера: `push | pull`

В реестре у плеера появилось поле `mode` (миграция `0007_player_mode.sql`,
дефолт `push` — обратная совместимость):

- **`push`** — прежнее поведение (spec_6 §8): hub сам ходит на плеер по `baseUrl`
  (доставка медиа + PUT playlist + activate).
- **`pull`** — hub **не ходит** на плеер: тот сам забирает план (`GET /plan`) и
  медиа (через `/media/`, pull-передача spec_3). `baseUrl` необязателен.

Pull-плееры **исключены из push-раздачи**: `SyncAll`/`SyncPlayers` их пропускают,
прямой `POST /players/{id}/sync` возвращает `SyncState{status:"skipped"}` без
попытки достучаться до экрана за NAT.

## GET /api/players/{id}/plan

Недельный бандл `[from .. from+horizonDays-1]` одним запросом.

- `from` (опц.) — `YYYY-MM-DD`; по умолчанию дата hub (`hubclock.Today()`).
- `horizonDays` — настройка `plan_horizon_days` (дефолт 8 = сегодня + 7).
- Неизвестный плеер → `404`; невалидный `from` → `400`.

```jsonc
{
  "playerId":   "p5",
  "revision":   "9f86d0818…",              // sha256 контента плана (§4.2)
  "generatedAt":"2026-07-07T18:34:56+05:00",
  "serverTime": {                          // ровно как GET /api/time (spec_7.1)
    "now": "2026-07-07T18:34:56+05:00", "utc": "2026-07-07T13:34:56Z",
    "unixMs": 1783440896000, "tz": "Asia/Almaty", "offsetSec": 0, "date": "2026-07-07"
  },
  "horizonDays": 8,
  "days": [
    {
      "date": "2026-07-07",
      "playlist": {
        "id": "hub-ad", "loop": true,
        "items": [
          { "assetSha": "sha-a1", "durSec": 15, "fit": "cover",
            "creativeId": "cr1", "partnerId": "pepsi", "contractSlotId": "K-1" },
          { "assetSha": "sha-a2", "overlaySha": "sha-ov", "overlayTarget": "ad_overlay",
            "durSec": 10, "fit": "cover",
            "creativeId": "cr2", "partnerId": "fanta", "contractSlotId": "K-2" }
        ]
      }
    }
    // … всего horizonDays дней, включая пустые (items: [])
  ],
  "media": [
    { "sha256": "sha-a1", "size": 5242880, "kind": "video", "name": "promo.mp4",
      "path": "lib/a1.mp4", "url": "https://hub.example.com/media/lib/a1.mp4",
      "durSec": 15, "width": 1920, "height": 1080 }
  ]
}
```

### Правила

- **Контент-адрес.** Слоты ссылаются на медиа по `assetSha`/`overlaySha` (sha256),
  а не по hub-id — маппинг hub-id→player-id не нужен. Атрибуция
  `creativeId/partnerId/contractSlotId` сохранена (proof-of-play, spec_5);
  hub-контекст (`slotPos/campaign*`) плееру не отправляется.
- **Манифест `media`** — объединение уникальных медиа за весь горизонт (дедуп по
  sha, порядок по sha). `path` относительный; `url` абсолютный только при заданном
  `public_base_url` (иначе плеер резолвит `path` от своей базы hub).
- **`revision`** = `sha256(canonicalJSON({days, media, horizonDays}))` — без
  `serverTime`/`generatedAt`. Стабилен при неизменном контенте; меняется при смене
  кампании/креатива/брони/окна/TZ. Тот же идентификатор уйдёт в nudge (spec_7.3).

## Настройки (раздел «Настройки» админки)

| ключ | смысл | дефолт |
|---|---|---|
| `public_base_url` | публичный URL hub для абсолютных ссылок медиа | `""` |
| `plan_horizon_days` | дней плана (включая сегодня), 1..31 | `8` |
