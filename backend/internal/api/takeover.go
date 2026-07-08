package api

import (
	"net/http"

	"ledcast/internal/model"
)

type takeoverReq struct {
	Source     *string           `json:"source"`
	Opacity    *float64          `json:"opacity"`
	Transition *model.Transition `json:"transition"`
}

// fullscreenLayerID находит fullscreen-слой активной композиции.
func (s *server) fullscreenLayerID() (string, model.Layer, bool) {
	for _, l := range s.d.State.Composition().Layers {
		if l.Kind == model.LayerFullscreen {
			return l.ID, l, true
		}
	}
	return "", model.Layer{}, false
}

// takeoverShow — POST /api/takeover. Мгновенный полноэкранный тейковер поверх
// расписания (§8): опционально патчит source/opacity fullscreen-слоя и показывает его.
func (s *server) takeoverShow(w http.ResponseWriter, r *http.Request) {
	var req takeoverReq
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad json: "+err.Error())
		return
	}
	id, layer, ok := s.fullscreenLayerID()
	if !ok {
		writeError(w, http.StatusNotFound, "no fullscreen layer in active composition")
		return
	}
	if req.Source != nil || req.Opacity != nil {
		if err := s.d.Store.PatchLayer(id, req.Opacity, req.Source); err != nil {
			writeError(w, http.StatusInternalServerError, "patch failed")
			return
		}
		_ = s.d.State.Reload()
		s.d.Hub.PatchLayer(id, req.Opacity, req.Source)
	}
	if err := s.d.Store.SetLayerVisible(id, true); err != nil {
		writeError(w, http.StatusInternalServerError, "show failed")
		return
	}
	_ = s.d.State.Reload()
	t := layer.Enter
	if req.Transition != nil {
		t = *req.Transition
	}
	s.d.Hub.ShowLayer(id, t)
	s.respondLayer(w, id)
}

// takeoverHide — DELETE /api/takeover. Скрывает fullscreen-слой (конец тейковера).
func (s *server) takeoverHide(w http.ResponseWriter, _ *http.Request) {
	id, layer, ok := s.fullscreenLayerID()
	if !ok {
		writeError(w, http.StatusNotFound, "no fullscreen layer in active composition")
		return
	}
	if err := s.d.Store.SetLayerVisible(id, false); err != nil {
		writeError(w, http.StatusInternalServerError, "hide failed")
		return
	}
	_ = s.d.State.Reload()
	s.d.Hub.HideLayer(id, layer.Exit)
	s.respondLayer(w, id)
}
