// Package model — доменные структуры hub (spec_6 §4). Control-plane над парком
// плееров: реестр экранов, кампании, брони позиций. Итоговый слот компилируется
// в JSON-контракт плеера (model.PlaylistItem у плеера) — см. пакет playerapi.
package model

import "time"

// Player — экран в реестре hub (spec_6 §4.1). id совпадает с player.json.id
// плеера (spec_5 §4) для сквозной привязки аналитики.
type Player struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	City     string `json:"city"`
	Mode     string `json:"mode"`               // push | pull (spec_7.2 §3.1); пусто = push
	BaseURL  string `json:"baseUrl"`            // адрес плеера для remote API, напр. http://10.0.0.5:8080 (только push)
	APIToken string `json:"apiToken,omitempty"` // bearer-токен плеера (spec_2 §6); секрет
	AdZoneID string `json:"adZoneId"`           // id рекламной зоны; пусто = автоопределение по kind==ad
	AdSlots  int    `json:"adSlots"`            // вместимость рекламного блока, по умолч. 14
	// Экран (spec_8/9): разрешение панели, ориентация раскладки и блоки с долями.
	// Уходят в план — плеер строит композицию. 0/0/пусто = не задано (плеер
	// оставляет свою дефолт-композицию); orientation/pct пусты → авто (spec_8 §6).
	Width       int           `json:"width"`
	Height      int           `json:"height"`
	Orientation string        `json:"orientation"` // vertical | horizontal | "" (авто по длинной стороне)
	Blocks      []ScreenBlock `json:"blocks"`
	Status      string        `json:"status"` // online | offline | unknown
	LastSeenAt  *time.Time    `json:"lastSeenAt,omitempty"`
	CreatedAt   time.Time     `json:"createdAt"`
	// PullToken — per-player секрет pull-плеера (spec_7.9 §3.1): аутентификация
	// GET /plan, POST /report и /media. Никогда не сериализуется в обычных
	// ответах API (json:"-"); отдаётся только через /provision и /rotate-token.
	// Генерируется сервером при создании pull-плеера; клиент его не задаёт.
	PullToken string `json:"-"`
}

// Статусы плеера по последнему пингу (spec_6 §4.1).
const (
	PlayerOnline  = "online"
	PlayerOffline = "offline"
	PlayerUnknown = "unknown"
)

// Режим раздачи плеера (spec_7.2 §3.1). push — hub сам ходит на плеер (spec_6 §8);
// pull — плеер за NAT сам забирает план (GET /plan) и медиа, hub на него не ходит.
const (
	PlayerModePush = "push"
	PlayerModePull = "pull"
)

// DefaultAdSlots — вместимость рекламного блока по умолчанию (spec_6 §1).
const DefaultAdSlots = 14

// Блоки экрана (spec_8) = зоны рендерера. Набор выбирается при создании плеера,
// уходит в план, плеер строит из них композицию (canvas + зоны).
const (
	BlockAd     = "ad"     // рекламный блок
	BlockInfo   = "info"   // время/дата
	BlockSocial = "social" // социальный блок
)

// Ориентация раскладки блоков (spec_9): vertical — сверху вниз, horizontal —
// слева направо. Пусто = авто по длинной стороне панели (spec_8 §6).
const (
	OrientVertical   = "vertical"
	OrientHorizontal = "horizontal"
)

// AllBlocks — набор по умолчанию (все блоки) в порядке раскладки сверху вниз.
var AllBlocks = []string{BlockInfo, BlockSocial, BlockAd}

// ScreenBlock — блок экрана с долей площади (spec_9). Pct — процент вдоль оси
// раскладки; 0 = не задано (плеер берёт авто-доли spec_8 §6).
type ScreenBlock struct {
	Kind string `json:"kind"`
	Pct  int    `json:"pct"`
}

// ValidBlock сообщает, известен ли блок (для валидации запроса создания плеера).
func ValidBlock(b string) bool {
	return b == BlockAd || b == BlockInfo || b == BlockSocial
}

