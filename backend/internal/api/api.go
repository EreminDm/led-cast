// Package api — REST-хендлеры backend (§6.1).
package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"ledcast/internal/hubagent"
	"ledcast/internal/ingest"
	"ledcast/internal/player"
	"ledcast/internal/state"
	"ledcast/internal/static"
	"ledcast/internal/store"
	"ledcast/internal/transfer"
	"ledcast/internal/ws"
)

// HubClock — время hub (offset к часам + TZ парка) для info-часов renderer'а
// (§13.6). Реализуется hubagent.Agent; nil в одиночном/push-режиме.
type HubClock interface {
	HubNow() time.Time
	HubTZ() string
}

// PlanSource — источник недельного плана и «сегодня» по времени hub (spec_10) для
// /api/plan/week. Реализуется hubagent.Agent; nil в одиночном/push-режиме
// (календарь недоступен — вкладка показывает заглушку).
type PlanSource interface {
	CurrentPlan() (hubagent.Plan, bool)
	HubToday() string
}

// MediaSyncer — media-sync плеера (spec_7.5) для ручного «синхронизировать сейчас»
// (spec_10): форс-реконсиляция вместо ожидания поллинга. Реализуется
// *mediasync.Syncer; nil в push/одиночном режиме.
type MediaSyncer interface{ Kick() }

// WeatherSource — последние известные t° для температурного виджета (spec_14 §7).
// Реализуется hubagent.Agent; nil в push/одиночном режиме (виджет играет базу).
type WeatherSource interface {
	Weather() []hubagent.WeatherReading
}

// Deps — зависимости REST-слоя.
type Deps struct {
	Version   string
	Store     *store.Store
	State     *state.State
	Hub       *ws.Hub
	Ingest    *ingest.Ingestor
	Transfers *transfer.Manager
	Player    player.Identity // идентичность плеера (spec_5 §4)
	MediaDir  string
	APIToken  string        // bearer-токен для мутаций (spec_2 §6); пусто = открыто
	HubClock  HubClock      // источник времени hub для /api/clock; nil = локальные часы
	Plan      PlanSource    // источник недельного плана для /api/plan/week; nil = нет hub-агента
	Syncer    MediaSyncer   // media-sync для /api/plan/sync (spec_10); nil = push/одиночный
	Weather   WeatherSource // t° для температурного виджета (spec_14 §7); nil = нет hub-агента

	// Аналитика (spec_5): параметры для renderer'а (скриншоты).
	AnalyticsShotWidth    int
	AnalyticsSampleEveryN int
}

// Router собирает корневой http.Handler: /api/* + /ws + /media/* + статика renderer'а.
func Router(d Deps) http.Handler {
	s := &server{d}

	r := chi.NewRouter()
	r.Use(capturePeer) // до RealIP — сохранить настоящий TCP-адрес для loopback-проверки
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)

	r.Route("/api", func(api chi.Router) {
		// Аутентификация мутаций (spec_2 §6): включается, когда задан токен.
		if d.APIToken != "" {
			api.Use(requireToken(d.APIToken))
		}

		api.Get("/health", s.health)
		api.Get("/state", s.getState)
		api.Get("/status", s.getStatus)
		api.Get("/player", s.getPlayer)
		api.Get("/clock", s.getClock)        // время hub для info-часов renderer'а (§13.6)
		api.Get("/weather", s.getWeather)    // t° для температурного виджета (spec_14 §7/§8)
		api.Get("/plan/week", s.getPlanWeek) // недельный календарь + прогресс загрузки (spec_10)
		api.Post("/plan/sync", s.syncNow)    // форс-реконсиляция media-sync (spec_10)

		// Документация: Swagger UI (встроен) + сырая OpenAPI-спека.
		api.Get("/openapi.yaml", s.serveOpenAPI)
		api.Handle("/docs", http.RedirectHandler("/api/docs/", http.StatusMovedPermanently))
		api.Handle("/docs/*", http.StripPrefix("/api/docs", apidocsHandler()))

		api.Get("/assets", s.listAssets)
		api.Post("/assets", s.uploadAsset)
		api.Delete("/assets/{id}", s.deleteAsset)

		api.Get("/playlists", s.listPlaylists)
		api.Post("/playlists", s.savePlaylist)
		api.Get("/playlists/{id}", s.getPlaylist)
		api.Put("/playlists/{id}", s.savePlaylistID)
		api.Delete("/playlists/{id}", s.deletePlaylist)
		api.Get("/playlists/{id}/validate", s.validatePlaylist)

		// Торрент-подобная удалённая загрузка медиа (spec_3).
		api.Get("/transfers", s.listTransfers)
		api.Post("/transfers", s.announceTransfer)
		api.Get("/transfers/{id}", s.getTransfer)
		api.Delete("/transfers/{id}", s.deleteTransfer)
		api.Put("/transfers/{id}/chunks/{idx}", s.putTransferChunk)

		api.Get("/compositions/{id}", s.getComposition)

		// Зоны: список + удалённая активация/деактивация с гейтом по медиа (spec_4).
		api.Get("/zones", s.listZones)
		api.Put("/zones/{id}/playlist", s.setZonePlaylist)
		api.Post("/zones/{id}/activate", s.activateZone)
		api.Post("/zones/{id}/deactivate", s.deactivateZone)

		api.Post("/layers/{id}/show", s.showLayer)
		api.Post("/layers/{id}/hide", s.hideLayer)
		api.Patch("/layers/{id}", s.patchLayer)

		api.Get("/schedules", s.listSchedules)
		api.Post("/schedules", s.saveSchedule)
		api.Delete("/schedules/{id}", s.deleteSchedule)

		// Партнёры/рекламодатели (spec_5 §5.3).
		api.Get("/partners", s.listPartners)
		api.Post("/partners", s.savePartner)
		api.Delete("/partners/{id}", s.deletePartner)

		// Аналитика (spec_5): приём событий (loopback-исключение из токена) + чтение.
		api.Get("/analytics/config", s.analyticsConfig)
		api.Post("/analytics/play", s.registerPlay)
		api.Post("/analytics/play/{id}/shot", s.uploadPlayShot)
		api.Post("/analytics/play/{id}/end", s.endPlay)
		api.Get("/analytics/plays", s.listPlaysHandler)
		api.Get("/analytics/counts", s.analyticsCounts)
		api.Get("/analytics/screentime", s.analyticsScreenTime)

		api.Post("/takeover", s.takeoverShow)
		api.Delete("/takeover", s.takeoverHide)
	})

	if d.Hub != nil {
		r.Handle("/ws", d.Hub.Handler())
	}

	// Библиотека ассетов по HTTP (§7): /media/<path>.
	if d.MediaDir != "" {
		fs := http.StripPrefix("/media/", http.FileServer(http.Dir(d.MediaDir)))
		r.Handle("/media/*", fs)
	}

	// Admin-SPA под /admin (§2, M7).
	adminHandler := static.AdminHandler()
	r.Handle("/admin", adminHandler)
	r.Handle("/admin/*", adminHandler)

	// Всё остальное — собранный renderer (SPA).
	r.Handle("/*", static.Handler())

	return r
}

