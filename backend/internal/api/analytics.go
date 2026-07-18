package api

import (
	"image"
	_ "image/jpeg" // для image.DecodeConfig (размеры скриншота)
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"ledcast/internal/model"
	"ledcast/internal/store"
)

const maxShotBytes = 8 << 20 // 8 MiB на скриншот

// analyticsConfig — параметры для renderer'а (скриншоты, семплинг).
func (s *server) analyticsConfig(w http.ResponseWriter, _ *http.Request) {
	n := s.d.AnalyticsSampleEveryN
	if n < 1 {
		n = 1
	}
	width := s.d.AnalyticsShotWidth
	if width <= 0 {
		width = 640
	}
	writeJSON(w, http.StatusOK, map[string]any{"shotWidth": width, "sampleEveryN": n})
}

// registerPlayReq — тело POST /api/analytics/play (от renderer'а).
type registerPlayReq struct {
	ZoneID         string   `json:"zoneId"`
	PlaylistID     string   `json:"playlistId"`
	SlotIndex      int      `json:"slotIndex"`
	AssetID        string   `json:"assetId"`
	OverlayAssetID string   `json:"overlayAssetId"`
	PlayedLabel    string   `json:"playedLabel"`
	PlayedTempC    *float64 `json:"playedTempC"`
	StartedAt      string   `json:"startedAt"`
	DurationS      float64  `json:"durationS"`
}

// registerPlay — приём показа: backend резолвит плеер/имена/партнёра и пишет событие.
func (s *server) registerPlay(w http.ResponseWriter, r *http.Request) {
	var req registerPlayReq
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "bad json: "+err.Error(), nil)
		return
	}
	started := time.Now().UTC()
	if req.StartedAt != "" {
		if t, err := time.Parse(time.RFC3339, req.StartedAt); err == nil {
			started = t
		}
	}
	ev := model.PlayEvent{
		PlayerID:       s.d.Player.ID,
		PlayerName:     s.d.Player.Name,
		ZoneID:         req.ZoneID,
		PlaylistID:     req.PlaylistID,
		SlotIndex:      req.SlotIndex,
		AssetID:        req.AssetID,
		AssetName:      s.assetName(req.AssetID),
		OverlayAssetID: req.OverlayAssetID,
		OverlayName:    s.assetName(req.OverlayAssetID),
		PlayedLabel:    req.PlayedLabel,
		PlayedTempC:    req.PlayedTempC,
		StartedAt:      started,
		DurationS:      req.DurationS,
		OK:             true,
	}
	// Рекламная атрибуция — снапшот из элемента плейлиста (slot).
	s.resolveAttribution(&ev)

	saved, err := s.d.Store.CreatePlayEvent(ev)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "create play event failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"eventId": saved.ID, "sequence": saved.Sequence})
}

// endPlayReq — тело POST /api/analytics/play/{id}/end.
type endPlayReq struct {
	EndedAt   string  `json:"endedAt"`
	DurationS float64 `json:"durationS"`
}

func (s *server) endPlay(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !s.d.Store.PlayEventExists(id) {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "play event not found", nil)
		return
	}
	var req endPlayReq
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "bad json: "+err.Error(), nil)
		return
	}
	ended := time.Now().UTC()
	if req.EndedAt != "" {
		if t, err := time.Parse(time.RFC3339, req.EndedAt); err == nil {
			ended = t
		}
	}
	if err := s.d.Store.SetPlayEnded(id, ended, req.DurationS); err != nil {
		writeError(w, http.StatusInternalServerError, "set play ended failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// uploadPlayShot — приём скриншота фазы (multipart: phase + image).
func (s *server) uploadPlayShot(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !s.d.Store.PlayEventExists(id) {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "play event not found", nil)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxShotBytes)
	if err := r.ParseMultipartForm(maxShotBytes); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "parse multipart failed: "+err.Error(), nil)
		return
	}
	phase := r.FormValue("phase")
	if phase != "start" && phase != "middle" && phase != "end" {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "phase must be start|middle|end", nil)
		return
	}
	file, _, err := r.FormFile("image")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "missing image field", nil)
		return
	}
	defer file.Close()

	relDir := filepath.Join("analytics", id)
	absDir := filepath.Join(s.d.MediaDir, relDir)
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, "mkdir failed")
		return
	}
	relPath := filepath.Join(relDir, phase+".jpg")
	absPath := filepath.Join(s.d.MediaDir, relPath)
	out, err := os.Create(absPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "save shot failed")
		return
	}
	if _, err := io.Copy(out, file); err != nil {
		out.Close()
		writeError(w, http.StatusInternalServerError, "write shot failed")
		return
	}
	out.Close()

	w0, h0 := 0, 0
	if f, err := os.Open(absPath); err == nil {
		if cfg, _, err := image.DecodeConfig(f); err == nil {
			w0, h0 = cfg.Width, cfg.Height
		}
		f.Close()
	}
	if err := s.d.Store.AddPlayShot(model.PlayShot{
		EventID: id, Phase: phase, Path: filepath.ToSlash(relPath), Width: w0, Height: h0,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "register shot failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": filepath.ToSlash(relPath)})
}

// --- чтение (admin) ---

func (s *server) listPlaysHandler(w http.ResponseWriter, r *http.Request) {
	plays, err := s.d.Store.ListPlays(s.playFilter(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list plays failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, plays)
}

func (s *server) analyticsCounts(w http.ResponseWriter, r *http.Request) {
	rows, err := s.d.Store.Counts(s.playFilter(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "counts failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

func (s *server) analyticsScreenTime(w http.ResponseWriter, r *http.Request) {
	rows, err := s.d.Store.ScreenTime(s.playFilter(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "screentime failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

// --- helpers ---

func (s *server) assetName(id string) string {
	if id == "" {
		return ""
	}
	if a, err := s.d.Store.GetAsset(id); err == nil && a.Name != "" {
		return a.Name
	}
	return id // фолбэк на id
}

// resolveAttribution снапшотит партнёра/креатив/контракт из элемента плейлиста.
func (s *server) resolveAttribution(ev *model.PlayEvent) {
	if ev.PlaylistID == "" {
		return
	}
	pl, err := s.d.Store.GetPlaylist(ev.PlaylistID)
	if err != nil || ev.SlotIndex < 0 || ev.SlotIndex >= len(pl.Items) {
		return
	}
	it := pl.Items[ev.SlotIndex]
	ev.CreativeID = it.CreativeID
	ev.PartnerID = it.PartnerID
	ev.ContractSlotID = it.ContractSlotID
	if it.PartnerID != "" {
		if p, err := s.d.Store.GetPartner(it.PartnerID); err == nil {
			ev.PartnerName = p.Name
		}
	}
}

// playFilter строит store.PlayFilter из query-параметров (spec_5 §7.3).
func (s *server) playFilter(r *http.Request) store.PlayFilter {
	q := r.URL.Query()
	f := store.PlayFilter{
		Name:     q.Get("name"),
		Partner:  q.Get("partner"),
		Player:   q.Get("player"),
		Playlist: q.Get("playlist"),
		Zone:     q.Get("zone"),
	}
	if v := q.Get("from"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.From = t
		}
	}
	if v := q.Get("to"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.To = t
		}
	}
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			f.Limit = n
		}
	}
	if v := q.Get("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			f.Offset = n
		}
	}
	return f
}
