# `ledcasthub/cmd/ledcast-hub`

Команда ledcast-hub — control-plane над парком плееров (spec_6).
Один бинарь: REST API (реестр, кампании, компиляция, раздача) + admin-SPA.

## Переменные

version проставляется через -ldflags при сборке; по умолчанию dev.

```go
var version = "dev"
```

## Функции пакета

### `dailyRolloverLoop`

dailyRolloverLoop раз в сутки в HH:MM (по времени hub, spec_7.1) пересобирает и
раздаёт весь push-парк на новый день (spec_6 §8) и шлёт nudge pull-парку —
окно [сегодня..+7] сдвинулось (spec_7.3 §5).

```go
func dailyRolloverLoop(ctx context.Context, dist *distribute.Distributor, notifier notify.Notifier, clock *hubclock.Clock, hhmm string)
```

### `main`

main инициализирует зависимости (БД, медиатека, distributor, HTTP-сервер),
запускает фоновые горутины (пинг, суточный ролловер) и ждёт SIGINT/SIGTERM.

```go
func main()
```

### `pingLoop`

pingLoop раз в интервал обновляет статус online/offline всех плееров реестра.
push-плееры пингуются по baseURL; pull-плееры (spec_7.8) — по свежести
последнего репорта (пинг для них недоступен): молчание дольше offlineAfter →
offline.

```go
func pingLoop(ctx context.Context, db *store.Store, every, offlineAfter time.Duration)
```

