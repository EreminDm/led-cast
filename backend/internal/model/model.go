// Package model содержит доменные структуры ledcast (§4.1 спеки).
// Это контракт между backend, renderer и admin — не отклоняться без обновления спеки.
package model

import "time"

// Composition — то, что показано на экране целиком.
type Composition struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Canvas Size    `json:"canvas"` // ровно физическое разрешение панели, px
	Zones  []Zone  `json:"zones"`  // фиксированные прямоугольники
	Layers []Layer `json:"layers"` // альфа-слои поверх зон (z-order)
}

// Size — размер в пикселях.
type Size struct {
	W int `json:"w"`
	H int `json:"h"`
}

// Rect — прямоугольник в пикселях canvas.
type Rect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// ZoneKind — тип зоны: "info" | "social" | "ad".
type ZoneKind string

const (
	ZoneInfo   ZoneKind = "info"
	ZoneSocial ZoneKind = "social"
	ZoneAd     ZoneKind = "ad"
)

// Zone — фиксированная зона экрана со своим плейлистом.
type Zone struct {
	ID       string   `json:"id"`
	Kind     ZoneKind `json:"kind"`
	Rect     Rect     `json:"rect"`
	Playlist string   `json:"playlist"` // id плейлиста, крутящегося в зоне
}

// LayerKind — тип альфа-слоя: "fullscreen" | "ad_overlay".
type LayerKind string

const (
	LayerFullscreen LayerKind = "fullscreen"
	LayerAdOverlay  LayerKind = "ad_overlay"
)

// Layer — альфа-слой поверх зон.
type Layer struct {
	ID      string     `json:"id"`
	Kind    LayerKind  `json:"kind"`
	Z       int        `json:"z"`       // z-index; fullscreen > ad_overlay
	Target  string     `json:"target"`  // "" = весь экран | zone_id
	Source  string     `json:"source"`  // asset_id (video/image) или пусто (translucent)
	Opacity float64    `json:"opacity"` // 0..1, текущая прозрачность
	Visible bool       `json:"visible"`
	Enter   Transition `json:"enter"`
	Exit    Transition `json:"exit"`
}

// Transition — параметры перехода слоя.
type Transition struct {
	Kind  string `json:"kind"`  // "cut" | "fade" | "slide"
	DurMs int    `json:"durMs"` // длительность, мс
}

// Playlist — последовательность элементов, крутящихся в зоне.
type Playlist struct {
	ID    string         `json:"id"`
	Items []PlaylistItem `json:"items"`
	Loop  bool           `json:"loop"`
	// Вычисляемые на чтении поля (spec_2 §3): готовность к показу = все ассеты
	// есть в медиатеке. Не хранятся в БД и не шлются в WS (omitempty + nil).
	Ready         *bool    `json:"ready,omitempty"`
	MissingAssets []string `json:"missingAssets,omitempty"`
}

// Point — точка в пикселях панели (spec_13 §6.2), от левого-верхнего угла.
type Point struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// Quad — четырёхугольник области альфы (spec_13 §6.2): 4 независимых угла в px
// панели; допускается скошенный/перспективный контур (гомография в рендерере §9.3).
type Quad struct {
	TL Point `json:"tl"`
	TR Point `json:"tr"`
	BR Point `json:"br"`
	BL Point `json:"bl"`
}

// PlaylistAlpha — альфа-слой слота (spec_13 §6): расположение, геометрия и версии
// (asset_id, порядок = ротация §5). Виден пока играет базовый ролик слота (§6.4).
type PlaylistAlpha struct {
	Placement string   `json:"placement"`         // fullscreen | adzone | regions
	Regions   []Quad   `json:"regions,omitempty"` // при placement=regions: ≥1 фигура (px панели)
	Versions  []string `json:"versions"`          // asset_id версий; порядок = ротация
}

// PlaylistBaseVersion — версия базового ролика слота (spec_13 §9, spec_15 §5):
// локальный asset_id + опциональный виджет версии (селектор ролика по сигналу).
// Ключи зеркалят playerapi.BaseVersionDTO хаба (DisallowUnknownFields при приёме push).
type PlaylistBaseVersion struct {
	AssetID string          `json:"assetId"`
	Widget  *PlaylistWidget `json:"widget,omitempty"`
}

// Типы виджетов версии (spec_14/15 §2). Значения совпадают с реестром хаба.
const (
	WidgetTemperature = "temperature" // spec_14
	WidgetTimeOfDay   = "time_of_day" // spec_15
)