// ValidOrientation — допустимая ориентация (пусто = авто).
func ValidOrientation(o string) bool {
	return o == "" || o == OrientVertical || o == OrientHorizontal
}

// DefaultScreenBlocks — все блоки без заданных долей (плеер разложит авто).
func DefaultScreenBlocks() []ScreenBlock {
	out := make([]ScreenBlock, len(AllBlocks))
	for i, k := range AllBlocks {
		out[i] = ScreenBlock{Kind: k}
	}
	return out
}

// NormalizeScreen оставляет известные блоки, убирает дубли (первый выигрывает),
// упорядочивает по AllBlocks и приводит суммарный Pct к 100 (последний добирает
// остаток). Все Pct = 0 → оставляем как есть (авто-раскладка на плеере).
func NormalizeScreen(in []ScreenBlock) []ScreenBlock {
	seen := make(map[string]bool, len(in))
	pct := make(map[string]int, len(in))
	for _, b := range in {
		if ValidBlock(b.Kind) && !seen[b.Kind] {
			seen[b.Kind] = true
			if b.Pct > 0 {
				pct[b.Kind] = b.Pct
			}
		}
	}
	var out []ScreenBlock
	for _, k := range AllBlocks {
		if seen[k] {
			out = append(out, ScreenBlock{Kind: k, Pct: pct[k]})
		}
	}
	sum := 0
	for _, b := range out {
		sum += b.Pct
	}
	if sum <= 0 || len(out) == 0 {
		return out // доли не заданы → авто
	}
	acc := 0
	for i := range out {
		if i == len(out)-1 {
			out[i].Pct = 100 - acc
		} else {
			out[i].Pct = out[i].Pct * 100 / sum
			acc += out[i].Pct
		}
	}
	return out
}

// Partner — рекламодатель (Pepsi, Fanta…). Ключ share of voice (spec_5/§4.2).
type Partner struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Asset — ролик в медиатеке hub (spec_6 §7), принадлежит партнёру (§4.5).
// Хранится «как есть» (без перекодирования): плеер нормализует при приёме.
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

// DefaultImageDurSec — длительность показа картинки по умолчанию (spec_6 §4.5).
const DefaultImageDurSec = 5

// CreativeKind — тип креатива, совпадает с возможностями плеера (spec_6 §1, §4.3).
type CreativeKind string

const (
	CreativeStandard        CreativeKind = "standard"         // обычное видео без альфы
	CreativeAlphaOverlay    CreativeKind = "alpha_overlay"    // альфа поверх рекламной зоны
	CreativeAlphaFullscreen CreativeKind = "alpha_fullscreen" // альфа на весь экран
)

// Creative — креатив кампании (spec_6 §4.3). MVP — один на кампанию.
type Creative struct {
	ID             string       `json:"id"`
	CampaignID     string       `json:"campaignId"`
	Kind           CreativeKind `json:"kind"`
	AssetID        string       `json:"assetId"`        // базовый ассет медиатеки hub
	OverlayAssetID string       `json:"overlayAssetId"` // альфа-оверлей (для alpha_*)
	DurSec         int          `json:"durSec"`         // длительность слота (0 = длина видео)
	Fit            string       `json:"fit"`            // cover | contain
}

// Статусы кампании (spec_6 §4.2). draft слоты не бронирует.
const (
	CampaignDraft     = "draft"
	CampaignScheduled = "scheduled"
	CampaignActive    = "active"
	CampaignCompleted = "completed"
	CampaignCanceled  = "canceled"
)

// Campaign — рекламная кампания (spec_6 §4.2).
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

