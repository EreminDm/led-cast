package api

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"

	"ledcast/internal/model"
)

type showHideReq struct {
	Transition *model.Transition `json:"transition"`
}

type patchLayerReq struct {
	Opacity *float64 `json:"opacity"`
	Source  *string  `json:"source"`
}

// showLayer — POST /api/layers/{id}/show. Тело опционально (можно переопределить transition).
func (s *server) showLayer(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req showHideReq
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad json: "+err.Error())
		return
	}
	layer, ok := s.d.State.Layer(id)
	if !ok {
		writeError(w, http.StatusNotFound, "layer not found")
		return
	}
	if err := s.d.Store.SetLayerVisible(id, true); err != nil {
		writeError(w, http.StatusInternalServerError, "set visible failed")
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

// hideLayer — POST /api/layers/{id}/hide.
func (s *server) hideLayer(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req showHideReq
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad json: "+err.Error())
		return
	}
	layer, ok := s.d.State.Layer(id)
	if !ok {
		writeError(w, http.StatusNotFound, "layer not found")
		return
	}
	if err := s.d.Store.SetLayerVisible(id, false); err != nil {
		writeError(w, http.StatusInternalServerError, "set visible failed")
		return
	}
	_ = s.d.State.Reload()
	t := layer.Exit
	if req.Transition != nil {
		t = *req.Transition
	}
	s.d.Hub.HideLayer(id, t)
	s.respondLayer(w, id)
}

// patchLayer — PATCH /api/layers/{id} (opacity и/или source).
func (s *server) patchLayer(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req patchLayerReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad json: "+err.Error())
		return
	}
	if _, ok := s.d.State.Layer(id); !ok {
		writeError(w, http.StatusNotFound, "layer not found")
		return
	}
	if err := s.d.Store.PatchLayer(id, req.Opacity, req.Source); err != nil {
		writeError(w, http.StatusInternalServerError, "patch failed")
		return
	}
	_ = s.d.State.Reload()
	s.d.Hub.PatchLayer(id, req.Opacity, req.Source)
	s.respondLayer(w, id)
}

func (s *server) respondLayer(w http.ResponseWriter, id string) {
	l, err := s.d.Store.GetLayer(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "reload layer failed")
		return
	}
	writeJSON(w, http.StatusOK, l)
}

// decodeOptionalJSON декодирует тело, если оно есть; пустое тело — не ошибка.
func decodeOptionalJSON(r *http.Request, v any) error {
	if r.Body == nil {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}
	if len(b) == 0 {
		return nil
	}
	return json.Unmarshal(b, v)
}
