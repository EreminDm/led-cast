# `ledcasthub/internal/plan`

Package plan — движок позиционных слотов и конфликтов кампаний (spec_6 §5,
ревизия 2: посуточные брони). Чистая логика: без БД и HTTP — вход (кандидат +
ёмкости + занятые (позиция, день)), выход — поплеерный отчёт с назначениями
по дням либо конфликтами.

## Константы

maxDays — предохранитель от абсурдных периодов.

```go
const maxDays = 366
```

## Типы

### `Booking`

Booking — занятая позиция на конкретный день (из scheduled/active кампаний).

```go
type Booking struct {
	CampaignID  string
	PartnerID   string
	PartnerName string
	PlayerID    string
	SlotPos     int
	Day         string // YYYY-MM-DD
}
```

### `Candidate`

Candidate — оцениваемая кампания. Семантика Targets (spec_6 §5.2):

	slotPos=0, date=""  — авто: на каждый день младшая свободная позиция;
	slotPos=N, date=""  — явная позиция на все дни периода;
	slotPos=N, date=D   — явная позиция на конкретный день.

День без явного выбора и без авто-цели — конфликт «no slot chosen»
(каждый день периода обязан иметь позицию на каждом целевом экране).

```go
type Candidate struct {
	CampaignID string // исключается из конфликтов (self, при редактировании)
	StartDate  string
	EndDate    string
	Targets    []model.CampaignTarget
}
```

### `Conflict`

Conflict — почему (позиция, день) недоступна.

```go
type Conflict struct {
	CampaignID  string `json:"campaignId,omitempty"`
	PartnerID   string `json:"partnerId,omitempty"`
	PartnerName string `json:"partnerName,omitempty"`
	SlotPos     int    `json:"slotPos,omitempty"`
	Date        string `json:"date,omitempty"`
	Reason      string `json:"reason,omitempty"` // occupied | out of range | no free slot | no slot chosen
}
```

#### `conflictFrom`

conflictFrom строит Conflict из занятой брони на конкретный день.

```go
func conflictFrom(b Booking, day string) Conflict
```

### `DaySlot`

DaySlot — назначение: позиция на день.

```go
type DaySlot struct {
	Date    string `json:"date"`
	SlotPos int    `json:"slotPos"`
}
```

### `PlayerPlan`

PlayerPlan — результат по одному экрану.

```go
type PlayerPlan struct {
	PlayerID  string     `json:"playerId"`
	OK        bool       `json:"ok"`
	Assigned  []DaySlot  `json:"assigned"` // назначения по дням (если ok)
	Free      int        `json:"free"`     // минимум свободных позиций среди дней периода
	Conflicts []Conflict `json:"conflicts"`
}
```

### `Report`

Report — итог по всем целевым экранам.

```go
type Report struct {
	OK      bool         `json:"ok"`
	Players []PlayerPlan `json:"players"`
}
```

#### `Evaluate`

Evaluate прогоняет кандидата против ёмкостей и занятых (позиция, день).
adSlots[player] — вместимость; отсутствие/0 → model.DefaultAdSlots.

```go
func Evaluate(cand Candidate, adSlots map[string]int, bookings []Booking) Report
```

## Функции пакета

### `DateRange`

DateRange перечисляет дни [start,end] включительно (максимум maxDays).
Невалидные даты или end<start → пусто.

```go
func DateRange(start, end string) []string
```

### `dedupPositions`

dedupPositions объединяет два среза позиций, устраняет дубли и возвращает отсортированный срез.

```go
func dedupPositions(a, b []int) []int
```

### `lowestFree`

lowestFree ищет первую позицию [1..capacity], не занятую в occ.

```go
func lowestFree(capacity int, occ map[int]Booking) int
```

### `parseDate`

parseDate парсит строку "YYYY-MM-DD" в time.Time.

```go
func parseDate(s string) (time.Time, error)
```