// CampaignTarget — бронь/запрос позиции слота на плеере (spec_6 §4.4, посуточно).
// В запросе: slotPos=0 — авто на каждый день; date="" — на все дни периода;
// date=YYYY-MM-DD — на конкретный день. В хранилище бронь всегда посуточная.
type CampaignTarget struct {
	PlayerID string `json:"playerId"`
	SlotPos  int    `json:"slotPos"`
	Date     string `json:"date,omitempty"` // YYYY-MM-DD; "" = весь период (только в запросах)
}

// CompiledItem — один слот собранного дневного плейлиста (spec_6 §6). Поля
// assetId..contractSlotId совпадают с JSON `PlaylistItem` плеера (spec_2); поля
// ниже (slotPos, campaign*, partnerName) — контекст hub для превью, плееру не шлём.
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

// CompiledPlaylist — рекламный плейлист плеера на конкретный день (spec_6 §6).
type CompiledPlaylist struct {
	ID       string         `json:"id"` // стабильный на зону: "hub-ad"
	PlayerID string         `json:"playerId"`
	Date     string         `json:"date"` // YYYY-MM-DD
	Loop     bool           `json:"loop"`
	Items    []CompiledItem `json:"items"`
}

// CompiledPlaylistID — стабильный id рекламного плейлиста, заливаемого на плеер.
const CompiledPlaylistID = "hub-ad"

// SyncState — состояние раздачи собранного плейлиста на плеер (spec_6 §8).
type SyncState struct {
	PlayerID  string     `json:"playerId"`
	Day       string     `json:"day"` // YYYY-MM-DD, на который синхронизировано
	Status    string     `json:"status"`
	Reason    string     `json:"reason,omitempty"`
	Items     int        `json:"items"` // сколько слотов раскатано
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
}

// Статусы раздачи (spec_6 §8; skipped — spec_7.2: pull-плеер не раздаётся push'ем).
const (
	SyncPending = "pending"
	SyncSyncing = "syncing"
	SyncSynced  = "synced"
	SyncFailed  = "failed"
	SyncSkipped = "skipped"
)

// --- Pull-раздача: недельный бандл плана (spec_7.2) ---

// ServerTime — время hub как источник истины для парка (spec_7.1 §5.1). Отдаётся
// как GET /api/time и вкладывается в бандл плана (spec_7.2 §4).
type ServerTime struct {
	Now       string `json:"now"`       // RFC3339 в TZ парка (с учётом ручной коррекции)
	UTC       string `json:"utc"`       // то же мгновение в UTC
	UnixMs    int64  `json:"unixMs"`    // epoch-мс
	TZ        string `json:"tz"`        // IANA-таймзона парка
	OffsetSec int    `json:"offsetSec"` // ручной сдвиг часов hub
	Date      string `json:"date"`      // календарная дата hub (YYYY-MM-DD)
}

// PlanBundle — план плеера на горизонт `[from .. from+horizonDays-1]` одним
// HTTP-ответом (spec_7.2 §4): плейлисты по дням + дедуплицированный манифест медиа
// по sha256 + серверное время + стабильная revision.
type PlanBundle struct {
	PlayerID    string      `json:"playerId"`
	Revision    string      `json:"revision"`    // sha256 контента плана (§4.2); тот же уходит в nudge (7.3)
	GeneratedAt string      `json:"generatedAt"` // hubclock.Now(), информативно; в revision не входит
	ServerTime  ServerTime  `json:"serverTime"`
	HorizonDays int         `json:"horizonDays"`
	Days        []PlanDay   `json:"days"`             // ровно horizonDays дней, включая пустые
	Media       []PlanMedia `json:"media"`            // объединение медиа за горизонт, дедуп по sha, порядок по sha
	Screen      *PlanScreen `json:"screen,omitempty"` // разрешение+блоки экрана (spec_8); nil = не задано
}

// PlanScreen — разрешение, ориентация и блоки с долями экрана (spec_8/9). Плеер
// строит из них композицию (canvas + зоны) и применяет её при получении плана.
// Входит в revision плана → смена экрана в админке → новая ревизия → переприменение.
type PlanScreen struct {
	W           int           `json:"w"`
	H           int           `json:"h"`
	Orientation string        `json:"orientation,omitempty"`
	Blocks      []ScreenBlock `json:"blocks"`
}

