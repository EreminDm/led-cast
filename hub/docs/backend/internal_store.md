# `ledcasthub/internal/store`

Package store — SQLite-хранилище hub (spec_6 §4): миграции и репозитории.
Чистый Go (modernc.org/sqlite, без cgo). Зеркалит подход плеерного store.

## Переменные

ErrBadTimezone — TZ не парсится time.LoadLocation (→ 422 BAD_TIMEZONE в API).

```go
var ErrBadTimezone = errors.New("bad timezone")
```

```go
var migrationsFS embed.FS
```

## Типы

### `Store`

Store оборачивает соединение с SQLite hub.

```go
type Store struct {
	db *sql.DB
}
```

#### `Open`

Open открывает БД по пути и применяет миграции.

```go
func Open(path string) (*Store, error)
```

#### `AssetInUse`

AssetInUse — id scheduled/active кампаний, чей креатив ссылается на ролик
(базовым или оверлеем) — гейт удаления ролика (spec_6 §4.5).

```go
func (s *Store) AssetInUse(id string) ([]string, error)
```

#### `BookingsForPlayers`

BookingsForPlayers возвращает посуточные брони (позиция, день) на указанных
плеерах из scheduled/active кампаний (кроме excludeCampaignID) в периоде
[start,end] — вход движка конфликтов (spec_6 §5) и матрицы занятости.

```go
func (s *Store) BookingsForPlayers(playerIDs []string, excludeCampaignID, start, end string) ([]plan.Booking, error)
```

#### `CampaignIDsForPlayerDate`

CampaignIDsForPlayerDate — id кампаний, таргетящих плеер на дату (для перехода
scheduled→active по репорту, spec_7.8 §4).

```go
func (s *Store) CampaignIDsForPlayerDate(playerID, date string) ([]string, error)
```

#### `Close`

Close закрывает соединение.

```go
func (s *Store) Close() error
```

#### `CompileBundle`

CompileBundle собирает план плеера на горизонт `[from .. from+horizonDays-1]`
(spec_7.2 §4). Для каждого дня переиспользует CompilePlaylist, заменяет hub-id
ассетов на контент-адрес (sha256), собирает дедуплицированный манифест медиа и
считает стабильную revision (§4.2). Пустые дни включаются (items: []).

serverTime/generatedAt заполняет вызывающий (у него hubclock) — в revision они
не входят. publicBaseURL пуст → в манифесте только относительный path.

```go
func (s *Store) CompileBundle(playerID, from string, horizonDays int, publicBaseURL string) (model.PlanBundle, error)
```

#### `CompilePlaylist`

CompilePlaylist собирает рекламный плейлист плеера на день (spec_6 §6):
активные на date кампании (scheduled/active, start≤date≤end) → сортировка по
позиции слота → CompiledItem с атрибуцией. Кампании без креатива/ассета
пропускаются. date — "YYYY-MM-DD" (ISO-строки сравниваются лексикографически).

```go
func (s *Store) CompilePlaylist(playerID, date string) (model.CompiledPlaylist, error)
```

#### `DeleteAsset`

DeleteAsset удаляет ассет из БД; sql.ErrNoRows если нет.
Удаление файла с диска — на стороне вызывающего (Library.Remove).

```go
func (s *Store) DeleteAsset(id string) error
```

#### `DeleteCampaign`

DeleteCampaign удаляет кампанию (каскад на цели и креатив через ON DELETE CASCADE).
sql.ErrNoRows если кампания не найдена.

```go
func (s *Store) DeleteCampaign(id string) error
```

#### `DeletePartner`

DeletePartner удаляет партнёра; sql.ErrNoRows если нет.

```go
func (s *Store) DeletePartner(id string) error
```

#### `DeletePlayer`

DeletePlayer удаляет плеер; sql.ErrNoRows если нет.

```go
func (s *Store) DeletePlayer(id string) error
```

#### `GetAsset`

GetAsset читает один ассет по id; sql.ErrNoRows если нет.

```go
func (s *Store) GetAsset(id string) (model.Asset, error)
```

#### `GetCampaign`

GetCampaign читает одну кампанию целиком; sql.ErrNoRows если нет.

```go
func (s *Store) GetCampaign(id string) (model.Campaign, error)
```

#### `GetPartner`

GetPartner — партнёр по id; sql.ErrNoRows если нет.

```go
func (s *Store) GetPartner(id string) (model.Partner, error)
```

