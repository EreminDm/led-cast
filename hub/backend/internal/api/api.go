// Package api — REST-хендлеры hub (spec_6). Control-plane над парком плееров.
package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"ledcasthub/internal/distribute"
	"ledcasthub/internal/hubclock"
	"ledcasthub/internal/licensedclient"
	"ledcasthub/internal/media"
	"ledcasthub/internal/notify"
	"ledcasthub/internal/static"
	"ledcasthub/internal/store"
	"ledcasthub/internal/weatherclient"
)

// Deps — зависимости REST-слоя hub.
type Deps struct {
	Version       string
	Store         *store.Store
	Media         *media.Library
	Distributor   *distribute.Distributor
	Clock         *hubclock.Clock // единый источник времени hub (spec_7.1)
	Notifier      notify.Notifier // nudge-слой pull-плееров (spec_7.3); nil → Nop
	MediaDir      string
	APIToken      string                // bearer-токен для мутаций админки (как spec_2 §6); пусто = открыто
	MediaToken    string                // bearer для /media (spec_7.9 §3.3); пусто = /media открыт
	AutoSync      bool                  // авто-раздача затронутых плееров при изменении кампании (spec_6 §8)
	PullOffline   time.Duration         // pull-плеер offline, если репорт старше (spec_7.8); 0 → дефолт
	ReportMin     time.Duration         // мин. интервал между репортами одного плеера (spec_7.9 §5); 0 → дефолт
	NATSPublicURL string                // публичный URL брокера для конфига плеера (spec_7.9 §4.1); в /provision
	NATSCredsDir  string                // каталог per-player creds-файлов <id>.creds для /provision (spec_7.9 §4.1); пусто = не выдаём
	Weather       *weatherclient.Client // клиент к weather-сервису (spec_14 §7); nil/пустой BaseURL = фича выключена
	// Licensed — клиент к лицензионному сервису (spec_17 §11.2); nil/пустой
	// BaseURL = лицензирование выключено, парк работает как раньше.
	// UI суперадминки хаб НЕ проксирует: через него туда пути нет (§9.3).
	Licensed *licensedclient.Client
}

