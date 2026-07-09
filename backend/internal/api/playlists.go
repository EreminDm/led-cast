package api

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"ledcast/internal/model"
)

func (s *server) listPlaylists(w http.ResponseWriter, _ *http.Request) {
	pls, err := s.d.Store.ListPlaylists()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list playlists failed")
		return
	}
	out := make([]model.Playlist, 0, len(pls))
	for _, pl := range pls {
		out = append(out, s.withReadiness(pl))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) getPlaylist(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	pl, err := s.d.Store.GetPlaylist(id)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "playlist not found", nil)
		return
	}
	writeJSON(w, http.StatusOK, s.withReadiness(pl))
}

// savePlaylist — POST /api/playlists (id берётся из тела).
func (s *server) savePlaylist(w http.ResponseWriter, r *http.Request) {
	var pl model.Playlist
	if err := decodeJSON(r, &pl); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "bad playlist json: "+err.Error(), nil)
		return
	}
	if pl.ID == "" {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "playlist id required", nil)
		return
	}
	s.persistPlaylist(w, pl, allowMissing(r))
}

// savePlaylistID — PUT /api/playlists/{id} (id из пути).
func (s *server) savePlaylistID(w http.ResponseWriter, r *http.Request) {
	var pl model.Playlist
	if err := decodeJSON(r, &pl); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "bad playlist json: "+err.Error(), nil)
		return
	}
	pl.ID = chi.URLParam(r, "id")
	s.persistPlaylist(w, pl, allowMissing(r))
}

// deletePlaylist — DELETE /api/playlists/{id}. Нельзя удалить плейлист,
// привязанный к зоне (spec_2 §4.2) — сначала деактивировать (spec_4).
func (s *server) deletePlaylist(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if zones := s.zonesUsing(id); len(zones) > 0 {
		writeAPIError(w, http.StatusConflict, "PLAYLIST_IN_USE",
			"playlist is bound to active zone(s)", map[string]any{"zones": zones})
		return
	}
	if err := s.d.Store.DeletePlaylist(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "playlist not found", nil)
			return
		}
		writeError(w, http.StatusInternalServerError, "delete playlist failed: "+err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// validatePlaylist — GET /api/playlists/{id}/validate: проверка наличия медиа
// без мутации (spec_2 §4.3).
func (s *server) validatePlaylist(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	pl, err := s.d.Store.GetPlaylist(id)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "playlist not found", nil)
		return
	}
	missing, err := s.d.Store.MissingAssets(pl)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "validate failed: "+err.Error())
		return
	}
	if missing == nil {
		missing = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": id, "ready": len(missing) == 0, "missingAssets": missing,
	})
}

func (s *server) persistPlaylist(w http.ResponseWriter, pl model.Playlist, allowMissing bool) {
	missing, err := s.d.Store.MissingAssets(pl)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "asset check failed: "+err.Error())
		return
	}
	if len(missing) > 0 && !allowMissing {
		writeAPIError(w, http.StatusUnprocessableEntity, "MISSING_ASSETS",
			"playlist references assets missing from media library",
			map[string]any{"missingAssets": missing})
		return
	}
	if err := s.d.Store.SavePlaylist(pl); err != nil {
		writeError(w, http.StatusInternalServerError, "save playlist failed: "+err.Error())
		return
	}
	// Если этот плейлист крутится в какой-то зоне — разослать обновление на лету (§6.2).
	for zoneID, zpl := range s.d.State.ZonePlaylists() {
		if zpl.ID == pl.ID {
			if fresh, ok := s.d.State.ZonePlaylist(zoneID); ok {
				s.d.Hub.SendZonePlaylist(zoneID, fresh)
			}
		}
	}
	stored, _ := s.d.Store.GetPlaylist(pl.ID)
	writeJSON(w, http.StatusOK, s.withReadiness(stored))
}

// withReadiness проставляет вычисляемые поля ready/missingAssets (spec_2 §3).
func (s *server) withReadiness(pl model.Playlist) model.Playlist {
	// nil-слайс маршалится в JSON null, а админка ждёт массив (p.items.length) —
	// пустой плейлист (напр. сид pl-ad) иначе роняет UI. Нормализуем nil → [].
	if pl.Items == nil {
		pl.Items = []model.PlaylistItem{}
	}
	missing, err := s.d.Store.MissingAssets(pl)
	if err != nil {
		missing = nil // при ошибке БД считаем неизвестным; не валим список
	}
	ready := len(missing) == 0
	pl.Ready = &ready
	pl.MissingAssets = missing
	return pl
}

// zonesUsing возвращает id зон, в которых сейчас активен данный плейлист.
func (s *server) zonesUsing(playlistID string) []string {
	var zones []string
	for zoneID, zpl := range s.d.State.ZonePlaylists() {
		if zpl.ID == playlistID {
			zones = append(zones, zoneID)
		}
	}
	return zones
}

func allowMissing(r *http.Request) bool {
	return r.URL.Query().Get("allowMissing") == "true"
}
