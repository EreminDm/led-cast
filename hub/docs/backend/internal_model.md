# `ledcasthub/internal/model`

Package model — доменные структуры hub (spec_6 §4). Control-plane над парком
плееров: реестр экранов, кампании, брони позиций. Итоговый слот компилируется
в JSON-контракт плеера (model.PlaylistItem у плеера) — см. пакет playerapi.

## Константы

Статусы плеера по последнему пингу (spec_6 §4.1).

```go
const (
	PlayerOnline  = "online"
	PlayerOffline = "offline"
	PlayerUnknown = "unknown"
)
```

Режим раздачи плеера (spec_7.2 §3.1). push — hub сам ходит на плеер (spec_6 §8);
pull — плеер за NAT сам забирает план (GET /plan) и медиа, hub на него не ходит.

```go
const (
	PlayerModePush = "push"
	PlayerModePull = "pull"
)
```

Статусы кампании (spec_6 §4.2). draft слоты не бронирует.

```go
const (
	CampaignDraft     = "draft"
	CampaignScheduled = "scheduled"
	CampaignActive    = "active"
	CampaignCompleted = "completed"
	CampaignCanceled  = "canceled"
)
```

Статусы раздачи (spec_6 §8; skipped — spec_7.2: pull-плеер не раздаётся push'ем).

```go
const (
	SyncPending = "pending"
	SyncSyncing = "syncing"
	SyncSynced  = "synced"
	SyncFailed  = "failed"
	SyncSkipped = "skipped"
)
```

Дефолты и ключи настроек (tz/clock_offset_sec совпадают с миграцией 0006).

```go
const (
	DefaultTZ              = "Asia/Almaty"
	DefaultPlanHorizonDays = 8 // сегодня + 7 (spec_7.2 §3.2)
	MaxPlanHorizonDays     = 31

	SettingTZ              = "tz"
	SettingClockOffsetSec  = "clock_offset_sec"
	SettingPublicBaseURL   = "public_base_url"
	SettingPlanHorizonDays = "plan_horizon_days"
)
```

CompiledPlaylistID — стабильный id рекламного плейлиста, заливаемого на плеер.

```go
const CompiledPlaylistID = "hub-ad"
```

DefaultAdSlots — вместимость рекламного блока по умолчанию (spec_6 §1).

```go
const DefaultAdSlots = 14
```

DefaultImageDurSec — длительность показа картинки по умолчанию (spec_6 §4.5).

```go
const DefaultImageDurSec = 5
```

## Типы

### `Asset`

Asset — ролик в медиатеке hub (spec_6 §7), принадлежит партнёру (§4.5).
Хранится «как есть» (без перекодирования): плеер нормализует при приёме.

```go
type Asset struct {
	ID        string    `json:"id"`
	PartnerID string    `json:"partnerId"` // владелец ролика; '' только у legacy-ассетов
	Kind      string    `json:"kind"`      // video | image | alpha_video (по ffprobe)
	Name      string    `json:"name"`      // оригинальное имя файла
	Path      string    `json:"path"`      // относительный путь в hub-media, отдаётся /media/
	Thumb     string    `json:"thumb"`
	SHA256    string    `json:"sha256"` // хэш файла — для верификации при push (spec_3)
	Size      int64     `json:"size"`
	Width     int       `json:"width"`
	Height    int       `json:"height"`
	DurationS float64   `json:"durationS"`
	DurSec    int       `json:"durSec"` // сколько секунд играется: видео — своя длина, картинка — 5 (§4.5)
	CreatedAt time.Time `json:"createdAt"`
}
```

### `Campaign`

Campaign — рекламная кампания (spec_6 §4.2).

```go
type Campaign struct {
	ID             string           `json:"id"`
	Name           string           `json:"name"`
	PartnerID      string           `json:"partnerId"`
	PartnerName    string           `json:"partnerName"` // денормализовано для UI/атрибуции
	ContractSlotID string           `json:"contractSlotId"`
	StartDate      string           `json:"startDate"` // YYYY-MM-DD, включительно
	EndDate        string           `json:"endDate"`   // YYYY-MM-DD, включительно
	SlotsPerPlayer int              `json:"slotsPerPlayer"`
	Status         string           `json:"status"`
	CreatedAt      time.Time        `json:"createdAt"`
	Creative       *Creative        `json:"creative,omitempty"`
	Targets        []CampaignTarget `json:"targets"`
}
```

### `CampaignTarget`

CampaignTarget — бронь/запрос позиции слота на плеере (spec_6 §4.4, посуточно).
В запросе: slotPos=0 — авто на каждый день; date="" — на все дни периода;
date=YYYY-MM-DD — на конкретный день. В хранилище бронь всегда посуточная.

```go
type CampaignTarget struct {
	PlayerID string `json:"playerId"`
	SlotPos  int    `json:"slotPos"`
	Date     string `json:"date,omitempty"` // YYYY-MM-DD; "" = весь период (только в запросах)
}
```

### `CompiledItem`

CompiledItem — один слот собранного дневного плейлиста (spec_6 §6). Поля
assetId..contractSlotId совпадают с JSON `PlaylistItem` плеера (spec_2); поля
ниже (slotPos, campaign*, partnerName) — контекст hub для превью, плееру не шлём.

```go
type CompiledItem struct {
	AssetID        string `json:"assetId"`
	DurSec         int    `json:"durSec"`
	Fit            string `json:"fit"`
	Overlay        string `json:"overlay"`
	OverlayTarget  string `json:"overlayTarget"`
	CreativeID     string `json:"creativeId"`
	PartnerID      string `json:"partnerId"`
	ContractSlotID string `json:"contractSlotId"`

	SlotPos      int    `json:"slotPos"`
	CampaignID   string `json:"campaignId"`
	CampaignName string `json:"campaignName"`
	PartnerName  string `json:"partnerName"`
}
```

### `CompiledPlaylist`

CompiledPlaylist — рекламный плейлист плеера на конкретный день (spec_6 §6).

```go
type CompiledPlaylist struct {
	ID       string         `json:"id"` // стабильный на зону: "hub-ad"
	PlayerID string         `json:"playerId"`
	Date     string         `json:"date"` // YYYY-MM-DD
	Loop     bool           `json:"loop"`
	Items    []CompiledItem `json:"items"`
}
```

### `Creative`

Creative — креатив кампании (spec_6 §4.3). MVP — один на кампанию.

```go
type Creative struct {
	ID             string       `json:"id"`
	CampaignID     string       `json:"campaignId"`
	Kind           CreativeKind `json:"kind"`
	AssetID        string       `json:"assetId"`        // базовый ассет медиатеки hub
	OverlayAssetID string       `json:"overlayAssetId"` // альфа-оверлей (для alpha_*)
	DurSec         int          `json:"durSec"`         // длительность слота (0 = длина видео)
	Fit            string       `json:"fit"`            // cover | contain
}
```

### `CreativeKind`

CreativeKind — тип креатива, совпадает с возможностями плеера (spec_6 §1, §4.3).

```go
type CreativeKind string
```

### `Partner`

Partner — рекламодатель (Pepsi, Fanta…). Ключ share of voice (spec_5/§4.2).

```go
type Partner struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
```

### `PlanBundle`

PlanBundle — план плеера на горизонт `[from .. from+horizonDays-1]` одним
HTTP-ответом (spec_7.2 §4): плейлисты по дням + дедуплицированный манифест медиа
по sha256 + серверное время + стабильная revision.

```go
type PlanBundle struct {
	PlayerID    string      `json:"playerId"`
	Revision    string      `json:"revision"`    // sha256 контента плана (§4.2); тот же уходит в nudge (7.3)
	GeneratedAt string      `json:"generatedAt"` // hubclock.Now(), информативно; в revision не входит
	ServerTime  ServerTime  `json:"serverTime"`
	HorizonDays int         `json:"horizonDays"`
	Days        []PlanDay   `json:"days"`  // ровно horizonDays дней, включая пустые
	Media       []PlanMedia `json:"media"` // объединение медиа за горизонт, дедуп по sha, порядок по sha
}
```

### `PlanDay`

PlanDay — один день плана: дата + рекламный плейлист (пустой день → items: []).

```go
type PlanDay struct {
	Date     string       `json:"date"`
	Playlist PlanPlaylist `json:"playlist"`
}
```

### `PlanItem`

PlanItem — слот бандла (spec_7.2 §4.1.2): медиа по sha256, без hub-контекста
(slotPos/campaign*); атрибуция creativeId/partnerId/contractSlotId сохранена.

```go
type PlanItem struct {
	AssetSha       string `json:"assetSha"`
	OverlaySha     string `json:"overlaySha,omitempty"`
	OverlayTarget  string `json:"overlayTarget,omitempty"`
	DurSec         int    `json:"durSec"`
	Fit            string `json:"fit"`
	CreativeID     string `json:"creativeId"`
	PartnerID      string `json:"partnerId"`
	ContractSlotID string `json:"contractSlotId"`
}
```

### `PlanMedia`

PlanMedia — запись манифеста медиа (spec_7.2 §4.1.3): контент-адрес + метаданные;
url абсолютный только при заданном public_base_url, иначе плеер резолвит path сам.

```go
type PlanMedia struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Path   string `json:"path"`
	URL    string `json:"url,omitempty"`
	DurSec int    `json:"durSec"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}
