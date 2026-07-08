# ledcast hub — приём репортов + рантайм-дашборд

Приёмная сторона к [spec_7.7]: hub принимает снапшот-репорты pull-плееров, хранит
последний по каждому и подсвечивает в админке, **что играет** на каждом экране.
Реализует [`specs/spec_7_8_hub_runtime_dashboard.md`](../specs/spec_7_8_hub_runtime_dashboard.md).

- **Swagger:** `/api/docs/` (тег `players`/`sync`).
- Онлайн pull-плеера — по **свежести репорта** (пинг для них недоступен, они за NAT).

## POST /api/players/{id}/report

Приём снапшота (контракт тела — spec_7.7 §3). Токен hub (per-player auth — 7.9).

- Плеер неизвестен → `404`; `mode != pull` → `409 NOT_PULL`.
- `UpsertRuntime` снапшота (`reported_at = hubclock.Now().UTC()`), плеер → `online`.
- Если `playing.active` и `appliedRevision` == текущей ревизии плана плеера (7.2) —
  кампании этого экрана на `playing.date` переходят `scheduled → active` (паритет
  с push, где active ставит факт активации на экране).
- Идемпотентно: hub хранит **последний** снапшот.

## GET /api/runtime · GET /api/players/{id}/runtime

Рантайм по парку / одному плееру для дашборда. Каждый элемент — снапшот
(`playing`/`media`/`health`/`appliedRevision`) + производные:

- `online` — `now − reportedAt ≤ --pull-offline-after` (дефолт `90s` ≈ 3× heartbeat);
- `ageSec` — возраст последнего репорта;
- `mediaPercent` — `ready/total`, %.

## Онлайн/оффлайн

- Свежий репорт ставит плеер `online` (+ `lastSeen`).
- Фоновый sweep (каденс `pingLoop`) помечает pull-плеера `offline`, если репорт
  старше `--pull-offline-after`; push-плееры по-прежнему пингуются по `baseUrl`.
- Дашборд считает `online` ещё и на чтении — чтобы не ждать sweep.

## Админка

Вкладка «Раздача»: колонка режима push/pull. Для **pull** — онлайн, играемый день ·
плейлист · слоты (зелёная точка = реально играет), бейдж/бар медиа `ready/total`
(`%`, янтарный при неполном), короткая `appliedRevision`, возраст репорта. Для
**push** — прежний sync-state + «Раздать».
