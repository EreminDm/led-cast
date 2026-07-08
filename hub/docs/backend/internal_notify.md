# `ledcasthub/internal/notify`

Package notify — best-effort nudge-слой над Core NATS (spec_7.3). Hub на
изменение плана pull-плеера публикует крошечный «будильник» ledcast.pl.<id> =
{revision,reason,at}; плеер по нему идёт за бандлом по HTTP (spec_7.2/7.4).

Авторитетный канал — HTTP; NATS лишь снижает задержку. Потеря nudge (экран
оффлайн) не теряет план: плеер догонит поллингом. Поэтому Core NATS, без
JetStream, а пустой --nats-url даёт no-op Notifier (nudges выключены).

## Константы

Причины nudge — для наблюдаемости (spec_7.3 §3).

```go
const (
	ReasonCampaignChange = "campaign_change"
	ReasonRollover       = "rollover"
	ReasonSettings       = "settings"
	ReasonManual         = "manual"
)
```

subjectPrefix — пространство серии spec_7; плеер подписан на ledcast.pl.<id>.

```go
const subjectPrefix = "ledcast.pl."
```

## Переменные

subjectSafeRe — id, безопасный как уровень NATS-subject (без '.', '*', '>').

```go
var subjectSafeRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
```

## Типы

### `Config`

Config — параметры подключения публикатора hub к NATS (spec_7.3 §6).

```go
type Config struct {
	URL   string // напр. tls://nats.example.com:4222; пусто = no-op
	Creds string // путь к creds-файлу (nkey/JWT) публикатора
	Token string // альтернатива creds — токен (простой деплой)
}
```

### `Notifier`

Notifier публикует nudge затронутым pull-плеерам. Все методы best-effort и
неблокирующие: ошибка публикации логируется, но не прерывает операцию hub.

```go
type Notifier interface {
	// NudgePlayer шлёт nudge конкретному плееру с уже известной revision.
	NudgePlayer(playerID, revision, reason string)
	// NudgePlayers шлёт nudge каждому id (revision резолвится из плана, 7.2).
	// Не-pull плееры пропускаются реализацией.
	NudgePlayers(ids []string, reason string)
	// NudgeFleet шлёт nudge всем pull-плеерам (окно сдвинулось: ролловер/settings).
	NudgeFleet(reason string)
	// Close закрывает соединение (для nats — дренаж и disconnect).
	Close()
}
```

#### `New`

New подключается к NATS по cfg и возвращает Notifier. Пустой cfg.URL → Nop
(nudges выключены — брокер опционален для корректности). Соединение
авто-reconnect'ится средствами nats.go; публикация нефатальна.

```go
func New(cfg Config, src PlanSource, logger *slog.Logger) (Notifier, error)
```

#### `Nop`

Nop возвращает no-op Notifier.

```go
func Nop() Notifier
```

### `PlanSource`

PlanSource отдаёт revision текущего плана pull-плееров (обёртка над
CompileBundle, 7.2). Инъектируется в nats-Notifier, чтобы пакет notify не знал
про store/hubclock напрямую.

```go
type PlanSource interface {
	// PullPlayerRevision — revision плана pull-плеера; ok=false если плеер не
	// найден, не в pull-режиме или план не собрался.
	PullPlayerRevision(playerID string) (revision string, ok bool)
	// PullPlayerIDs — id всех pull-плееров реестра.
	PullPlayerIDs() []string
}
```

### `natsNotifier`

natsNotifier — реализация Notifier поверх Core NATS.

```go
type natsNotifier struct {
	nc     *nats.Conn
	src    PlanSource
	logger *slog.Logger
}
```

#### `Close`

```go
func (n *natsNotifier) Close()
```

#### `NudgeFleet`

```go
func (n *natsNotifier) NudgeFleet(reason string)
```

#### `NudgePlayer`

```go
func (n *natsNotifier) NudgePlayer(playerID, revision, reason string)
```

#### `NudgePlayers`

```go
func (n *natsNotifier) NudgePlayers(ids []string, reason string)
```

#### `publish`

publish отправляет один nudge; ошибки best-effort (лог, без прерывания).

```go
func (n *natsNotifier) publish(playerID, revision, reason string)
```

### `nop`

nop — Notifier-заглушка (пустой --nats-url): nudges выключены, поллинг живёт.

```go
type nop struct{}
```

#### `Close`

```go
func (nop) Close()
```

#### `NudgeFleet`

```go
func (nop) NudgeFleet(string)
```

#### `NudgePlayer`

```go
func (nop) NudgePlayer(string, string, string)
```

#### `NudgePlayers`

```go
func (nop) NudgePlayers([]string, string)
```

### `nudge`

nudge — payload сообщения ledcast.pl.<id> (spec_7.3 §3).

```go
type nudge struct {
	Revision string `json:"revision"`
	Reason   string `json:"reason"`
	At       string `json:"at"` // RFC3339 UTC — момент публикации
}
```

## Функции пакета

### `SubjectFor`

SubjectFor возвращает NATS-subject плана плеера.

```go
func SubjectFor(playerID string) string
```

### `ValidPlayerID`

ValidPlayerID сообщает, годится ли id как subject-уровень (обязательно для
pull: id уходит в ledcast.pl.<id>). Пустой id — невалиден.

```go
func ValidPlayerID(id string) bool
```

