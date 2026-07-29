package api

import (
	"database/sql"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/go-chi/chi/v5"
)

// listAssets — GET /api/assets[?partnerId=]: медиатека; с partnerId — только
// ролики этого партнёра (spec_6 §7, канонично для UI — /partners/{id}/assets).
func (s *server) listAssets(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	as, err := sc.ListAssets(r.URL.Query().Get("partnerId"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list assets failed")
		return
	}
	writeJSON(w, http.StatusOK, as)
}

// partnerAssets — GET /api/partners/{id}/assets: личная библиотека партнёра.
func (s *server) partnerAssets(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	if _, err := sc.GetPartner(id); err != nil {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "partner not found", nil)
		return
	}
	as, err := sc.ListAssets(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list assets failed")
		return
	}
	writeJSON(w, http.StatusOK, as)
}

// uploadAsset — POST /api/assets (multipart, partnerId обязателен): загрузка
// ролика в библиотеку партнёра (spec_6 §4.5/§7). Файл сохраняется «как есть»
// (плеер нормализует при приёме) + probe/sha256/thumb.
func (s *server) uploadAsset(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	partnerID := r.FormValue("partnerId")
	if partnerID == "" {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "partnerId required: ролик принадлежит партнёру", nil)
		return
	}
	if _, err := sc.GetPartner(partnerID); err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, "UNKNOWN_PARTNER", "partner not found: "+partnerID, nil)
		return
	}
	if s.d.Media == nil {
		writeError(w, http.StatusServiceUnavailable, "media library not configured")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "missing file field", nil)
		return
	}
	defer file.Close()

	staging := filepath.Join(s.d.MediaDir, "staging")
	if err := os.MkdirAll(staging, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, "staging mkdir failed")
		return
	}
	tmp, err := os.CreateTemp(staging, "upload-*")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "staging temp failed")
		return
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := io.Copy(tmp, file); err != nil {
		tmp.Close()
		writeError(w, http.StatusInternalServerError, "save upload failed")
		return
	}
	tmp.Close()

	asset, err := s.d.Media.Ingest(r.Context(), tmpPath, header.Filename, r.FormValue("kind"))
	if err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, "INGEST_FAILED", err.Error(), nil)
		return
	}
	asset.PartnerID = partnerID
	if err := sc.SaveAsset(asset); err != nil {
		s.d.Media.Remove(asset)
		writeError(w, http.StatusInternalServerError, "save asset failed")
		return
	}
	writeJSON(w, http.StatusCreated, asset)
}

// deleteAsset — DELETE /api/assets/{id}: проверяет, что ролик не используется
// active/scheduled кампаниями, удаляет из БД, затем с диска (spec_6 §4.5).
func (s *server) deleteAsset(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	a, err := sc.GetAsset(id)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "asset not found", nil)
		return
	}
	// Гейт (spec_6 §4.5): ролик активной/запланированной кампании не удаляем.
	if used, err := sc.AssetInUse(id); err != nil {
		writeError(w, http.StatusInternalServerError, "asset usage check failed")
		return
	} else if len(used) > 0 {
		writeAPIError(w, http.StatusConflict, "ASSET_IN_USE",
			"ролик используется кампаниями — сначала отмените или отредактируйте их",
			map[string]any{"campaigns": used})
		return
	}
	if err := sc.DeleteAsset(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "asset not found", nil)
			return
		}
		writeError(w, http.StatusInternalServerError, "delete asset failed")
		return
	}
	if s.d.Media != nil {
		s.d.Media.Remove(a)
	}
	w.WriteHeader(http.StatusNoContent)
}
