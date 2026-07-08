package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"ledcast/internal/model"
)

func (s *server) listSchedules(w http.ResponseWriter, _ *http.Request) {
	sch, err := s.d.Store.ListSchedules()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list schedules failed")
		return
	}
	writeJSON(w, http.StatusOK, sch)
}

// saveSchedule — POST /api/schedules (id из тела). Планировщик подхватит на следующем тике.
func (s *server) saveSchedule(w http.ResponseWriter, r *http.Request) {
	var sc model.Schedule
	if err := decodeJSON(r, &sc); err != nil {
		writeError(w, http.StatusBadRequest, "bad schedule json: "+err.Error())
		return
	}
	if sc.ID == "" || sc.CompositionID == "" {
		writeError(w, http.StatusBadRequest, "id and compositionId required")
		return
	}
	if err := s.d.Store.SaveSchedule(sc); err != nil {
		writeError(w, http.StatusInternalServerError, "save schedule failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sc)
}

func (s *server) deleteSchedule(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.d.Store.DeleteSchedule(id); err != nil {
		writeError(w, http.StatusInternalServerError, "delete schedule failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
