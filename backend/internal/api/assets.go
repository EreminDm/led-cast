package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"ledcast/internal/model"
)

func (s *server) listAssets(w http.ResponseWriter, _ *http.Request) {
	assets, err := s.d.Store.ListAssets()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list assets failed")
		return
	}
	if assets == nil {
		assets = []model.Asset{} // [] вместо null
	}
	writeJSON(w, http.StatusOK, assets)
}

func (s *server) deleteAsset(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.d.Store.DeleteAsset(id); err != nil {
		writeError(w, http.StatusInternalServerError, "delete asset failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
