package api

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"

	"ledcasthub/internal/model"
)

// listPartners — GET /api/partners: список всех партнёров, отсортированных по имени.
func (s *server) listPartners(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	ps, err := sc.ListPartners()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list partners failed")
		return
	}
	writeJSON(w, http.StatusOK, ps)
}

// savePartner — POST /api/partners: создать/обновить партнёра (upsert по id).
func (s *server) savePartner(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	var p model.Partner
	if err := decodeJSON(r, &p); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "bad json: "+err.Error(), nil)
		return
	}
	if p.ID == "" || p.Name == "" {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "partner id and name required", nil)
		return
	}
	if err := sc.SavePartner(p); err != nil {
		writeError(w, http.StatusInternalServerError, "save partner failed")
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// deletePartner — DELETE /api/partners/{id}: удалить партнёра.
// Гейт (spec_6 §4.5): у партнёра не должно остаться роликов и кампаний —
// молчаливого каскада нет.
func (s *server) deletePartner(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	assets, campaigns, err := sc.PartnerInUse(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "partner usage check failed")
		return
	}
	if assets > 0 || campaigns > 0 {
		writeAPIError(w, http.StatusConflict, "PARTNER_IN_USE",
			fmt.Sprintf("у партнёра есть контент: роликов %d, кампаний %d — сначала удалите их", assets, campaigns),
			map[string]any{"assets": assets, "campaigns": campaigns})
		return
	}
	if err := sc.DeletePartner(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "partner not found", nil)
			return
		}
		writeError(w, http.StatusInternalServerError, "delete partner failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