```

### `PlanPlaylist`

PlanPlaylist — плейлист дня в бандле; ссылки на медиа контент-адресные (по sha).

```go
type PlanPlaylist struct {
	ID    string     `json:"id"`
	Loop  bool       `json:"loop"`
	Items []PlanItem `json:"items"`
}
```

### `Player`

Player — экран в реестре hub (spec_6 §4.1). id совпадает с player.json.id
плеера (spec_5 §4) для сквозной привязки аналитики.

```go
type Player struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	City       string     `json:"city"`
	Mode       string     `json:"mode"`               // push | pull (spec_7.2 §3.1); пусто = push
	BaseURL    string     `json:"baseUrl"`            // адрес плеера для remote API, напр. http://10.0.0.5:8080 (только push)
	APIToken   string     `json:"apiToken,omitempty"` // bearer-токен плеера (spec_2 §6); секрет
	AdZoneID   string     `json:"adZoneId"`           // id рекламной зоны; пусто = автоопределение по kind==ad
	AdSlots    int        `json:"adSlots"`            // вместимость рекламного блока, по умолч. 14
	Status     string     `json:"status"`             // online | offline | unknown
	LastSeenAt *time.Time `json:"lastSeenAt,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	// PullToken — per-player секрет pull-плеера (spec_7.9 §3.1): аутентификация
	// GET /plan, POST /report и /media. Никогда не сериализуется в обычных
	// ответах API (json:"-"); отдаётся только через /provision и /rotate-token.
	// Генерируется сервером при создании pull-плеера; клиент его не задаёт.
	PullToken string `json:"-"`
}
```

