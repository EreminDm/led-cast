// Package hubagent — встроенный в backend плеера агент pull-раздачи (spec_7.4).
// Забирает недельный план от hub (бандл spec_7.2) по HTTP-поллингу и NATS-nudge
// (spec_7.3), персистит его и держит offset к времени hub (spec_7.1). Медиа-синк
// (7.5) и ротацию по дням (7.6) делают потребители хука OnPlan.
package hubagent

import (
	"encoding/json"
	"fmt"
)

// Plan — разобранный бандл плана (формат spec_7.2 §4). Raw хранит исходный JSON —
// источник истины для media-union (7.5) и дней (7.6) без денормализации.
type Plan struct {
	PlayerID    string      `json:"playerId"`
	Revision    string      `json:"revision"`
	GeneratedAt string      `json:"generatedAt"`
	ServerTime  ServerTime  `json:"serverTime"`
	HorizonDays int         `json:"horizonDays"`
	Days        []PlanDay   `json:"days"`
	Media       []PlanMedia `json:"media"`
	Screen      *Screen     `json:"screen,omitempty"` // разрешение+блоки экрана (spec_8); nil = не задано

	Raw []byte `json:"-"` // исходный JSON бандла
}

// Screen — разрешение, ориентация и блоки с долями экрана из плана (spec_8/9).
// Потребитель хука OnPlan строит композицию (canvas + зоны). nil = экран не задан;
// orientation/pct пусты → плеер раскладывает авто (spec_8 §6).
type Screen struct {
	W           int           `json:"w"`
	H           int           `json:"h"`
	Orientation string        `json:"orientation"`
	Blocks      []ScreenBlock `json:"blocks"`
}

// ScreenBlock — блок экрана: kind зоны + доля площади (%). Pct 0 = не задано (авто).
type ScreenBlock struct {
	Kind string `json:"kind"`
	Pct  int    `json:"pct"`
}

// ServerTime — время hub из бандла (spec_7.1 §5.1). Основа offset'а плеера.
type ServerTime struct {
	Now       string `json:"now"`
	UTC       string `json:"utc"`
	UnixMs    int64  `json:"unixMs"`
	TZ        string `json:"tz"`
	OffsetSec int    `json:"offsetSec"`
	Date      string `json:"date"`
}

// PlanDay — план на конкретный день.
type PlanDay struct {
	Date     string       `json:"date"`
	Playlist PlanPlaylist `json:"playlist"`
}

// PlanPlaylist — плейлист дня; медиа адресуются по sha256.
type PlanPlaylist struct {
	ID      string     `json:"id"`
	Loop    bool       `json:"loop"`
	AdSlots int        `json:"adSlots"` // ёмкость рекламного блока дня (spec_10); 0 = не задано (старый бандл)
	Items   []PlanItem `json:"items"`
}

// PlanItem — слот бандла (контент-адрес + атрибуция, spec_7.2 §4.1.2).
type PlanItem struct {
	AssetSha       string `json:"assetSha"`
	OverlaySha     string `json:"overlaySha,omitempty"`
	OverlayTarget  string `json:"overlayTarget,omitempty"`
	DurSec         int    `json:"durSec"`
	Fit            string `json:"fit"`
	CreativeID     string `json:"creativeId"`
	PartnerID      string `json:"partnerId"`
	ContractSlotID string `json:"contractSlotId"`
	SlotPos        int    `json:"slotPos"` // позиция слота в дне 1..adSlots (spec_10); 0 = не задано

	// v2 (spec_13 §8.1): версии базы по sha (порядок = ротация §5) и альфа-слои.
	// assetSha/overlaySha/overlayTarget выше — зеркало Base[0]/Alpha[0] для фолбэка (§8.3).
	// spec_15 §5: версия несёт опциональный виджет (селектор ролика по сигналу).
	BaseVersions []PlanBaseVersion `json:"baseVersions,omitempty"`
	Alpha        []PlanAlpha       `json:"alpha,omitempty"`
}

// PlanBaseVersion — версия базы в бандле (spec_13 §8.1, spec_15 §5): sha + опц. виджет.
// Зеркалит model.PlanBaseVersion хаба.
type PlanBaseVersion struct {
	AssetSha string      `json:"assetSha"`
	Widget   *PlanWidget `json:"widget,omitempty"`
}

// PlanWidget — виджет версии в бандле (spec_14/15 §5). Зеркалит model.PlanWidget хаба.
type PlanWidget struct {
	Type        string                 `json:"type"`
	TimeOfDay   *PlanTimeOfDayWidget   `json:"timeOfDay,omitempty"`
	Temperature *PlanTemperatureWidget `json:"temperature,omitempty"`
}