// PlanDay — один день плана: дата + рекламный плейлист (пустой день → items: []).
type PlanDay struct {
	Date     string       `json:"date"`
	Playlist PlanPlaylist `json:"playlist"`
}

// PlanPlaylist — плейлист дня в бандле; ссылки на медиа контент-адресные (по sha).
type PlanPlaylist struct {
	ID      string     `json:"id"`
	Loop    bool       `json:"loop"`
	AdSlots int        `json:"adSlots"` // ёмкость рекламного блока дня (spec_10): позиций слотов 1..adSlots
	Items   []PlanItem `json:"items"`
}

// PlanItem — слот бандла (spec_7.2 §4.1.2): медиа по sha256; атрибуция
// creativeId/partnerId/contractSlotId сохранена. slotPos — позиция контракт-слота
// в дне (spec_10, для сетки «занят/свободен»); campaign* в план не уходят.
type PlanItem struct {
	AssetSha       string `json:"assetSha"`
	OverlaySha     string `json:"overlaySha,omitempty"`
	OverlayTarget  string `json:"overlayTarget,omitempty"`
	DurSec         int    `json:"durSec"`
	Fit            string `json:"fit"`
	CreativeID     string `json:"creativeId"`
	PartnerID      string `json:"partnerId"`
	ContractSlotID string `json:"contractSlotId"`
	SlotPos        int    `json:"slotPos"` // позиция слота в дне 1..adSlots (spec_10)
}

// PlayerRuntime — последний снапшот-репорт pull-плеера (spec_7.8, приём 7.7).
// Источник истины «что играет сейчас» + основа онлайна по свежести.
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
	MediaBytesReady   int64     `json:"mediaBytesReady"` // spec_11: байтовый прогресс окна
	MediaBytesTotal   int64     `json:"mediaBytesTotal"`
	MediaDetail       string    `json:"-"` // сырой JSON notReady[] (для модалки слотов); наружу не отдаём
	DiskFreeBytes     int64     `json:"diskFreeBytes"`
	TransfersActive   int       `json:"transfersActive"`
	AgentVersion      string    `json:"agentVersion"`
	HubNow            string    `json:"hubNow"`
	ReportedAt        time.Time `json:"reportedAt"`
}

// PlanMedia — запись манифеста медиа (spec_7.2 §4.1.3): контент-адрес + метаданные;
// url абсолютный только при заданном public_base_url, иначе плеер резолвит path сам.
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

// Settings — настройки hub (spec_7.1 §3, spec_7.2 §3.2). Хранятся в таблице
// settings (key/value), типизируются здесь. Источник времени парка (TZ + ручная
// коррекция часов) и параметры pull-раздачи (публичный URL, горизонт плана).
type Settings struct {
	TZ              string `json:"tz"`              // IANA-таймзона парка (валидируется time.LoadLocation)
	ClockOffsetSec  int    `json:"clockOffsetSec"`  // знаковый сдвиг часов hub относительно системных
	PublicBaseURL   string `json:"publicBaseUrl"`   // публичный URL hub для абсолютных ссылок медиа в манифесте (spec_7.2)
	PlanHorizonDays int    `json:"planHorizonDays"` // сколько дней плана отдавать (включая сегодня)
}

// Дефолты и ключи настроек (tz/clock_offset_sec совпадают с миграцией 0006).
const (
	DefaultTZ              = "Asia/Almaty"
	DefaultPlanHorizonDays = 8 // сегодня + 7 (spec_7.2 §3.2)
	MaxPlanHorizonDays     = 31

	SettingTZ              = "tz"
	SettingClockOffsetSec  = "clock_offset_sec"
	SettingPublicBaseURL   = "public_base_url"
	SettingPlanHorizonDays = "plan_horizon_days"
)
