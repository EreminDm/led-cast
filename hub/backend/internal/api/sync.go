package api

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"ledcasthub/internal/model"
	"ledcasthub/internal/notify"
)

// today возвращает текущую дату hub в формате "YYYY-MM-DD" (spec_7.1: TZ парка +
// ручной сдвиг через hubclock).
func (s *server) today() string { return s.d.Clock.Today() }

// dateOrToday читает параметр ?date из запроса; невалидный или отсутствующий → сегодня.
func (s *server) dateOrToday(r *http.Request) string {
	if d := r.URL.Query().Get("date"); d != "" {
		if _, err := time.Parse("2006-01-02", d); err == nil {
			return d
		}
	}
	return s.today()
}

// syncPlayer — POST /api/players/{id}/sync: раскатать собранный плейлист на плеер
// (spec_6 §8). Возвращает итоговое sync_state (status: synced|failed).
func (s *server) syncPlayer(w http.ResponseWriter, r *http.Request) {
	if s.d.Distributor == nil {
		writeError(w, http.StatusServiceUnavailable, "distributor not configured")
		return
	}
	id := chi.URLParam(r, "id")
	if _, err := s.d.Store.GetPlayer(id); err != nil {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "player not found", nil)
		return
	}
	st := s.d.Distributor.SyncPlayer(r.Context(), id, s.dateOrToday(r))
	// pull-плеер push'ем не раздаётся (skipped) — вместо этого шлём ему nudge.
	s.nudgePull([]string{id}, notify.ReasonManual)
	writeJSON(w, http.StatusOK, st)
}

// getSync — GET /api/players/{id}/sync: текущее состояние раздачи плеера.
func (s *server) getSync(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	st, err := s.d.Store.GetSyncState(id)
	if err != nil {
		writeJSON(w, http.StatusOK, model.SyncState{PlayerID: id, Status: model.SyncPending})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// syncAll — POST /api/sync: раскатать весь парк.
func (s *server) syncAll(w http.ResponseWriter, r *http.Request) {
	if s.d.Distributor == nil {
		writeError(w, http.StatusServiceUnavailable, "distributor not configured")
		return
	}
	states := s.d.Distributor.SyncAll(r.Context(), s.dateOrToday(r))
	// Весь push-парк — как прежде; pull-парку шлём nudge (spec_7.3 §5).
	s.d.Notifier.NudgeFleet(notify.ReasonManual)
	writeJSON(w, http.StatusOK, states)
}

// listSync — GET /api/sync: дашборд состояний по всем плеерам.
func (s *server) listSync(w http.ResponseWriter, _ *http.Request) {
	states, err := s.d.Store.ListSyncStates()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list sync states failed")
		return
	}
	writeJSON(w, http.StatusOK, states)
}

// triggerResync — фоновая раздача затронутых push-плееров при изменении кампании
// (spec_6 §8, «on change»). Включается флагом --auto-sync. Pull-плееры distribute
// пропускает (spec_7.2) — им уходит nudge (см. nudgePull).
func (s *server) triggerResync(players []string) {
	if !s.d.AutoSync || s.d.Distributor == nil || len(players) == 0 {
		return
	}
	date := s.today()
	go s.d.Distributor.SyncPlayers(context.Background(), players, date)
}

// nudgePull шлёт nudge pull-плеерам из списка затронутых (spec_7.3 §5); push-
// плееры отфильтровываются. Не зависит от --auto-sync: nudge — это pull-путь
// раздачи, а не push-удобство. Best-effort (Notifier не блокирует и не фатален).
func (s *server) nudgePull(affected []string, reason string) {
	if len(affected) == 0 {
		return
	}
	var pull []string
	for _, id := range affected {
		if p, err := s.d.Store.GetPlayer(id); err == nil && p.Mode == model.PlayerModePull {
			pull = append(pull, id)
		}
	}
	if len(pull) > 0 {
		s.d.Notifier.NudgePlayers(pull, reason)
	}
}