// Router собирает корневой http.Handler: /api/* + /media/* + admin-SPA.
func Router(d Deps) http.Handler {
	if d.Notifier == nil {
		d.Notifier = notify.Nop()
	}
	s := &server{d: d, reportRL: newRateLimiter(d.ReportMin)}

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)

	r.Route("/api", func(api chi.Router) {
		// Плеерные pull-эндпоинты (spec_7.9 §3.2): per-player токен, отдельно от
		// админского --api-token. Плеер имеет доступ только сюда — свой план и
		// свой репорт. /report дополнительно под мягким rate-cap'ом (spec_7.9 §5).
		api.Group(func(pp chi.Router) {
			pp.Use(s.requirePlayerAuth)
			pp.Get("/players/{id}/plan", s.playerPlan)                         // недельный бандл (spec_7.2)
			pp.With(s.limitReport).Post("/players/{id}/report", s.serveReport) // приём снапшота (spec_7.8)
			pp.Get("/players/{id}/weather", s.playerWeather)                   // t° города экрана для виджета (spec_14 §7)
			// Лицензионный хартбит (spec_17 §7.1): тот же pull-токен, что и у
			// /plan — ничего нового провижинить плееру не нужно.
			pp.Post("/players/{id}/license", s.serveLicense)
		})

		// Админский control-plane: мутации под --api-token (чтения открыты, как
		// spec_2 §6). Провижн/ротация — под токеном на любой метод (отдают секреты).
		api.Group(func(adm chi.Router) {
			if d.APIToken != "" {
				adm.Use(requireToken(d.APIToken))
			}

			adm.Get("/health", s.health)

			// Время hub (источник истины для парка) + настройки (spec_7.1).
			adm.Get("/time", s.serveTime)
			adm.Get("/settings", s.getSettings)
			adm.Put("/settings", s.putSettings) // мутация — под токеном

			// Документация: Swagger UI (встроен) + сырая OpenAPI-спека.
			adm.Get("/openapi.yaml", s.serveOpenAPI)
			adm.Handle("/docs", http.RedirectHandler("/api/docs/", http.StatusMovedPermanently))
			adm.Handle("/docs/*", http.StripPrefix("/api/docs", apidocsHandler()))

			// Реестр плееров (spec_6 §4.1).
			adm.Get("/players", s.listPlayers)
			adm.Post("/players", s.savePlayer)
			adm.Post("/players/zones", s.playerZones) // живые зоны плеера по baseUrl (для формы реестра)
			adm.Get("/players/gen-id", s.genPlayerID) // subject-safe id-slug из имени (spec_7.3 §3.1)
			adm.Get("/players/{id}", s.getPlayer)
			adm.Put("/players/{id}", s.savePlayerID)
			adm.Delete("/players/{id}", s.deletePlayer)
			adm.Post("/players/{id}/ping", s.pingPlayer)
			adm.Get("/players/{id}/playlist", s.playerPlaylist) // собранный дневной ad-плейлист (spec_6 §6)
			adm.Get("/players/{id}/runtime", s.getPlayerRuntime)
			adm.Get("/players/{id}/runtime/calendar", s.getPlayerRuntimeCalendar) // модалка: план+статусы слотов (spec_11)
			adm.Post("/players/{id}/sync", s.syncPlayer)                          // раздать на плеер (spec_6 §8)
			adm.Get("/players/{id}/sync", s.getSync)
			// Провижининг pull-плеера: конфиг-бандл (секреты) + ротация токена
			// (spec_7.9 §3.1/§4.1). requireAdmin — токен обязателен и на GET.
			adm.With(s.requireAdmin).Get("/players/{id}/provision", s.getProvision)
			adm.With(s.requireAdmin).Post("/players/{id}/rotate-token", s.rotateToken)

			// Раздача по всему парку + дашборд состояний (spec_6 §8).
			adm.Post("/sync", s.syncAll)
			adm.Get("/sync", s.listSync)
			adm.Get("/runtime", s.listRuntime) // рантайм pull-парка (spec_7.8)

			// Медиатека креативов (spec_6 §7).
			adm.Get("/assets", s.listAssets)
			adm.Post("/assets", s.uploadAsset)
			adm.Delete("/assets/{id}", s.deleteAsset)

			// Каталог типов виджетов (spec_14 §2, spec_15 §8) — карточки для админки.
			adm.Get("/widgets", s.listWidgets)

			// Текущая t° города (spec_14 §7) — предпросмотр в форме кампании/каталоге.
			adm.Get("/weather", s.adminWeather)

			// Партнёры/рекламодатели (spec_6 §4.2) и их библиотеки (§4.5/§7).
			adm.Get("/partners", s.listPartners)
			adm.Post("/partners", s.savePartner)
			adm.Delete("/partners/{id}", s.deletePartner)
			adm.Get("/partners/{id}/assets", s.partnerAssets)

			// Занятость позиций по экранам на период — матрица планнера (§9.2).
			adm.Get("/occupancy", s.occupancy)

			// Кампании (spec_6 §4.2) с гейтом позиционных слотов (spec_6 §5).
			adm.Get("/campaigns", s.listCampaigns)
			adm.Post("/campaigns/validate", s.validateHandler) // dry-run для планнера
			adm.Post("/campaigns", s.saveCampaign)
			adm.Get("/campaigns/{id}", s.getCampaign)
			adm.Put("/campaigns/{id}", s.saveCampaignID)
			adm.Delete("/campaigns/{id}", s.deleteCampaign)
		})
	})

	// Медиатека hub по HTTP (spec_6 §7): /media/<path>. Под --media-token гейт
	// авторизации (spec_7.9 §3.3): анонимный доступ отклоняется.
	if d.MediaDir != "" {
		fs := http.StripPrefix("/media/", http.FileServer(http.Dir(d.MediaDir)))
		r.Handle("/media/*", s.requireMediaAuth(fs))
	}

	// Admin-SPA hub под /admin.
	adminHandler := static.AdminHandler()
	r.Handle("/admin", adminHandler)
	r.Handle("/admin/*", adminHandler)
	// Корень → admin (у hub нет renderer'а).
	r.Handle("/", http.RedirectHandler("/admin/", http.StatusFound))

	return r
}

type server struct {
	d        Deps
	reportRL *rateLimiter // rate-cap репортов pull-плееров (spec_7.9 §5)
}

// health — GET /api/health: liveness check; возвращает статус, имя сервиса и версию.
func (s *server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"service": "ledcast-hub",
		"version": s.d.Version,
		"time":    time.Now().UTC().Format(time.RFC3339),
	})
}

// writeJSON сериализует v как JSON и записывает с указанным HTTP-статусом.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError пишет простой JSON {"error": msg} с указанным статусом.
func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// writeAPIError — структурированная ошибка с машинным кодом (как spec_2 §5) и
// произвольными доп. полями (напр. поплеерный отчёт конфликтов).
func writeAPIError(w http.ResponseWriter, status int, code, msg string, extra map[string]any) {
	body := map[string]any{"error": msg, "code": code}
	for k, v := range extra {
		body[k] = v
	}
	writeJSON(w, status, body)
}

// requireToken — bearer-аутентификация мутаций (как spec_2 §6). Чтения открыты.
func requireToken(token string) func(http.Handler) http.Handler {
	want := []byte(token)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
				next.ServeHTTP(w, r)
				return
			}
			got := []byte(bearerToken(r.Header.Get("Authorization")))
			if subtle.ConstantTimeCompare(got, want) != 1 {
				writeAPIError(w, http.StatusUnauthorized, "UNAUTHORIZED", "missing or invalid api token", nil)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// bearerToken извлекает токен из заголовка Authorization (с префиксом "Bearer " или без).
func bearerToken(header string) string {
	const p = "bearer "
	if len(header) >= len(p) && strings.EqualFold(header[:len(p)], p) {
		return strings.TrimSpace(header[len(p):])
	}
	return strings.TrimSpace(header)
}

// decodeJSON разбирает JSON из тела запроса в v; неизвестные поля — ошибка.
func decodeJSON(r *http.Request, v any) error {
	if r.Body == nil {
		return errors.New("empty body")
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}
