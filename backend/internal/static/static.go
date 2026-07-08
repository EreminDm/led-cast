// Package static встраивает собранные renderer и admin в бинарь (§3, §9, M7).
// Сборки копируются в ./dist (renderer) и ./admin (admin) скриптом scripts/build.sh.
package static

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var rendererFS embed.FS

//go:embed all:admin
var adminFS embed.FS

// FS возвращает файловую систему с собранным renderer'ом.
func FS() fs.FS {
	sub, err := fs.Sub(rendererFS, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}

// Handler отдаёт renderer-SPA: статические файлы как есть, неизвестное → index.html.
func Handler() http.Handler {
	return spaHandler(FS(), "")
}

// AdminHandler отдаёт admin-SPA под префиксом /admin.
func AdminHandler() http.Handler {
	sub, err := fs.Sub(adminFS, "admin")
	if err != nil {
		panic(err)
	}
	return spaHandler(sub, "/admin")
}

// spaHandler обслуживает SPA из root, срезая prefix; неизвестные пути → index.html.
// ServeFileFS (а не FileServer) — чтобы избежать редиректа /index.html → ./.
func spaHandler(root fs.FS, prefix string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimPrefix(r.URL.Path, prefix)
		p := strings.TrimPrefix(path.Clean("/"+rel), "/")
		if p == "" {
			p = "index.html"
		}
		if st, err := fs.Stat(root, p); err != nil || st.IsDir() {
			p = "index.html" // SPA-роутинг
		}
		http.ServeFileFS(w, r, root, p)
	})
}
