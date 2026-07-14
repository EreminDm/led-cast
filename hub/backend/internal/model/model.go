// Package model — доменные структуры hub (spec_6 §4). Control-plane над парком
// плееров: реестр экранов, кампании, брони позиций. Итоговый слот компилируется
// в JSON-контракт плеера (model.PlaylistItem у плеера) — см. пакет playerapi.
package model

import (
	"fmt"
	"time"
)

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

// Creative — креатив кампании (spec_6 §4.3, spec_13 §4). Один на кампанию; занимает
// ОДИН слот позиции. spec_13: базовый ролик — список версий Base (ротация по циклам,
// §5), поверх — альфа-слои Alpha (§6). Legacy-поля Kind/AssetID/OverlayAssetID —
// зеркало Base[0]/Alpha[0] (NormalizeCreative, §13) для компилятора плана до v2.
type Creative struct {
	ID             string       `json:"id"`
	CampaignID     string       `json:"campaignId"`
	Kind           CreativeKind `json:"kind"`           // legacy-зеркало Alpha[0] (spec_13 §13)
	AssetID        string       `json:"assetId"`        // legacy-зеркало Base[0].AssetID
	OverlayAssetID string       `json:"overlayAssetId"` // legacy-зеркало Alpha[0].Versions[0]
	DurSec         int          `json:"durSec"`         // длительность слота (0 = длина текущей базовой версии)
	Fit            string       `json:"fit"`            // cover | contain

	Base  []CreativeVersion `json:"base"`  // ≥1 версия базового ролика (ротация §5)
	Alpha []AlphaLayer      `json:"alpha"` // 0..K альфа-слоёв поверх базы, z-order по индексу
}

// CreativeVersion — одна версия элемента креатива (spec_13 §4): ассет партнёра +
// необязательный ярлык (напр. язык). Порядок в списке = порядок ротации (§5).
type CreativeVersion struct {
	AssetID string `json:"assetId"`
	Label   string `json:"label,omitempty"`
}

// AlphaPlacement — как расположен альфа-слой (spec_13 §6).
type AlphaPlacement string

const (
	AlphaFullscreen AlphaPlacement = "fullscreen" // на весь экран
	AlphaAdZone     AlphaPlacement = "adzone"     // поверх рекламной зоны (наследие overlay, spec_6 §4.3)
	AlphaRegions    AlphaPlacement = "regions"    // на заданные области-четырёхугольники (px панели)
)

// AlphaSource — источник файла альфа-слоя (spec_13 §7).
type AlphaSource string

const (
	AlphaSourceLocal AlphaSource = "local" // версии из медиатеки
	AlphaSourceAPI   AlphaSource = "api"   // интеграция по URL (spec_14; в компиляции пропускается)
)

// Point — точка в пикселях панели (Width×Height экрана, spec_8), от левого-верхнего угла.
type Point struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// Quad — четырёхугольник области альфы (spec_13 §6.2): 4 независимых угла в px панели;
// допускается скошенный/перспективный контур (гомография на плеере, §9.3).
type Quad struct {
	TL Point `json:"tl"`
	TR Point `json:"tr"`
	BR Point `json:"br"`
	BL Point `json:"bl"`
}

// AlphaLayer — альфа-слой поверх базового ролика (spec_13 §6); виден в ad-слоте
// своего креатива (§6.4). При placement=regions рисуется в каждой фигуре Regions.
type AlphaLayer struct {
	ID        string            `json:"id"`
	Placement AlphaPlacement    `json:"placement"`
	Regions   []Quad            `json:"regions,omitempty"`  // при placement=regions: ≥1 фигура
	Source    AlphaSource       `json:"source"`
	Versions  []CreativeVersion `json:"versions,omitempty"` // при source=local: ≥1 версия (ротация §5)
	APIURL    string            `json:"apiUrl,omitempty"`   // при source=api (spec_14)
}

// NormalizeCreative приводит креатив к консистентному виду (spec_13 §4, §13):
// гарантирует ≥1 базовую версию (подъём legacy AssetID) и ЗЕРКАЛИТ v2 → legacy-поля
// (Kind/AssetID/OverlayAssetID), чтобы компилятор плана (store/compile.go) работал
// до перехода на v2 (§8). Идемпотентна.
func NormalizeCreative(cr *Creative) {
	if cr == nil {
		return
	}
	// Подъём legacy → v2, если v2-поля не заданы (§13): база из AssetID, альфа-слой
	// из overlay (legacy kind решает placement: fullscreen | adzone).
	if len(cr.Base) == 0 && cr.AssetID != "" {
		cr.Base = []CreativeVersion{{AssetID: cr.AssetID}}
	}
	if len(cr.Alpha) == 0 && cr.OverlayAssetID != "" {
		placement := AlphaAdZone
		if cr.Kind == CreativeAlphaFullscreen {
			placement = AlphaFullscreen
		}
		cr.Alpha = []AlphaLayer{{
			ID:        cr.ID + "-a0",
			Placement: placement,
			Source:    AlphaSourceLocal,
			Versions:  []CreativeVersion{{AssetID: cr.OverlayAssetID}},
		}}
	}
	if cr.Alpha == nil {
		cr.Alpha = []AlphaLayer{}
	}
	if cr.Fit == "" {
		cr.Fit = "cover"
	}
	// Зеркало v2 → legacy для компилятора плана (§8): Base[0] и первый рабочий
	// (local, с версией) альфа-слой.
	if len(cr.Base) > 0 {
		cr.AssetID = cr.Base[0].AssetID
	}
	cr.Kind = CreativeStandard
	cr.OverlayAssetID = ""
	for _, l := range cr.Alpha {
		if l.Source != AlphaSourceLocal || len(l.Versions) == 0 || l.Versions[0].AssetID == "" {
			continue
		}
		cr.OverlayAssetID = l.Versions[0].AssetID
		switch l.Placement {
		case AlphaFullscreen:
			cr.Kind = CreativeAlphaFullscreen
		case AlphaAdZone:
			cr.Kind = CreativeAlphaOverlay
		default: // regions — нет legacy-эквивалента; мост: fullscreen (геометрию даёт T13.4)
			cr.Kind = CreativeAlphaFullscreen
		}
		break
	}
}