// PlaylistWidget — виджет версии (spec_14/15 §5): тип + типизированный конфиг.
type PlaylistWidget struct {
	Type        string                     `json:"type"`
	TimeOfDay   *PlaylistTimeOfDayWidget   `json:"timeOfDay,omitempty"`
	Temperature *PlaylistTemperatureWidget `json:"temperature,omitempty"`
}

// PlaylistTemperatureWidget — температурный виджет (spec_14 §3/§5): пороги по
// локальному asset_id + источник города. База (ниже первого порога / t° неизвестна)
// = asset_id версии.
type PlaylistTemperatureWidget struct {
	CitySource    string                  `json:"citySource"`
	FixedCity     string                  `json:"fixedCity,omitempty"`
	Thresholds    []PlaylistTempThreshold `json:"thresholds"`
	StaleAfterMin int                     `json:"staleAfterMin"`
	HysteresisC   float64                 `json:"hysteresisC,omitempty"`
}

// PlaylistTempThreshold — порог (spec_14 §3): t° ≥ AtOrAboveC → ролик по asset_id.
type PlaylistTempThreshold struct {
	AtOrAboveC float64 `json:"atOrAboveC"`
	AssetID    string  `json:"assetId"`
	Label      string  `json:"label,omitempty"`
}

// PlaylistTimeOfDayWidget — time_of_day-виджет (spec_15 §3/§5): окна + опц. таймзона
// экрана (пусто → локаль плеера, §6).
type PlaylistTimeOfDayWidget struct {
	TZ    string             `json:"tz,omitempty"`
	Slots []PlaylistTimeSlot `json:"slots"`
}

// PlaylistTimeSlot — окно виджета (spec_15 §3): полуинтервал [FromMin,ToMin) минут от
// полуночи местного времени + ролик по локальному asset_id.
type PlaylistTimeSlot struct {
	FromMin int    `json:"fromMin"`
	ToMin   int    `json:"toMin"`
	AssetID string `json:"assetId"`
	Label   string `json:"label,omitempty"`
}

// PlaylistItem — элемент плейлиста.
type PlaylistItem struct {
	AssetID string `json:"assetId"`
	DurSec  int    `json:"durSec"` // для картинок/виджетов; видео = своя длина
	Fit     string `json:"fit"`    // "cover" | "contain"
	// Альфа-оверлей, играющий одновременно с основным контентом (опционально).
	Overlay       string `json:"overlay"`       // asset_id альфа-оверлея, "" = нет
	OverlayTarget string `json:"overlayTarget"` // "ad_overlay" | "fullscreen"
	// Рекламная атрибуция слота (spec_5 §5.3); снапшотится в событие показа.
	CreativeID     string `json:"creativeId"`     // id креатива
	PartnerID      string `json:"partnerId"`      // ссылка на partners.id (ключ для share of voice)
	ContractSlotID string `json:"contractSlotId"` // id контрактного слота
	// Креатив v2 (spec_13 §8/§9): версии базового ролика (asset_id, ротация по циклам)
	// и альфа-слои. Поля assetId/overlay выше — зеркало Base[0]/Alpha[0] для фолбэка
	// рендерера без v2 (§8.3). Пусто у legacy-плейлистов. spec_15 §5: версия несёт
	// опциональный виджет (селектор ролика по сигналу).
	BaseVersions []PlaylistBaseVersion `json:"baseVersions,omitempty"`
	Alpha        []PlaylistAlpha       `json:"alpha,omitempty"`
}

// AssetRefs — все ассеты слота (базовые версии + local-альфа-версии + legacy-зеркало)
// для проверки готовности медиа (spec_2 §5, spec_13 §10). Дедуп, порядок стабилен.
func (it PlaylistItem) AssetRefs() []string {
	seen := map[string]bool{}
	var out []string
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	add(it.AssetID)
	add(it.Overlay)
	for _, v := range it.BaseVersions {
		add(v.AssetID)
		// Ассеты окон/порогов виджета версии (spec_14/15 §5) — тоже нужны на диске для
		// мгновенного переключения по сигналу.
		if v.Widget != nil {
			if v.Widget.TimeOfDay != nil {
				for _, s := range v.Widget.TimeOfDay.Slots {
					add(s.AssetID)
				}
			}
			if v.Widget.Temperature != nil {
				for _, t := range v.Widget.Temperature.Thresholds {
					add(t.AssetID)
				}
			}
		}
	}
	for _, l := range it.Alpha {
		for _, id := range l.Versions {
			add(id)
		}
	}
	return out
}

