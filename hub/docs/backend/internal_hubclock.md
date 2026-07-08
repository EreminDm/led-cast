# `ledcasthub/internal/hubclock`

Package hubclock — единый источник времени hub (spec_7.1 §4). Обёртка над
системными часами + настройками (TZ парка + ручной сдвиг). Все «сегодня»/датные
вычисления hub идут через Clock, а не через сырой time.Now() в TZ машины.

## Типы

### `Clock`

Clock — потокобезопасный источник времени hub с горячей перезагрузкой настроек.

```go
type Clock struct {
	mu     sync.RWMutex
	loc    *time.Location
	offset time.Duration
}
```

#### `New`

New создаёт часы по TZ (IANA) и сдвигу в секундах. Невалидная TZ → ошибка.

```go
func New(tz string, offsetSec int) (*Clock, error)
```

#### `Location`

Location — TZ парка.

```go
func (c *Clock) Location() *time.Location
```

#### `Now`

Now — текущее время hub: системное + сдвиг, в TZ парка.

```go
func (c *Clock) Now() time.Time
```

#### `OffsetSec`

OffsetSec — текущий сдвиг часов в секундах.

```go
func (c *Clock) OffsetSec() int
```

#### `Reload`

Reload переустанавливает TZ и сдвиг (после PUT /api/settings). Невалидная TZ →
ошибка, текущее состояние не меняется.

```go
func (c *Clock) Reload(tz string, offsetSec int) error
```

#### `Today`

Today — календарная дата hub (YYYY-MM-DD), по которой собирается дневной
плейлист и решается ротация на плеере (spec_7.6).

```go
func (c *Clock) Today() string
```

