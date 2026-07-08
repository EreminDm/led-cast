# ledcast player — репортинг в hub (ack / heartbeat / телеметрия)

Плеер за NAT недоступен для пинга, поэтому **сам** исходящим HTTP шлёт снапшот
состояния в hub: ack применённой ревизии, heartbeat («жив») и что играет.
Реализует [`specs/spec_7_7_player_reporting.md`](../specs/spec_7_7_player_reporting.md).
Приёмная сторона (дашборд) — hub, [spec_7.8].

> Best-effort: недоступность hub логируется и **не** мешает проигрыванию/синку;
> ретрай на следующем тике. Один идемпотентный снапшот (hub хранит последний).

## Контракт

`POST {hub}/api/players/{id}/report` (bearer `--hub-token`).

```jsonc
{
  "playerId": "p5",
  "at": "2026-07-07T17:04:25Z",           // UTC плеера
  "hubNow": "2026-07-07T22:04:24+05:00",  // оценка времени hub (7.4 offset)
  "agent":  { "version": "dev", "mode": "pull" },
  "plan":   { "appliedRevision": "0e3a52…", "fetchedAt": "…", "horizonDays": 8 },
  "playing":{ "date": "2026-07-07", "playlistId": "hub-ad", "items": 1, "active": true },
  "media":  { "ready": 1, "total": 1 },
  "health": { "online": true, "diskFreeBytes": 76172263424, "transfersActive": 0 }
}
```

Поля берутся из состояния агента (7.4: `appliedRevision`, `hubNow`), media-sync
(7.5: `ready/total`), day-scheduler (7.6: `playing`) и health (диск медиатеки +
активные передачи spec_3).

## Триггеры

| триггер | смысл |
|---|---|
| применён план (`OnPlan`, 7.4) | ack — «принял ревизию R» |
| ротация дня (`OnChange`, 7.6) | сменился активный день/плейлист |
| готовность медиа (`OnReady`, 7.5) | `ready/total` изменилось (докачка) |
| heartbeat `--hub-report-every` (30s) | периодический «жив» + свежий снапшот |

Пачка триггеров в коротком окне коалесится в один POST (анти-спам).

## Конфигурация

Переиспользует `--hub-url`/`--hub-token` (7.4). Добавляет `--hub-report-every`
(дефолт `30s`). Per-player аутентификация репорта — spec_7.9.