### `PlayerRuntime`

PlayerRuntime — последний снапшот-репорт pull-плеера (spec_7.8, приём 7.7).
Источник истины «что играет сейчас» + основа онлайна по свежести.

```go
type PlayerRuntime struct {
	PlayerID          string    `json:"playerId"`
	AppliedRevision   string    `json:"appliedRevision"`
	PlayingDate       string    `json:"playingDate"`
	PlayingPlaylist   string    `json:"playingPlaylist"`
	PlayingItems      int       `json:"playingItems"`
	PlayingActive     bool      `json:"playingActive"`
	CurrentCreativeID string    `json:"currentCreativeId,omitempty"`
	MediaReady        int       `json:"mediaReady"`
	MediaTotal        int       `json:"mediaTotal"`
	DiskFreeBytes     int64     `json:"diskFreeBytes"`
	TransfersActive   int       `json:"transfersActive"`
	AgentVersion      string    `json:"agentVersion"`
	HubNow            string    `json:"hubNow"`
	ReportedAt        time.Time `json:"reportedAt"`
}
```

### `ServerTime`

ServerTime — время hub как источник истины для парка (spec_7.1 §5.1). Отдаётся
как GET /api/time и вкладывается в бандл плана (spec_7.2 §4).

```go
type ServerTime struct {
	Now       string `json:"now"`       // RFC3339 в TZ парка (с учётом ручной коррекции)
	UTC       string `json:"utc"`       // то же мгновение в UTC
	UnixMs    int64  `json:"unixMs"`    // epoch-мс
	TZ        string `json:"tz"`        // IANA-таймзона парка
	OffsetSec int    `json:"offsetSec"` // ручной сдвиг часов hub
	Date      string `json:"date"`      // календарная дата hub (YYYY-MM-DD)
}
```

### `Settings`

Settings — настройки hub (spec_7.1 §3, spec_7.2 §3.2). Хранятся в таблице
settings (key/value), типизируются здесь. Источник времени парка (TZ + ручная
коррекция часов) и параметры pull-раздачи (публичный URL, горизонт плана).

```go
type Settings struct {
	TZ              string `json:"tz"`              // IANA-таймзона парка (валидируется time.LoadLocation)
	ClockOffsetSec  int    `json:"clockOffsetSec"`  // знаковый сдвиг часов hub относительно системных
	PublicBaseURL   string `json:"publicBaseUrl"`   // публичный URL hub для абсолютных ссылок медиа в манифесте (spec_7.2)
	PlanHorizonDays int    `json:"planHorizonDays"` // сколько дней плана отдавать (включая сегодня)
}
```

### `SyncState`

SyncState — состояние раздачи собранного плейлиста на плеер (spec_6 §8).

```go
type SyncState struct {
	PlayerID  string     `json:"playerId"`
	Day       string     `json:"day"` // YYYY-MM-DD, на который синхронизировано
	Status    string     `json:"status"`
	Reason    string     `json:"reason,omitempty"`
	Items     int        `json:"items"` // сколько слотов раскатано
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
}
```