#### `GetPlayer`

GetPlayer читает один плеер; sql.ErrNoRows если нет.

```go
func (s *Store) GetPlayer(id string) (model.Player, error)
```

#### `GetRuntime`

GetRuntime читает снапшот плеера; ok=false, если репортов ещё не было.

```go
func (s *Store) GetRuntime(playerID string) (model.PlayerRuntime, bool, error)
```

#### `GetSettings`

GetSettings читает настройки hub (spec_7.1 §3, spec_7.2 §3.2). Отсутствующие
ключи → дефолты (позволяет дописывать ключи без миграций).

```go
func (s *Store) GetSettings() (model.Settings, error)
```

#### `GetSyncState`

GetSyncState читает последнее состояние раздачи плеера; sql.ErrNoRows если нет.

```go
func (s *Store) GetSyncState(playerID string) (model.SyncState, error)
```

#### `ListAssets`

ListAssets — медиатека; partnerID != "" → только ролики этого партнёра (§7).

```go
func (s *Store) ListAssets(partnerID string) ([]model.Asset, error)
```

#### `ListCampaigns`

ListCampaigns возвращает кампании с креативом, целями и именем партнёра.

```go
func (s *Store) ListCampaigns() ([]model.Campaign, error)
```

#### `ListPartners`

ListPartners возвращает всех партнёров, отсортированных по имени.

```go
func (s *Store) ListPartners() ([]model.Partner, error)
```

#### `ListPlayers`

ListPlayers возвращает все плееры, отсортированные по имени.

```go
func (s *Store) ListPlayers() ([]model.Player, error)
```

#### `ListRuntime`

ListRuntime возвращает снапшоты по всему парку.

```go
func (s *Store) ListRuntime() ([]model.PlayerRuntime, error)
```

#### `ListSyncStates`

ListSyncStates возвращает состояния раздачи по всем плеерам.

```go
func (s *Store) ListSyncStates() ([]model.SyncState, error)
```

#### `MarkCampaignsActive`

MarkCampaignsActive переводит scheduled → active (spec_6 §4.2): кампания
становится активной, когда её расписание реально доставлено на экран.

```go
func (s *Store) MarkCampaignsActive(ids []string) error
```

#### `MarkCampaignsCompleted`

MarkCampaignsCompleted переводит scheduled/active → completed для кампаний,
чья endDate строго раньше today (spec_6 §4.2). Вызывается суточным ролловером.
scheduled захватываем тоже: кампания не была доставлена до истечения периода —
она уже не может выйти в эфир, смысла оставаться scheduled нет.

```go
func (s *Store) MarkCampaignsCompleted(today string) error
```

#### `PartnerInUse`

PartnerInUse — сколько роликов и кампаний держат партнёра (гейт удаления,
spec_6 §4.5: молчаливого каскада нет).

```go
func (s *Store) PartnerInUse(id string) (assets, campaigns int, err error)
```

#### `PlayerAssetID`

PlayerAssetID возвращает asset_id на плеере для hub-ассета (если уже пушили).

```go
func (s *Store) PlayerAssetID(playerID, hubAssetID string) (string, bool, error)
```

#### `PlayerIDByToken`

PlayerIDByToken возвращает id плеера с данным pull-токеном (ok=false, если
токен пуст или не совпал ни с кем). Для авторизации файл-сервера /media
(spec_7.9 §3.3): «свой среди парка».

```go
func (s *Store) PlayerIDByToken(token string) (string, bool)
```

#### `SaveAsset`

SaveAsset создаёт/обновляет ассет в БД (upsert по id). Файл на диске управляется Library.

```go
func (s *Store) SaveAsset(a model.Asset) error
```

#### `SaveCampaign`

SaveCampaign создаёт/обновляет кампанию с креативом и целями (в транзакции).
Гейт конфликтов (spec_6 §5) применяется на уровне API до вызова.

```go
func (s *Store) SaveCampaign(c model.Campaign) error
```

#### `SavePartner`

SavePartner создаёт/обновляет партнёра (upsert по id).

```go
func (s *Store) SavePartner(p model.Partner) error
```

#### `SavePlayer`

SavePlayer создаёт/обновляет плеер (upsert по id). created_at сохраняется.

```go
func (s *Store) SavePlayer(p model.Player) error
```

#### `SavePlayerAsset`

SavePlayerAsset запоминает соответствие после успешного push+ingest.