type server struct {
	d Deps
}

func (s *server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"version": s.d.Version,
		"time":    time.Now().UTC().Format(time.RFC3339),
	})
}

// getClock — время для info-часов renderer'а (§13.6). В pull-режиме отдаём время
// hub (offset+TZ парка) — чтобы часы на экране не зависели от системных часов
// машины; иначе локальные часы (source=local, tz пуст → зона браузера).
func (s *server) getClock(w http.ResponseWriter, _ *http.Request) {
	if c := s.d.HubClock; c != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"epochMs": c.HubNow().UnixMilli(),
			"tz":      c.HubTZ(),
			"source":  "hub",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"epochMs": time.Now().UnixMilli(),
		"tz":      "",
		"source":  "local",
	})
}

func (s *server) getState(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.d.State.Composition())
}

// getStatus — статус рендерера для admin (§6.2): clients, heartbeat, зоны, ошибки.
func (s *server) getStatus(w http.ResponseWriter, _ *http.Request) {
	st := s.d.Hub.Status()
	writeJSON(w, http.StatusOK, map[string]any{
		"renderer":      st,
		"composition":   s.d.State.CompositionID(),
		"compositionId": s.d.State.CompositionID(),
	})
}

// getPlayer — идентичность плеера для аналитики/админки (spec_5 §4).
func (s *server) getPlayer(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.d.Player)
}

func (s *server) getComposition(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	c, err := s.d.Store.GetComposition(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "composition not found")
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// writeAPIError — структурированная ошибка с машинным кодом (spec_2 §5) и
// произвольными доп. полями (напр. missingAssets). Поле "error" сохранено для
// обратной совместимости.
func writeAPIError(w http.ResponseWriter, status int, code, msg string, extra map[string]any) {
	body := map[string]any{"error": msg, "code": code}
	for k, v := range extra {
		body[k] = v
	}
	writeJSON(w, status, body)
}

// requireToken — middleware bearer-аутентификации (spec_2 §6). Чтения (GET/HEAD/
// OPTIONS) открыты для локального renderer/admin; мутации требуют верный токен.
// Исключение (spec_5 §7.1): приём событий аналитики от локального renderer'а с
// loopback-адреса — без токена (токен в статике держать нельзя).
func requireToken(token string) func(http.Handler) http.Handler {
	want := []byte(token)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
				next.ServeHTTP(w, r)
				return
			}
			if isAnalyticsIngest(r.URL.Path) && isLoopback(r) {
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

func isAnalyticsIngest(path string) bool {
	return strings.HasPrefix(path, "/api/analytics/play")
}

type ctxKey int

const peerAddrKey ctxKey = 0

// capturePeer сохраняет настоящий TCP-адрес пира ДО RealIP (который может
// переписать RemoteAddr из заголовков прокси) — чтобы loopback-проверку нельзя
// было подделать заголовком X-Forwarded-For.
func capturePeer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), peerAddrKey, r.RemoteAddr)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func isLoopback(r *http.Request) bool {
	addr, _ := r.Context().Value(peerAddrKey).(string)
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func bearerToken(header string) string {
	const p = "bearer "
	if len(header) >= len(p) && strings.EqualFold(header[:len(p)], p) {
		return strings.TrimSpace(header[len(p):])
	}
	return strings.TrimSpace(header)
}

func decodeJSON(r *http.Request, v any) error {
	if r.Body == nil {
		return errors.New("empty body")
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}
