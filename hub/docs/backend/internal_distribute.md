# `ledcasthub/internal/distribute`

Package distribute раскатывает собранный плейлист на плееры (spec_6 §8):
compile → доставка медиа (spec_3 push) → PUT playlist (spec_2) → activate
рекламной зоны (spec_4). Ведёт состояние раздачи по плееру.

## Типы

### `Distributor`

Distributor оркестрирует раздачу.

```go
type Distributor struct {
	store    *store.Store
	mediaDir string
	logger   *slog.Logger
}
```

#### `New`

```go
func New(st *store.Store, mediaDir string, logger *slog.Logger) *Distributor
```

#### `SyncAll`

SyncAll раскатывает всех плееров реестра на date.
Перед раздачей переводит истёкшие active-кампании в completed (spec_6 §4.2).

```go
func (d *Distributor) SyncAll(ctx context.Context, date string) []model.SyncState
```

#### `SyncPlayer`

SyncPlayer раскатывает плейлист плеера на date. Обновляет и возвращает sync_state.

```go
func (d *Distributor) SyncPlayer(ctx context.Context, playerID, date string) model.SyncState
```

#### `SyncPlayers`

SyncPlayers раскатывает подмножество плееров (триггер по изменению кампании).

```go
func (d *Distributor) SyncPlayers(ctx context.Context, playerIDs []string, date string)
```