// PlanTemperatureWidget — температурный виджет в бандле (spec_14 §5): пороги по sha.
type PlanTemperatureWidget struct {
	CitySource    string              `json:"citySource"`
	FixedCity     string              `json:"fixedCity,omitempty"`
	Thresholds    []PlanTempThreshold `json:"thresholds"`
	StaleAfterMin int                 `json:"staleAfterMin"`
	HysteresisC   float64             `json:"hysteresisC,omitempty"`
}

// PlanTempThreshold — порог в бандле (spec_14 §5): t° ≥ AtOrAboveC → ролик по sha.
type PlanTempThreshold struct {
	AtOrAboveC float64 `json:"atOrAboveC"`
	AssetSha   string  `json:"assetSha"`
	Label      string  `json:"label,omitempty"`
}

// PlanTimeOfDayWidget — time_of_day-виджет в бандле (spec_15 §5): окна по sha + опц. tz.
type PlanTimeOfDayWidget struct {
	TZ    string         `json:"tz,omitempty"`
	Slots []PlanTimeSlot `json:"slots"`
}

// PlanTimeSlot — окно виджета в бандле (spec_15 §5): полуинтервал + ролик по sha.
type PlanTimeSlot struct {
	FromMin  int    `json:"fromMin"`
	ToMin    int    `json:"toMin"`
	AssetSha string `json:"assetSha"`
	Label    string `json:"label,omitempty"`
}

// PlanAlpha — альфа-слой слота в бандле (spec_13 §8.1): расположение, геометрия и
// версии по sha256 (порядок = ротация §5).
type PlanAlpha struct {
	Placement string   `json:"placement"`         // fullscreen | adzone | regions
	Regions   []Quad   `json:"regions,omitempty"` // при placement=regions: ≥1 фигура (px панели)
	Versions  []string `json:"versions"`          // sha256; порядок = ротация
}

// Point — точка в пикселях панели (spec_13 §6.2), от левого-верхнего угла.
type Point struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// Quad — четырёхугольник области альфы (spec_13 §6.2): 4 независимых угла в px панели.
type Quad struct {
	TL Point `json:"tl"`
	TR Point `json:"tr"`
	BR Point `json:"br"`
	BL Point `json:"bl"`
}

// PlanMedia — запись манифеста медиа (spec_7.2 §4.1.3).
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

// parsePlan разбирает сырой бандл; Raw сохраняется как есть.
func parsePlan(raw []byte) (Plan, error) {
	var p Plan
	if err := json.Unmarshal(raw, &p); err != nil {
		return Plan{}, fmt.Errorf("parse bundle: %w", err)
	}
	p.Raw = raw
	return p, nil
}

// validate проверяет целостность бандла (spec_7.4 §5.1): id совпадает, горизонт
// покрыт днями, каждый slot-sha присутствует в манифесте. Битый план не
// применяется — плеер остаётся на прежнем.
func (p Plan) validate(wantPlayerID string) error {
	if p.PlayerID != wantPlayerID {
		return fmt.Errorf("playerId mismatch: bundle %q, want %q", p.PlayerID, wantPlayerID)
	}
	if p.Revision == "" {
		return fmt.Errorf("empty revision")
	}
	if p.HorizonDays < 1 {
		return fmt.Errorf("horizonDays < 1: %d", p.HorizonDays)
	}
	if len(p.Days) != p.HorizonDays {
		return fmt.Errorf("days=%d != horizonDays=%d", len(p.Days), p.HorizonDays)
	}
	media := make(map[string]bool, len(p.Media))
	for _, m := range p.Media {
		if m.SHA256 != "" {
			media[m.SHA256] = true
		}
	}
	for _, d := range p.Days {
		slots := d.Playlist.AdSlots
		seenSlot := make(map[int]bool, len(d.Playlist.Items))
		for _, it := range d.Playlist.Items {
			if it.AssetSha == "" || !media[it.AssetSha] {
				return fmt.Errorf("day %s: assetSha %q missing in manifest", d.Date, it.AssetSha)
			}
			if it.OverlaySha != "" && !media[it.OverlaySha] {
				return fmt.Errorf("day %s: overlaySha %q missing in manifest", d.Date, it.OverlaySha)
			}
			// slotPos (spec_10): при заданной ёмкости позиция в диапазоне 1..adSlots
			// и уникальна в дне. adSlots==0 или slotPos==0 (старый бандл) → пропускаем
			// (обратная совместимость — раскладка авто, без сетки).
			if slots > 0 && it.SlotPos != 0 {
				if it.SlotPos < 1 || it.SlotPos > slots {
					return fmt.Errorf("day %s: slotPos %d out of range 1..%d", d.Date, it.SlotPos, slots)
				}
				if seenSlot[it.SlotPos] {
					return fmt.Errorf("day %s: duplicate slotPos %d", d.Date, it.SlotPos)
				}
				seenSlot[it.SlotPos] = true
			}
		}
	}
	return nil
}
