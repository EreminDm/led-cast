// Package web — серверный рендеринг суперадминки (spec_17 §9.1).
//
// Обычные HTML-страницы на html/template, без SPA и без сборки. Для панели на
// одного человека это не аскеза, а точный выбор: нет node-сборки, нет
// зависимостей, которые протухнут, и страница откроется через пять лет ровно
// так же.
//
// Отдельное следствие: на всей панели НЕТ ни строчки JavaScript. Поэтому
// Content-Security-Policy может стоять в `script-src 'none'` — самый жёсткий
// из возможных запретов. Подтверждения опасных действий (отзыв лицензии)
// сделаны отдельными страницами, а не диалогом confirm(), — это и надёжнее,
// и позволяет держать запрет.
package web

import (
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"strings"
	"time"
)

//go:embed templates/*.html
var templatesFS embed.FS

//go:embed static
var staticFS embed.FS

// Renderer держит разобранные шаблоны.
type Renderer struct {
	pages map[string]*template.Template
}

// Page — общая обёртка данных страницы.
type Page struct {
	Title  string
	Nav    string // какой раздел подсветить
	Error  string
	Notice string
	CSRF   string
	Data   any
}

// pages: страница → базовый шаблон, в который она вставляется.
// Записи добавляются по мере появления самих файлов: New() падает на
// отсутствующем шаблоне, и это правильно — лучше не подняться, чем отдать
// пустую страницу.
var layouts = map[string]string{
	"login":     "bare.html",
	"recover":   "bare.html",
	"secrets":   "bare.html",
	"licenses":  "layout.html",
	"license":   "layout.html",
	"minted":    "layout.html",
	"mint":      "layout.html",
	"clients":   "layout.html",
	"conflicts": "layout.html",
	"events":    "layout.html",
}

var funcs = template.FuncMap{
	// date показывает только дату из RFC3339.
	"date": func(s string) string {
		if len(s) >= 10 {
			return s[:10]
		}
		return s
	},
	// datetime — дата и время без секунд и зоны.
	"datetime": func(s string) string {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return s
		}
		return t.Local().Format("2006-01-02 15:04")
	},
	// expiry — ПОСЛЕДНИЙ день действия лицензии.
	//
	// В базе expires_at хранится как граница, начиная с которой аренда уже не
	// выдаётся: для «действует до 31 января» это 1 февраля 00:00. Показывать
	// границу нельзя — оператор ввёл 31-е, а увидел бы 1-е и решил бы, что мы
	// ошиблись на день. Ровно эта ошибка уже была поймана в CLI.
	"expiry": func(s string) string {
		if s == "" {
			return "бессрочная"
		}
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return s
		}
		return t.Add(-time.Second).UTC().Format("2006-01-02")
	},
	"dash": func(s string) string {
		if strings.TrimSpace(s) == "" {
			return "—"
		}
		return s
	},
	"inc": func(i int) int { return i + 1 },
	// role — человеческое название роли клиента (spec_18 §4.3). В шаблонах
	// хранятся машинные значения: они же уезжают в хаб.
	"role": func(r string) string {
		switch r {
		case "admin":
			return "администратор"
		case "operator":
			return "оператор"
		case "viewer":
			return "наблюдатель"
		}
		return r
	},
}

// New разбирает шаблоны.
func New() (*Renderer, error) {
	r := &Renderer{pages: make(map[string]*template.Template, len(layouts))}
	for name, layout := range layouts {
		t, err := template.New(layout).Funcs(funcs).ParseFS(templatesFS,
			"templates/"+layout, "templates/"+name+".html")
		if err != nil {
			return nil, fmt.Errorf("web: шаблон %s: %w", name, err)
		}
		r.pages[name] = t
	}
	return r, nil
}

// Render отдаёт страницу.
func (r *Renderer) Render(w http.ResponseWriter, code int, name string, p Page) {
	t, ok := r.pages[name]
	if !ok {
		http.Error(w, "нет такой страницы", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	if err := t.Execute(w, p); err != nil {
		// Заголовки уже ушли — остаётся только оборвать вывод.
		fmt.Fprintf(w, "\n<!-- ошибка рендеринга: %v -->", err)
	}
}

// StaticHandler отдаёт CSS и шрифты.
func StaticHandler() (http.Handler, error) {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}
	fileServer := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		// Статика неизменна в пределах сборки: шрифты весят 184 КБ и не должны
		// ездить по сети при каждом переходе.
		w.Header().Set("Cache-Control", "public, max-age=86400")
		fileServer.ServeHTTP(w, req)
	}), nil
}

// SecurityHeaders — заголовки, общие для всех ответов панели.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		// script-src 'none' держится ровно потому, что на панели нет JS
		// вовсе (см. док пакета). Появится хоть одна строчка — это правило
		// придётся ослабить, и лучше, чтобы это было заметным решением.
		h.Set("Content-Security-Policy",
			"default-src 'none'; style-src 'self'; font-src 'self'; "+
				"img-src 'self' data:; form-action 'self'; base-uri 'none'; "+
				"frame-ancestors 'none'")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		// Панель не должна оседать в истории и кэше общего компьютера.
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}
