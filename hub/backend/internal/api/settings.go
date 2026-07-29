package api

import (
	"errors"
	"net/http"
	"time"

	"ledcasthub/internal/hubclock"
	"ledcasthub/internal/model"
	"ledcasthub/internal/notify"
	"ledcasthub/internal/store"
)

// serverTime строит снимок времени hub (spec_7.1 §5.1) — отдаётся GET /api/time и
// вкладывается в бандл плана (spec_7.2 §4).
func serverTime(c *hubclock.Clock) model.ServerTime {
	now := c.Now()
	return model.ServerTime{
		Now:       now.Format(time.RFC3339),
		UTC:       now.UTC().Format(time.RFC3339),
		UnixMs:    now.UnixMilli(),
		TZ:        c.Location().String(),
		OffsetSec: c.OffsetSec(),
		Date:      c.Today(),
	}
}

// serveTime — GET /api/time (spec_7.1 §5.1): текущее время hub как источник истины
// для парка. Открыт (без токена), не кэшируется. Плеер держит offset по этому ответу.
func (s *server) serveTime(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, serverTime(s.d.Clock))
}

// getSettings — GET /api/settings (spec_7.1 §5.2, spec_7.2 §3.2): TZ, коррекция
// часов, публичный URL и горизонт плана. Источник истины — БД.
func (s *server) getSettings(w http.ResponseWriter, _ *http.Request) {
	cfg, err := s.d.Store.GetSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "read settings failed")
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// putSettings — PUT /api/settings (spec_7.1 §5.3, токен): частичное обновление
// настроек. Невалидная TZ → 422 BAD_TIMEZONE; после записи — hubclock.Reload.
func (s *server) putSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TZ              *string `json:"tz"`
		ClockOffsetSec  *int    `json:"clockOffsetSec"`
		PublicBaseURL   *string `json:"publicBaseUrl"`
		PlanHorizonDays *int    `json:"planHorizonDays"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "bad json: "+err.Error(), nil)
		return
	}
	// Частичное обновление: отсутствующее поле сохраняет текущее значение.
	cur, err := s.d.Store.GetSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "read settings failed")
		return
	}
	if req.TZ != nil {
		cur.TZ = *req.TZ
	}
	if req.ClockOffsetSec != nil {
		cur.ClockOffsetSec = *req.ClockOffsetSec
	}
	if req.PublicBaseURL != nil {
		cur.PublicBaseURL = *req.PublicBaseURL
	}
	if req.PlanHorizonDays != nil {
		cur.PlanHorizonDays = *req.PlanHorizonDays
	}
	if err := s.d.Store.SetSettings(cur); err != nil {
		if errors.Is(err, store.ErrBadTimezone) {
			writeAPIError(w, http.StatusUnprocessableEntity, "BAD_TIMEZONE",
				"invalid IANA timezone", map[string]any{"tz": cur.TZ})
			return
		}
		writeError(w, http.StatusInternalServerError, "save settings failed: "+err.Error())
		return
	}
	// Применяем к живым часам синхронно — дальнейшие вычисления идут по новым значениям.
	if err := s.d.Clock.Reload(cur.TZ, cur.ClockOffsetSec); err != nil {
		writeError(w, http.StatusInternalServerError, "reload clock failed: "+err.Error())
		return
	}
	// Смена TZ/сдвига/URL/горизонта меняет окно и revision плана → nudge
	// pull-паркам, чтобы экраны перезабрали бандл (spec_7.3 §5).
	//
	// Настройки общие на хаб (spec_18 §8.1), поэтому обход по клиентам здесь
	// уместен: это операция владельца, а не клиента. Явный цикл вместо прежнего
	// NudgeFleet — чтобы «разбудить весь парк» осталось видимым действием.
	s.nudgeAllTenants(notify.ReasonSettings)
	// Возвращаем нормализованные значения (trim URL, clamp горизонта) из БД.
	saved, _ := s.d.Store.GetSettings()
	writeJSON(w, http.StatusOK, saved)
}
