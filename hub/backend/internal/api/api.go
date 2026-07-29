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

	"ledcasthub/internal/auth"
	"ledcasthub/internal/distribute"
	"ledcasthub/internal/hubclock"
	"ledcasthub/internal/licensedclient"
	"ledcasthub/internal/media"
	"ledcasthub/internal/model"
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
	// Auth — вход клиентов (spec_18 §7). nil = многоклиентский вход не поднят.
	Auth *auth.Service
	// SecureCookie выключает флаг Secure у сессионной куки для локальной
	// отладки по http. В проде обязан быть true — иначе сессия поедет открытым
	// текстом, а имя __Host- браузер молча отбросит (spec_18 §7.1).
	SecureCookie bool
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
	// Заголовки безопасности (spec_18 §11.5). До этой спеки их у хаба не было
	// вовсе, хотя данные он держит те же по чувствительности, что суперадминка.
	r.Use(securityHeaders)

	r.Route("/api", func(api chi.Router) {
		// Вход клиентов (spec_18 §7). Стоит ДО остальных групп и вне любых
		// токенов: на форму входа нельзя требовать того, что выдаётся только
		// после входа.
		if d.Auth != nil {
			api.Route("/auth", func(a chi.Router) {
				a.Post("/login", s.doLogin) // без сессии и без CSRF — её ещё нет

				a.Group(func(in chi.Router) {
					in.Use(s.requireSession)
					in.Use(s.requireCSRF)
					in.Get("/me", s.getMe)
					in.Post("/logout", s.doLogout)
					// Смена пароля доступна и при must_change: это единственный
					// выход из урезанной сессии, закрыть его нечем.
					in.Post("/password", s.changePassword)
				})
			})
		}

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

		// Liveness — вне всякой аутентификации: это проба Docker'а, а не данные.
		api.Get("/health", s.health)

		// Часы хаба — открыты (spec_7.1 §5.1), и это не послабление.
		//
		// Во-первых, это контракт с парком: агент плеера опрашивает /api/time
		// каждые 5 минут, чтобы держать offset к часам хаба (spec_7.4 §5.2), и
		// предъявляет при этом свой pull-токен, а не сессию. Под сессией он
		// получал бы 401, а pollTime глотает ошибку на уровне Debug — коррекция
		// часов встала бы молча, и разошедшееся расписание показов пришлось бы
		// объяснять неделями.
		//
		// Во-вторых, отдавать тут нечего: время и таймзона парка одинаковы для
		// всех клиентов и не являются данными ни одного из них.
		api.Get("/time", s.serveTime)

		// Документация API. Схема — не данные клиента, и закрывать её сессией
		// значит сломать её единственное применение.
		api.Get("/openapi.yaml", s.serveOpenAPI)
		api.Handle("/docs", http.RedirectHandler("/api/docs/", http.StatusMovedPermanently))
		api.Handle("/docs/*", http.StripPrefix("/api/docs", apidocsHandler()))

		// Админский control-plane (spec_18 §7, §8).
		//
		// Общий гейт: сессия → смена временного пароля → CSRF. Дальше — роли.
		// Прежний requireToken удалён: общий bearer на весь хаб не знал, КТО его
		// предъявил, и с ролями несовместим в принципе (§11.2).
		api.Group(func(adm chi.Router) {
			adm.Use(s.requireSession)
			adm.Use(s.requirePasswordChanged)
			adm.Use(s.requireCSRF)

			// --- viewer и выше: только чтение ---
			adm.Group(func(ro chi.Router) {
				ro.Use(s.requireRole(model.RoleViewer))

				ro.Get("/settings", s.getSettings) // §8.1: клиенту только чтение

				ro.Get("/players", s.listPlayers)
				ro.Get("/players/gen-id", s.genPlayerID)
				ro.Get("/players/{id}", s.getPlayer)
				ro.Get("/players/{id}/playlist", s.playerPlaylist)
				ro.Get("/players/{id}/runtime", s.getPlayerRuntime)
				ro.Get("/players/{id}/runtime/calendar", s.getPlayerRuntimeCalendar)
				ro.Get("/players/{id}/sync", s.getSync)

				ro.Get("/sync", s.listSync)
				ro.Get("/runtime", s.listRuntime)
				ro.Get("/assets", s.listAssets)
				ro.Get("/widgets", s.listWidgets)
				ro.Get("/weather", s.adminWeather)
				ro.Get("/partners", s.listPartners)
				ro.Get("/partners/{id}/assets", s.partnerAssets)
				ro.Get("/occupancy", s.occupancy)
				ro.Get("/campaigns", s.listCampaigns)
				ro.Get("/campaigns/{id}", s.getCampaign)
			})

			// --- operator и выше: ежедневная работа ---
			adm.Group(func(op chi.Router) {
				op.Use(s.requireRole(model.RoleOperator))

				// Кампании, партнёры, медиатека, раздача.
				op.Post("/campaigns/validate", s.validateHandler)
				op.Post("/campaigns", s.saveCampaign)
				op.Put("/campaigns/{id}", s.saveCampaignID)
				op.Delete("/campaigns/{id}", s.deleteCampaign)

				op.Post("/partners", s.savePartner)
				op.Delete("/partners/{id}", s.deletePartner)

				op.Post("/assets", s.uploadAsset)
				op.Delete("/assets/{id}", s.deleteAsset)

				op.Post("/sync", s.syncAll)
				op.Post("/players/{id}/sync", s.syncPlayer)
				op.Post("/players/{id}/ping", s.pingPlayer)
				op.Post("/players/zones", s.playerZones)
			})

			// --- только admin клиента ---
			//
			// Разделительная линия проведена по СЕКРЕТАМ, а не по «важности»
			// (§4.3): provision и rotate-token отдают pull-токен экрана,
			// NATS-креды и лицензионный ключ. Реестр экранов — имущественный
			// учёт, тоже не операционка.
			adm.Group(func(ad chi.Router) {
				ad.Use(s.requireRole(model.RoleAdmin))

				ad.Post("/players", s.savePlayer)
				ad.Put("/players/{id}", s.savePlayerID)
				ad.Delete("/players/{id}", s.deletePlayer)
				ad.Get("/players/{id}/provision", s.getProvision)
				ad.Post("/players/{id}/rotate-token", s.rotateToken)

				ad.Get("/events", s.listEvents) // журнал показывает действия коллег

				// Самообслуживание (spec_18 §9.3): admin клиента заводит
				// операторов и наблюдателей в своём контуре.
				ad.Get("/users", s.listUsers)
				ad.Post("/users", s.createUser)
				ad.Post("/users/{id}/reset", s.resetUserPassword)
				ad.Post("/users/{id}/status", s.setUserStatus)
			})

			// --- никому из клиентов: только владелец ---
			//
			// PUT /settings трогает TZ парка, сдвиг часов, publicBaseUrl и
			// горизонт плана — инфраструктуру, общую на весь хаб (§8.1). Ни
			// одного ключа, который клиент вправе менять, там нет.
			adm.With(s.requireOwner).Put("/settings", s.putSettings)
		})
	})

	// Медиатека hub по HTTP (spec_6 §7): /media/<path>. Под --media-token гейт
	// авторизации (spec_7.9 §3.3): анонимный доступ отклоняется.
	if d.MediaDir != "" {
		fs := http.StripPrefix("/media/", http.FileServer(http.Dir(d.MediaDir)))
		r.Handle("/media/*", s.requireMediaAuth(fs))
	}

	// Режим наблюдения владельца (spec_18 §10): гашение билета и выдача
	// read-only сессии. Стоит вне /api, потому что владелец открывает эту
	// ссылку в браузере руками.
	if d.Auth != nil {
		r.Get("/admin/owner-view", s.ownerView)
	}

	// Admin-SPA hub под /admin.
	//
	// /admin без слэша — РЕДИРЕКТ, а не отдача index.html. Собранный SPA
	// ссылается на ассеты относительно (`./assets/…`, base:"./" в vite.config),
	// и на странице /admin браузер разрешает их в /assets/… — мимо обработчика.
	// Страница отдавалась с кодом 200 и оставалась пустой: HTML есть, скриптов
	// нет. По этому адресу ходят руками, и «просто белый экран» не наводит ни
	// на какую догадку.
	adminHandler := static.AdminHandler()
	r.Handle("/admin", http.RedirectHandler("/admin/", http.StatusMovedPermanently))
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
