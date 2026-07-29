package api

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"ledcasthub/internal/model"
)

// listWidgets — GET /api/widgets: реестр типов виджетов для каталога админки
// (spec_14 §2, spec_15 §8). Статичный список из модели — единый источник правды
// для валидации на бэке и карточек в UI.
func (s *server) listWidgets(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, model.WidgetRegistry())
}

// adminWeather — GET /api/weather?city=: текущая t° города у weather-сервиса
// (spec_14 §7). Для живого предпросмотра в форме кампании/каталоге.
func (s *server) adminWeather(w http.ResponseWriter, r *http.Request) {
	if !s.d.Weather.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "weather service not configured")
		return
	}
	city := strings.TrimSpace(r.URL.Query().Get("city"))
	if city == "" {
		writeError(w, http.StatusBadRequest, "city required")
		return
	}
	rd, err := s.d.Weather.Current(r.Context(), city)
	if err != nil {
		writeError(w, http.StatusBadGateway, "weather: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rd)
}

// playerWeather — GET /api/players/{id}/weather[?city=]: t° для температурного
// виджета (spec_14 §7). Под pull-токеном экрана (requirePlayerAuth). По умолчанию —
// город экрана (player.City); ?city= переопределяет (для citySource=fixed). Плеер
// поллит независимо от плана и кэширует локально (офлайн-устойчивость).
func (s *server) playerWeather(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	if !s.d.Weather.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "weather service not configured")
		return
	}
	city := strings.TrimSpace(r.URL.Query().Get("city"))
	if city == "" {
		p, err := sc.GetPlayer(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, http.StatusNotFound, "player not found")
			return
		}
		city = strings.TrimSpace(p.City)
	}
	if city == "" {
		writeError(w, http.StatusBadRequest, "city unknown for screen; set player city or pass ?city=")
		return
	}
	rd, err := s.d.Weather.Current(r.Context(), city)
	if err != nil {
		writeError(w, http.StatusBadGateway, "weather: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rd)
}
