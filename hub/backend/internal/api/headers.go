package api

// Заголовки безопасности админки хаба (spec_18 §11.5).
//
// Раньше их не было вовсе: у суперадминки они есть (licensed/internal/web),
// а у хаба — нет, хотя после spec_18 он держит ровно те же по чувствительности
// данные (коммерческий контур клиента) под ровно такой же сессионной кукой.

import (
	"net/http"
	"strings"
)

// securityHeaders — общие заголовки для админки и API.
//
// CSP здесь мягче, чем в суперадминке, и это не небрежность: там панель без JS
// вовсе и потому script-src 'none'; здесь React-приложение, и запрет скриптов
// сломал бы его целиком. Всё остальное — ровно то же.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		// 'self' без 'unsafe-inline' для скриптов: бандл Vite подключается
		// тегом с src, инлайновых обработчиков в нём нет. Стили инлайновые
		// нужны — их проставляет React в style-атрибутах (превью экрана,
		// раскладка зон).
		h.Set("Content-Security-Policy",
			"default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; "+
				"font-src 'self'; img-src 'self' data: blob:; media-src 'self' blob:; "+
				"connect-src 'self'; form-action 'self'; base-uri 'none'; "+
				"frame-ancestors 'none'")
		// frame-ancestors уже запрещает встраивание; X-Frame-Options — для
		// браузеров, которые до сих пор его не читают.
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		// Данные клиента не должны оседать в кэше общего компьютера. Статику
		// SPA это не касается: она версионирована по имени файла.
		if !isStaticAsset(r.URL.Path) {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// isStaticAsset — версионированные ассеты SPA, которым кэш нужен.
func isStaticAsset(path string) bool {
	return strings.HasPrefix(path, "/admin/assets/")
}
