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
	BaseVersions []string           `json:"baseVersions,omitempty"`
	Alpha        []PlaylistAlphaDTO `json:"alpha,omitempty"`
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
