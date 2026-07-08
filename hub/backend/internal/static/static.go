// Package static встраивает собранный admin hub в бинарь (spec_6 §3). Сборка
// копируется в ./admin скриптом scripts/build-hub.sh.
package static

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:admin
var adminFS embed.FS

// AdminHandler отдаёт admin-SPA hub под префиксом /admin.
func AdminHandler() http.Handler {
	sub, err := fs.Sub(adminFS, "admin")
	if err != nil {
		panic(err)
	}
	return spaHandler(sub, "/admin")
}

// spaHandler обслуживает SPA из root, срезая prefix; неизвестные пути → index.html.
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
