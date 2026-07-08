package ws

import (
	"encoding/json"

	"ledcast/internal/model"
)

// setZonePlaylistPayload — payload команды setZonePlaylist (§6.2).
type setZonePlaylistPayload struct {
	ZoneID   string         `json:"zoneId"`
	Playlist model.Playlist `json:"playlist"`
}

// layerVisPayload — payload showLayer/hideLayer (§6.2).
type layerVisPayload struct {
	LayerID    string           `json:"layerId"`
	Transition model.Transition `json:"transition"`
}

// patchLayerPayload — payload patchLayer (§6.2). Указатели → опциональные поля.
type patchLayerPayload struct {
	LayerID string   `json:"layerId"`
	Opacity *float64 `json:"opacity,omitempty"`
	Source  *string  `json:"source,omitempty"`
}

// Envelope — конверт WS-сообщения (§6.2): { type, target, payload }.
type Envelope struct {
	Type    string          `json:"type"`
	Target  *string         `json:"target"`
	Payload json.RawMessage `json:"payload"`
}

// Типы команд Server → Renderer (§6.2).
const (
	CmdSetComposition  = "setComposition"
	CmdSetZonePlaylist = "setZonePlaylist"
	CmdPreload         = "preload"
	CmdSwapZone        = "swapZone"
	CmdShowLayer       = "showLayer"
	CmdHideLayer       = "hideLayer"
	CmdPatchLayer      = "patchLayer"
	CmdReloadZone      = "reloadZone"
)

// Типы сообщений Renderer → Server (§6.2).
const (
	MsgHello      = "hello"
	MsgHeartbeat  = "heartbeat"
	MsgZoneStatus = "zoneStatus"
	MsgError      = "error"
)

// encode собирает конверт исходящей команды (target=nil → null).
func encode(typ string, target *string, payload any) ([]byte, error) {
	p, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return json.Marshal(Envelope{Type: typ, Target: target, Payload: p})
}