// Partner — рекламодатель/партнёр (spec_5 §5.3). Имя нужно отчётности (SoV).
type Partner struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// AssetKind — тип ассета: "video" | "image" | "alpha_video" | "widget".
type AssetKind string

const (
	AssetVideo      AssetKind = "video"
	AssetImage      AssetKind = "image"
	AssetAlphaVideo AssetKind = "alpha_video"
	AssetWidget     AssetKind = "widget"
)

// Asset — медиа или виджет.
type Asset struct {
	ID        string    `json:"id"`
	Kind      AssetKind `json:"kind"`
	Name      string    `json:"name"` // оригинальное имя файла (spec_5 §5.4); "" = фолбэк на id
	Path      string    `json:"path"` // относительный путь в библиотеке
	Thumb     string    `json:"thumb"`
	Width     int       `json:"width"`
	Height    int       `json:"height"`
	DurationS float64   `json:"durationS"`
	WidgetURL string    `json:"widgetUrl"` // для kind=widget (weather/clock/traffic)
	CreatedAt time.Time `json:"createdAt"`
}

// Transfer — удалённая торрент-подобная загрузка медиа (spec_3).
// Хранит доставку байт до staging; верификация и ingest — поверх.
type Transfer struct {
	ID        string    `json:"transferId"`
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	ChunkSize int64     `json:"chunkSize"`
	Mode      string    `json:"mode"` // "pull" | "push"
	SourceURL string    `json:"sourceUrl,omitempty"`
	Kind      string    `json:"kind,omitempty"` // хинт ingest
	Received  int64     `json:"received"`
	Status    string    `json:"status"` // см. spec_3 §4
	Reason    string    `json:"reason,omitempty"`
	AssetID   string    `json:"assetId,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Статусы и режимы передачи (spec_3 §3, §4).
const (
	TransferAnnounced   = "announced"
	TransferDownloading = "downloading"
	TransferVerifying   = "verifying"
	TransferIngesting   = "ingesting"
	TransferReady       = "ready"
	TransferFailed      = "failed"
	TransferCanceled    = "canceled"

	TransferModePull = "pull"
	TransferModePush = "push"
)

// PlayEvent — один показ элемента плейлиста: proof-of-play + рекламная атрибуция (spec_5 §5.1).
type PlayEvent struct {
	ID             string     `json:"id"`
	Sequence       int64      `json:"sequence"` // монотонный № в рамках плеера (дыры = потери)
	PlayerID       string     `json:"playerId"`
	PlayerName     string     `json:"playerName"`
	ZoneID         string     `json:"zoneId"`
	PlaylistID     string     `json:"playlistId"`
	SlotIndex      int        `json:"slotIndex"`
	AssetID        string     `json:"assetId"`
	AssetName      string     `json:"assetName"`
	OverlayAssetID string     `json:"overlayAssetId"`
	OverlayName    string     `json:"overlayName"`
	PlayedLabel    string     `json:"playedLabel,omitempty"` // ярлык окна/порога виджета (spec_14/15 §10); "" если нет
	PlayedTempC    *float64   `json:"playedTempC,omitempty"` // t° на момент показа (spec_14 §8); nil если не темп-виджет
	CreativeID     string     `json:"creativeId"`
	PartnerID      string     `json:"partnerId"`
	PartnerName    string     `json:"partnerName"`
	ContractSlotID string     `json:"contractSlotId"`
	StartedAt      time.Time  `json:"startedAt"`
	EndedAt        *time.Time `json:"endedAt"`
	DurationS      float64    `json:"durationS"` // фактическая (ended−started), план как фолбэк
	OK             bool       `json:"ok"`
	Shots          []PlayShot `json:"shots"`
}

// PlayShot — скриншот фазы показа (весь экран).
type PlayShot struct {
	ID         string    `json:"id"`
	EventID    string    `json:"eventId"`
	Phase      string    `json:"phase"` // "start" | "middle" | "end"
	CapturedAt time.Time `json:"capturedAt"`
	Path       string    `json:"path"` // относительный путь в медиатеке (отдаётся через /media/)
	Width      int       `json:"width"`
	Height     int       `json:"height"`
}

// Schedule — когда какая композиция/оверлей активны.
type Schedule struct {
	ID            string `json:"id"`
	CompositionID string `json:"compositionId"`
	Window        Window `json:"window"`
	Priority      int    `json:"priority"` // выше приоритет прерывает
}

// Window — окно дайпартинга.
type Window struct {
	Days  []int  `json:"days"`  // 0..6
	Start string `json:"start"` // "HH:MM"
	End   string `json:"end"`
}
