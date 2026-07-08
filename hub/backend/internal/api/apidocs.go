package api

import (
	"embed"
	"io/fs"
	"net/http"
)

// Встроенный Swagger UI + OpenAPI-спека hub (spec_6 §10 T6.7). Всё вкомпилировано
// в бинарь — работает офлайн, без CDN.
//
//go:embed apidocs/*
var apidocsFS embed.FS

// apidocsHandler отдаёт встроенный Swagger UI из apidocs/ embed.FS.
func apidocsHandler() http.Handler {
	sub, err := fs.Sub(apidocsFS, "apidocs")
	if err != nil {
		panic(err)
	}
	return http.FileServer(http.FS(sub))
}

// serveOpenAPI — GET /api/openapi.yaml: отдаёт встроенную OpenAPI-спеку в формате YAML.
func (s *server) serveOpenAPI(w http.ResponseWriter, _ *http.Request) {
	b, err := apidocsFS.ReadFile("apidocs/openapi.yaml")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "openapi spec missing")
		return
	}
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	_, _ = w.Write(b)
}
