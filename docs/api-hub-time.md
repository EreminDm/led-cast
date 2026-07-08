# ledcast hub — Server time & settings API

Hub — **источник истины по времени** для парка: плеер сравнивает время не с
локальным, а с временем hub. Реализует [`specs/spec_7_1_hub_server_time.md`](../specs/spec_7_1_hub_server_time.md)
(часть серии spec_7 — pull-раздача через брокер).

- **База:** `http://<hub-host>:9090`, префикс `/api`.
- **Swagger:** `/api/docs/` (тег `settings`).
- **Аутентификация:** `GET` открыты; `PUT /api/settings` — bearer-токен hub
  (`--api-token` / `LEDCAST_HUB_TOKEN`).

Все внутренние «сегодня» hub (суточный ролловер, компиляция дневного плейлиста,
датные статусы кампаний) считаются через единый `hubclock` в TZ парка с учётом
ручной коррекции — а не в TZ машины.

---

## GET /api/time

Текущее время hub. Открыт, `Cache-Control: no-store`. Плеер держит по нему
`offset = serverTime − localClock`.

```json
{
  "now":       "2026-07-07T18:34:56+05:00",
  "utc":       "2026-07-07T13:34:56Z",
  "unixMs":    1783440896000,
  "tz":        "Asia/Almaty",
  "offsetSec": 0,
  "date":      "2026-07-07"
}
```

`date` — календарная дата hub, по которой собирается дневной плейлист и решается
ротация на плеере (spec_7.6).

## GET /api/settings

```json
{ "tz": "Asia/Almaty", "clockOffsetSec": 0, "publicBaseUrl": "", "planHorizonDays": 8 }
```

`publicBaseUrl` и `planHorizonDays` — параметры pull-раздачи (см.
[`api-hub-plan.md`](api-hub-plan.md), spec_7.2).

## PUT /api/settings

Частичное обновление (отсутствующее поле сохраняет текущее значение). Применяется
к живым часам hub сразу (`hubclock.Reload`). Требует токен.

```jsonc
{
  "tz": "Europe/Amsterdam",              // опц.; валидируется time.LoadLocation
  "clockOffsetSec": -120,                // опц.; знаковый сдвиг системных часов hub
  "publicBaseUrl": "https://hub.example",// опц.; хвостовой "/" обрезается
  "planHorizonDays": 8                   // опц.; 1..31, вне диапазона — нормализуется
}
```

- Невалидная TZ → `422 { "code": "BAD_TIMEZONE", "error": "...", "tz": "..." }`;
  ничего не записывается.
- `clockOffsetSec` — инструмент теста/коррекции (не замена NTP). Хранится как
  offset (не абсолютное время — чтобы часы не «замерзали»); в админке доступен
  и «пин на HH:MM», который пересчитывается в offset.