```go
func (s *Store) SavePlayerAsset(playerID, hubAssetID, playerAssetID, sha string) error
```

#### `SetCampaignStatus`

SetCampaignStatus меняет статус (напр. отмена освобождает брони в компиляции).

```go
func (s *Store) SetCampaignStatus(id, status string) error
```

#### `SetPlayerStatus`

SetPlayerStatus обновляет статус пинга и время последнего контакта.

```go
func (s *Store) SetPlayerStatus(id, status string, seen *time.Time) error
```

#### `SetPullToken`

SetPullToken перезаписывает pull-токен плеера (ротация, spec_7.9 §3.1). Старый
токен немедленно инвалидируется — плеер надо переконфигурировать.

```go
func (s *Store) SetPullToken(id, token string) error
```

#### `SetSettings`

SetSettings валидирует и сохраняет настройки (upsert по ключам). TZ проверяется
через time.LoadLocation до записи; невалидная → ErrBadTimezone (ничего не пишем).
Горизонт плана и публичный URL нормализуются (§3.2).

```go
func (s *Store) SetSettings(cfg model.Settings) error
```

#### `SetSyncState`

SetSyncState создаёт/обновляет запись состояния раздачи (upsert по player_id).

```go
func (s *Store) SetSyncState(st model.SyncState) error
```

#### `UpsertRuntime`

UpsertRuntime сохраняет последний снапшот-репорт плеера (spec_7.8, upsert по
player_id). reported_at — момент приёма hub'ом.

```go
func (s *Store) UpsertRuntime(rt model.PlayerRuntime) error
```

#### `creativeFor`

creativeFor читает единственный креатив кампании; nil если нет.

```go
func (s *Store) creativeFor(campaignID string) (*model.Creative, error)
```

#### `migrate`

migrate выполняет pending SQL-миграции из embed.FS (migrations/*.sql)
в алфавитном порядке; применённые миграции записываются в schema_migrations.

```go
func (s *Store) migrate() error
```

#### `partnerName`

partnerName возвращает имя партнёра по id; "" если не найден.

```go
func (s *Store) partnerName(id string) string
```

#### `targetsFor`

targetsFor читает посуточные брони кампании, упорядоченные по плееру/дате/позиции.

```go
func (s *Store) targetsFor(campaignID string) ([]model.CampaignTarget, error)
```

### `scanner`

scanner — общий интерфейс *sql.Row и *sql.Rows.

```go
type scanner interface{ Scan(...any) error }
```

## Функции пакета

### `boolToInt`

```go
func boolToInt(b bool) int
```

### `fmtTimePtr`

fmtTimePtr форматирует *time.Time в строку RFC3339; nil/zero → "".

```go
func fmtTimePtr(t *time.Time) string
```

### `overlayFor`

overlayFor маппит тип креатива в overlay-поля слота (spec_6 §4.3).

```go
func overlayFor(kind model.CreativeKind, overlayAsset string) (overlay, target string)
```

### `parseTimePtr`

parseTimePtr парсит строку RFC3339 в *time.Time; пустая или невалидная строка → nil.

```go
func parseTimePtr(s string) *time.Time
```

### `planRevision`

planRevision — sha256 канонического JSON контента плана (spec_7.2 §4.2): только
days/media/horizonDays, без serverTime/generatedAt (иначе менялся бы каждый
запрос). Тот же идентификатор уходит в nudge (7.3).

```go
func planRevision(b model.PlanBundle) (string, error)
```

### `scanAsset`

scanAsset считывает одну строку ассета из *sql.Row или *sql.Rows.

```go
func scanAsset(sc scanner) (model.Asset, error)
```

### `scanCampaign`

scanCampaign считывает одну строку кампании из *sql.Row или *sql.Rows.

```go
func scanCampaign(sc scanner) (model.Campaign, error)
```

### `scanPlayer`

scanPlayer считывает одну строку плеера из *sql.Row или *sql.Rows.

```go
func scanPlayer(sc scanner) (model.Player, error)
```

### `scanRuntime`

```go
func scanRuntime(sc scanner) (model.PlayerRuntime, error)
```

### `scanSyncState`

scanSyncState считывает одну строку sync_state из *sql.Row или *sql.Rows.

```go
func scanSyncState(sc scanner) (model.SyncState, error)
```

### `upsertSetting`

upsertSetting пишет одну пару key/value.

```go
func upsertSetting(tx *sql.Tx, key, value, at string) error
```