// CreativeAssetIDs — все ассеты креатива (базовые версии + local-альфа-версии) для
// гейта принадлежности партнёру (spec_6 §5.5, spec_13 §12). Дедуп, порядок стабилен.
func (cr *Creative) CreativeAssetIDs() []string {
	if cr == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, v := range cr.Base {
		add(v.AssetID)
	}
	for _, l := range cr.Alpha {
		if l.Source != AlphaSourceLocal {
			continue
		}
		for _, v := range l.Versions {
			add(v.AssetID)
		}
	}
	return out
}

// ValidateCreative проверяет структурную корректность v2-креатива (spec_13 §12);
// "" = ок. Границы регионов (px в пределах панели) проверяет вызывающий с контекстом
// разрешения экрана.
func ValidateCreative(cr *Creative) string {
	if cr == nil {
		return ""
	}
	if len(cr.Base) == 0 {
		return "creative: нужна хотя бы одна базовая версия (base)"
	}
	for _, v := range cr.Base {
		if v.AssetID == "" {
			return "creative: пустой assetId в базовой версии"
		}
	}
	for i, l := range cr.Alpha {
		switch l.Placement {
		case AlphaFullscreen, AlphaAdZone, AlphaRegions:
		default:
			return fmt.Sprintf("alpha[%d]: неизвестный placement %q", i, l.Placement)
		}
		if l.Placement == AlphaRegions && len(l.Regions) == 0 {
			return fmt.Sprintf("alpha[%d]: placement=regions требует хотя бы одну фигуру", i)
		}
		switch l.Source {
		case AlphaSourceLocal:
			if len(l.Versions) == 0 {
				return fmt.Sprintf("alpha[%d]: source=local требует хотя бы одну версию", i)
			}
			for _, v := range l.Versions {
				if v.AssetID == "" {
					return fmt.Sprintf("alpha[%d]: пустой assetId в версии", i)
				}
			}
		case AlphaSourceAPI:
			// URL допустимо пустой в этой спеке (заглушка spec_14 §7).
		default:
			return fmt.Sprintf("alpha[%d]: неизвестный source %q", i, l.Source)
		}
	}
	return ""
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

// CompiledAlpha — альфа-слой скомпилированного слота (spec_13 §8): расположение,
// геометрия и версии по hub asset ID (порядок = ротация §5). Только local-слои —
// api-слои (spec_13 §7) компилятор пропускает.
type CompiledAlpha struct {
	Placement string   `json:"placement"`         // fullscreen | adzone | regions
	Regions   []Quad   `json:"regions,omitempty"` // при placement=regions: ≥1 фигура (px панели)
	Versions  []string `json:"versions"`          // hub asset IDs; порядок = ротация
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

	// v2 (spec_13 §8): версии базового ролика (hub asset IDs, порядок = ротация) и
	// альфа-слои (local; api пропущены). Поля assetId/overlay выше — зеркало
	// Base[0]/Alpha[0] для push-пути (spec_2) и фолбэка (§8.3); в v2-полях источник истины.
	BaseVersions []string        `json:"baseVersions,omitempty"`
	Alpha        []CompiledAlpha `json:"alpha,omitempty"`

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

// PlanAlpha — альфа-слой слота в бандле (spec_13 §8.1): расположение, геометрия и
// версии по sha256 (порядок = ротация §5). api-слои сюда не попадают (§7).
type PlanAlpha struct {
	Placement string   `json:"placement"`         // fullscreen | adzone | regions
	Regions   []Quad   `json:"regions,omitempty"` // при placement=regions: ≥1 фигура (px панели)
	Versions  []string `json:"versions"`          // sha256; порядок = ротация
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

	// v2 (spec_13 §8.1): версии базы по sha (порядок = ротация) и альфа-слои.
	// assetSha/overlaySha/overlayTarget выше — зеркало Base[0]/Alpha[0] для фолбэка
	// плеера без v2 (§8.3); хаб перестанет их слать после выката плеера v2 (§13).
	BaseVersions []string    `json:"baseVersions,omitempty"`
	Alpha        []PlanAlpha `json:"alpha,omitempty"`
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
