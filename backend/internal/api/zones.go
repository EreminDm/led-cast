package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"ledcast/internal/model"
)

// zoneView — элемент GET /api/zones (spec_4 §3.1).
type zoneView struct {
	ZoneID        string   `json:"zoneId"`
	Kind          string   `json:"kind"`
	PlaylistID    string   `json:"playlistId"`
	Active        bool     `json:"active"`
	Ready         bool     `json:"ready"`
	MissingAssets []string `json:"missingAssets"`
}

// listZones — GET /api/zones: зоны текущей композиции с привязкой и готовностью.
func (s *server) listZones(w http.ResponseWriter, _ *http.Request) {
	comp := s.d.State.Composition()
	out := make([]zoneView, 0, len(comp.Zones))
	for _, z := range comp.Zones {
		v := zoneView{
			ZoneID:        z.ID,
			Kind:          string(z.Kind),
			PlaylistID:    z.Playlist,
			Active:        z.Playlist != "",
			Ready:         true,
			MissingAssets: []string{},
		}
		if z.Playlist != "" {
			if pl, err := s.d.Store.GetPlaylist(z.Playlist); err == nil {
				if missing, err := s.d.Store.MissingAssets(pl); err == nil {
					v.MissingAssets = missing
					if v.MissingAssets == nil {
						v.MissingAssets = []string{}
					}
					v.Ready = len(missing) == 0
				}
			} else {
				// привязан несуществующий плейлист — считаем не готовым
				v.Ready = false
			}
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, out)
}

// activateZone — POST /api/zones/{id}/activate: гейт по медиа + привязка (spec_4 §3.2).
func (s *server) activateZone(w http.ResponseWriter, r *http.Request) {
	zoneID := chi.URLParam(r, "id")
	if !s.zoneExists(zoneID) {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "zone not found", nil)
		return
	}
	var req struct {
		PlaylistID string `json:"playlistId"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "bad json: "+err.Error(), nil)
		return
	}
	if req.PlaylistID == "" {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "playlistId required", nil)
		return
	}
	// Гейт: плейлист существует и все медиа на месте (иначе зона не трогается).
	if !s.gatePlaylistActivation(w, req.PlaylistID) {
		return
	}
	if err := s.bindZonePlaylist(zoneID, req.PlaylistID); err != nil {
		writeError(w, http.StatusInternalServerError, "activate failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"zoneId": zoneID, "playlistId": req.PlaylistID, "active": true})
}

// deactivateZone — POST /api/zones/{id}/deactivate: снять плейлист, зона гаснет (spec_4 §3.3).
func (s *server) deactivateZone(w http.ResponseWriter, r *http.Request) {
	zoneID := chi.URLParam(r, "id")
	if !s.zoneExists(zoneID) {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "zone not found", nil)
		return
	}
	if err := s.d.Store.SetZonePlaylist(zoneID, ""); err != nil {
		writeError(w, http.StatusInternalServerError, "deactivate failed: "+err.Error())
		return
	}
	if err := s.d.State.Reload(); err != nil {
		writeError(w, http.StatusInternalServerError, "state reload failed")
		return
	}
	// Пустой плейлист → renderer фейдит зону в чёрное (ZonePlayer.setPlaylist([])).
	s.d.Hub.SendZonePlaylist(zoneID, model.Playlist{Items: []model.PlaylistItem{}})
	writeJSON(w, http.StatusOK, map[string]any{"zoneId": zoneID, "active": false})
}

// setZonePlaylistReq — тело PUT /api/zones/{id}/playlist (legacy, §6.2 spec_1).
type setZonePlaylistReq struct {
	PlaylistID string `json:"playlistId"`
}

// setZonePlaylist — legacy-маршрут назначения плейлиста зоне; проводится через тот
// же гейт по медиа, что и activate (spec_4 §3, T4.4). Пустой playlistId = снять.
func (s *server) setZonePlaylist(w http.ResponseWriter, r *http.Request) {
	zoneID := chi.URLParam(r, "id")
	if !s.zoneExists(zoneID) {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "zone not found", nil)
		return
	}
	var req setZonePlaylistReq
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "bad json: "+err.Error(), nil)
		return
	}
	if req.PlaylistID != "" && !s.gatePlaylistActivation(w, req.PlaylistID) {
		return
	}
	if req.PlaylistID == "" {
		s.deactivateZone(w, r)
		return
	}
	if err := s.bindZonePlaylist(zoneID, req.PlaylistID); err != nil {
		writeError(w, http.StatusInternalServerError, "set zone playlist failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"zoneId": zoneID, "playlistId": req.PlaylistID})
}

// --- helpers ---

func (s *server) zoneExists(zoneID string) bool {
	for _, z := range s.d.State.Composition().Zones {
		if z.ID == zoneID {
			return true
		}
	}
	return false
}

// gatePlaylistActivation проверяет существование плейлиста и наличие всех медиа.
// При неуспехе сам пишет ответ (404/409/500) и возвращает false.
func (s *server) gatePlaylistActivation(w http.ResponseWriter, playlistID string) bool {
	pl, err := s.d.Store.GetPlaylist(playlistID)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "playlist not found", nil)
		return false
	}
	missing, err := s.d.Store.MissingAssets(pl)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "asset check failed: "+err.Error())
		return false
	}
	if len(missing) > 0 {
		writeAPIError(w, http.StatusConflict, "MISSING_ASSETS",
			"playlist references assets missing from media library",
			map[string]any{"missingAssets": missing})
		return false
	}
	return true
}

// bindZonePlaylist привязывает плейлист к зоне, перечитывает state и рассылает обновление.
func (s *server) bindZonePlaylist(zoneID, playlistID string) error {
	if err := s.d.Store.SetZonePlaylist(zoneID, playlistID); err != nil {
		return err
	}
	if err := s.d.State.Reload(); err != nil {
		return err
	}
	if pl, ok := s.d.State.ZonePlaylist(zoneID); ok {
		s.d.Hub.SendZonePlaylist(zoneID, pl)
	}
	return nil
}
