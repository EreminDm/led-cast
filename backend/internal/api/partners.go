package api

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"ledcast/internal/model"
)

func (s *server) listPartners(w http.ResponseWriter, _ *http.Request) {
	ps, err := s.d.Store.ListPartners()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list partners failed")
		return
	}
	writeJSON(w, http.StatusOK, ps)
}

// savePartner — POST /api/partners: создать/переименовать {id, name}.
func (s *server) savePartner(w http.ResponseWriter, r *http.Request) {
	var p model.Partner
	if err := decodeJSON(r, &p); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "bad json: "+err.Error(), nil)
		return
	}
	if p.ID == "" || p.Name == "" {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "partner id and name required", nil)
		return
	}
	if err := s.d.Store.SavePartner(p); err != nil {
		writeError(w, http.StatusInternalServerError, "save partner failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *server) deletePartner(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.d.Store.DeletePartner(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "partner not found", nil)
			return
		}
		writeError(w, http.StatusInternalServerError, "delete partner failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
