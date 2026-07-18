package playerapi

import "fmt"

// PlaylistItemDTO — элемент плейлиста в формате плеера (spec_2). Только поля,
// которые плеер ожидает (у плеера decodeJSON с DisallowUnknownFields) — ключи
// обязаны совпадать с model.PlaylistItem плеера байт-в-байт.
type PlaylistItemDTO struct {
	AssetID        string `json:"assetId"`
	DurSec         int    `json:"durSec"`
	Fit            string `json:"fit"`
	Overlay        string `json:"overlay"`
	OverlayTarget  string `json:"overlayTarget"`
	CreativeID     string `json:"creativeId"`
	PartnerID      string `json:"partnerId"`
	ContractSlotID string `json:"contractSlotId"`
	// Креатив v2 (spec_13 §8/§9): версии базы (player asset_id, ротация §5) и
	// альфа-слои. Пусто → поля опущены, плеер играет legacy-зеркало (assetId/overlay).
	// spec_15 §5: версия несёт опциональный виджет (ассеты окон — player asset_id).
	BaseVersions []BaseVersionDTO   `json:"baseVersions,omitempty"`
	Alpha        []PlaylistAlphaDTO `json:"alpha,omitempty"`
}

// BaseVersionDTO — версия базы в формате плеера (spec_13 §9, spec_15 §5): player
// asset_id + опциональный виджет версии. Зеркалит model.PlaylistBaseVersion плеера
// (ключи обязаны совпадать — у плеера DisallowUnknownFields).
type BaseVersionDTO struct {
	AssetID string     `json:"assetId"`
	Widget  *WidgetDTO `json:"widget,omitempty"`
}

// WidgetDTO — виджет версии (spec_14/15 §5). Зеркалит model.PlaylistWidget плеера.
type WidgetDTO struct {
	Type        string                `json:"type"`
	TimeOfDay   *TimeOfDayWidgetDTO   `json:"timeOfDay,omitempty"`
	Temperature *TemperatureWidgetDTO `json:"temperature,omitempty"`
}

// TemperatureWidgetDTO — температурный виджет (spec_14 §5): пороги по player asset_id
// + источник города. Зеркалит model.PlaylistTemperatureWidget плеера.
type TemperatureWidgetDTO struct {
	CitySource    string             `json:"citySource"`
	FixedCity     string             `json:"fixedCity,omitempty"`
	Thresholds    []TempThresholdDTO `json:"thresholds"`
	StaleAfterMin int                `json:"staleAfterMin"`
	HysteresisC   float64            `json:"hysteresisC,omitempty"`
}

// TempThresholdDTO — порог (spec_14 §5): t° ≥ AtOrAboveC → ролик по player asset_id.
type TempThresholdDTO struct {
	AtOrAboveC float64 `json:"atOrAboveC"`
	AssetID    string  `json:"assetId"`
	Label      string  `json:"label,omitempty"`
}

// TimeOfDayWidgetDTO — time_of_day-виджет (spec_15 §5): окна + опц. таймзона экрана.
type TimeOfDayWidgetDTO struct {
	TZ    string        `json:"tz,omitempty"`
	Slots []TimeSlotDTO `json:"slots"`
}

// TimeSlotDTO — окно виджета (spec_15 §5): полуинтервал + ролик по player asset_id.
type TimeSlotDTO struct {
	FromMin int    `json:"fromMin"`
	ToMin   int    `json:"toMin"`
	AssetID string `json:"assetId"`
	Label   string `json:"label,omitempty"`
}

// PlaylistAlphaDTO — альфа-слой слота (spec_13 §6): расположение, геометрия, версии
// (player asset_id). Зеркалит model.PlaylistAlpha плеера.
type PlaylistAlphaDTO struct {
	Placement string    `json:"placement"`
	Regions   []QuadDTO `json:"regions,omitempty"`
	Versions  []string  `json:"versions"`
}

// PointDTO/QuadDTO — область альфы в px панели (spec_13 §6.2). Зеркалит model.Quad плеера.
type PointDTO struct {
	X int `json:"x"`
	Y int `json:"y"`
}
type QuadDTO struct {
	TL PointDTO `json:"tl"`
	TR PointDTO `json:"tr"`
	BR PointDTO `json:"br"`
	BL PointDTO `json:"bl"`
}

// PlaylistDTO — тело PUT /api/playlists/{id} плеера (spec_2).
type PlaylistDTO struct {
	ID    string            `json:"id"`
	Items []PlaylistItemDTO `json:"items"`
	Loop  bool              `json:"loop"`
}

// ZoneDTO — элемент GET /api/zones плеера (spec_4 §3.1).
type ZoneDTO struct {
	ZoneID        string   `json:"zoneId"`
	Kind          string   `json:"kind"`
	PlaylistID    string   `json:"playlistId"`
	Active        bool     `json:"active"`
	Ready         bool     `json:"ready"`
	MissingAssets []string `json:"missingAssets"`
}

// TransferDTO — вид передачи плеера (spec_3): статус + назначенный assetId.
type TransferDTO struct {
	TransferID string `json:"transferId"`
	Status     string `json:"status"`
	AssetID    string `json:"assetId"`
	Reason     string `json:"reason"`
}

// HTTPError — ненулевой ответ плеера с разобранным машинным кодом (spec_2 §5).
type HTTPError struct {
	Status        int
	Code          string
	Message       string
	MissingAssets []string
	Body          string
}

// Error реализует интерфейс error; форматирует статус, код и текст сообщения.
func (e *HTTPError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("player %d %s: %s", e.Status, e.Code, e.Message)
	}
	return fmt.Sprintf("player %d: %s", e.Status, truncate(e.Body, 200))
}

// truncate обрезает строку s до n байт.
func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
