package api

import (
	"embed"
	"io/fs"
	"net/http"
)

// Встроенный Swagger UI + OpenAPI-спека (spec_2 §7 / docs). Всё вкомпилировано в
// бинарь — работает офлайн, без CDN.
//
//go:embed apidocs/*
var apidocsFS embed.FS

// apidocsHandler отдаёт статику Swagger UI из встроенной apidocs/.
func apidocsHandler() http.Handler {
	sub, err := fs.Sub(apidocsFS, "apidocs")
	if err != nil {
		panic(err) // embed гарантирует наличие каталога на этапе сборки
	}
	return http.FileServer(http.FS(sub))
}

// serveOpenAPI отдаёт OpenAPI-спеку напрямую (для Postman/codegen-инструментов).
func (s *server) serveOpenAPI(w http.ResponseWriter, _ *http.Request) {
	b, err := apidocsFS.ReadFile("apidocs/openapi.yaml")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "openapi spec missing")
		return
	}
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	_, _ = w.Write(b)
}
