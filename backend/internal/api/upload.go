package api

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
)

const maxUploadBytes = 2 << 30 // 2 GiB

// uploadAsset — POST /api/assets (multipart): файл + опциональное поле kind.
// Прогоняет через ingest-пайплайн (§7) и возвращает запись Asset.
func (s *server) uploadAsset(w http.ResponseWriter, r *http.Request) {
	if s.d.Ingest == nil {
		writeError(w, http.StatusServiceUnavailable, "ingest not configured (ffmpeg?)")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "parse multipart failed: "+err.Error())
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "missing file field")
		return
	}
	defer file.Close()

	// staging — временный файл с исходным расширением.
	staging := filepath.Join(s.d.MediaDir, ".staging")
	if err := os.MkdirAll(staging, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, "staging mkdir failed")
		return
	}
	tmp, err := os.CreateTemp(staging, "upload-*"+filepath.Ext(header.Filename))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "staging create failed")
		return
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := io.Copy(tmp, file); err != nil {
		tmp.Close()
		writeError(w, http.StatusInternalServerError, "staging write failed")
		return
	}
	tmp.Close()

	kind := r.FormValue("kind")
	asset, err := s.d.Ingest.Process(r.Context(), tmpPath, kind)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "ingest failed: "+err.Error())
		return
	}
	asset.Name = header.Filename // оригинальное имя файла для отчётности (spec_5 §5.4)
	if err := s.d.Store.CreateAsset(asset); err != nil {
		writeError(w, http.StatusInternalServerError, "register asset failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, asset)
}
