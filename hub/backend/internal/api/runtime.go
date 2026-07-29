package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"ledcasthub/internal/model"
	"ledcasthub/internal/store"
)

// defaultPullOffline — pull-плеер offline, если репорт старше (≈3× heartbeat 7.7).
const defaultPullOffline = 90 * time.Second

// reportBody — тело POST /report (контракт плеера, spec_7.7 §3). Толерантно к
// доп. полям (контракт может расширяться).
type reportBody struct {
	Agent struct {
		Version string `json:"version"`
		Mode    string `json:"mode"`
	} `json:"agent"`
	Plan struct {
		AppliedRevision string `json:"appliedRevision"`
		FetchedAt       string `json:"fetchedAt"`
		HorizonDays     int    `json:"horizonDays"`
	} `json:"plan"`
	Playing struct {
		Date              string `json:"date"`
		PlaylistID        string `json:"playlistId"`
		Items             int    `json:"items"`
		Active            bool   `json:"active"`
		CurrentCreativeID string `json:"currentCreativeId"`
	} `json:"playing"`
	Media struct {
		Ready           int     `json:"ready"`
		Total           int     `json:"total"`
		BytesReady      int64   `json:"bytesReady"`      // spec_11: байтовый прогресс окна
		BytesTotal      int64   `json:"bytesTotal"`      //
		DownloadPercent float64 `json:"downloadPercent"` // байтовый % (инфо; hub пересчитает)
		NotReady        []struct {
			SHA     string  `json:"sha"`
			State   string  `json:"state"`
			Percent float64 `json:"percent"`
		} `json:"notReady"` // компактная карта НЕ-готовых ассетов (для модалки)
	} `json:"media"`
	Health struct {
		Online          bool  `json:"online"`
		DiskFreeBytes   int64 `json:"diskFreeBytes"`
		TransfersActive int   `json:"transfersActive"`
	} `json:"health"`
	HubNow string `json:"hubNow"`
}

// serveReport — POST /api/players/{id}/report (spec_7.8 §4): приём снапшота
// pull-плеера. Только для pull; сохраняет рантайм, ставит online, помечает
// кампании дня active при подтверждённом воспроизведении.
func (s *server) serveReport(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	p, err := sc.GetPlayer(id)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "player not found", nil)
		return
	}
	if p.Mode != model.PlayerModePull {
		writeAPIError(w, http.StatusConflict, "NOT_PULL", "reports accepted only from pull-mode players", nil)
		return
	}
	var body reportBody
	// Толерантный декод (без DisallowUnknownFields): внешний контракт может расти.
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "bad json: "+err.Error(), nil)
		return
	}

	now := s.d.Clock.Now().UTC()
	// Карта не-готовых ассетов (spec_11) — сырой JSON для модалки; готовые не шлются.
	detail := ""
	if len(body.Media.NotReady) > 0 {
		if b, err := json.Marshal(body.Media.NotReady); err == nil {
			detail = string(b)
		}
	}
	rt := model.PlayerRuntime{
		PlayerID:          id,
		AppliedRevision:   body.Plan.AppliedRevision,
		PlayingDate:       body.Playing.Date,
		PlayingPlaylist:   body.Playing.PlaylistID,
		PlayingItems:      body.Playing.Items,
		PlayingActive:     body.Playing.Active,
		CurrentCreativeID: body.Playing.CurrentCreativeID,
		MediaReady:        body.Media.Ready,
		MediaTotal:        body.Media.Total,
		MediaBytesReady:   body.Media.BytesReady,
		MediaBytesTotal:   body.Media.BytesTotal,
		MediaDetail:       detail,
		DiskFreeBytes:     body.Health.DiskFreeBytes,
		TransfersActive:   body.Health.TransfersActive,
		AgentVersion:      body.Agent.Version,
		HubNow:            body.HubNow,
		ReportedAt:        now,
	}
	if err := sc.UpsertRuntime(rt); err != nil {
		writeError(w, http.StatusInternalServerError, "save runtime failed: "+err.Error())
		return
	}
	// pull-плеер онлайн: свежесть репорта = живость (пинг для него недоступен).
	if err := sc.SetPlayerStatus(id, model.PlayerOnline, &now); err != nil {
		slog.Warn("set player online failed", "player", id, "err", err)
	}

	// Кампании дня → active, если плеер подтвердил воспроизведение актуального плана.
	if body.Playing.Active && body.Playing.Date != "" && body.Plan.AppliedRevision != "" {
		if rev, ok := s.currentPlanRevision(sc, id); ok && rev == body.Plan.AppliedRevision {
			if ids, err := sc.CampaignIDsForPlayerDate(id, body.Playing.Date); err == nil && len(ids) > 0 {
				if err := sc.MarkCampaignsActive(ids); err != nil {
					slog.Warn("mark campaigns active from report failed", "player", id, "err", err)
				}
			}
		}
	}
	w.WriteHeader(http.StatusOK)
}

// currentPlanRevision — revision текущего бандла плеера (spec_7.2), как отдаёт /plan.
func (s *server) currentPlanRevision(sc *store.Scoped, playerID string) (string, bool) {
	cfg, err := s.d.Store.GetSettings()
	if err != nil {
		return "", false
	}
	b, err := sc.CompileBundle(playerID, s.d.Clock.Today(), cfg.PlanHorizonDays, cfg.PublicBaseURL)
	if err != nil {
		return "", false
	}
	return b.Revision, true
}

// runtimeView — рантайм плеера + производные поля для дашборда (spec_7.8 §6).
type runtimeView struct {
	model.PlayerRuntime
	Online          bool    `json:"online"`          // по свежести репорта
	AgeSec          int     `json:"ageSec"`          // возраст последнего репорта
	MediaPercent    int     `json:"mediaPercent"`    // ready/total файлов, %
	DownloadPercent float64 `json:"downloadPercent"` // байтовый % (spec_11; фолбэк на файловый)
}

func (s *server) pullOffline() time.Duration {
	if s.d.PullOffline > 0 {
		return s.d.PullOffline
	}
	return defaultPullOffline
}

func (s *server) toRuntimeView(rt model.PlayerRuntime, now time.Time) runtimeView {
	age := now.Sub(rt.ReportedAt)
	pct := 100
	if rt.MediaTotal > 0 {
		pct = rt.MediaReady * 100 / rt.MediaTotal
	}
	dl := float64(pct) // нет байтов (старый отчёт) → фолбэк на файловый %
	if rt.MediaBytesTotal > 0 {
		dl = float64(int(float64(rt.MediaBytesReady)/float64(rt.MediaBytesTotal)*1000+0.5)) / 10
	}
	if rt.MediaReady < rt.MediaTotal && dl > 99 {
		dl = 99 // не показываем 100%, пока не всё готово (идёт обработка)
	}
	return runtimeView{
		PlayerRuntime:   rt,
		Online:          age <= s.pullOffline(),
		AgeSec:          int(age.Seconds()),
		MediaPercent:    pct,
		DownloadPercent: dl,
	}
}

// listRuntime — GET /api/runtime: рантайм по всему pull-парку (для дашборда).
func (s *server) listRuntime(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	list, err := sc.ListRuntime()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list runtime failed")
		return
	}
	now := s.d.Clock.Now().UTC()
	out := make([]runtimeView, 0, len(list))
	for _, rt := range list {
		out = append(out, s.toRuntimeView(rt, now))
	}
	writeJSON(w, http.StatusOK, out)
}

// getPlayerRuntime — GET /api/players/{id}/runtime: рантайм одного плеера.
func (s *server) getPlayerRuntime(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	rt, ok, err := sc.GetRuntime(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "get runtime failed")
		return
	}
	if !ok {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "no runtime for player", nil)
		return
	}
	writeJSON(w, http.StatusOK, s.toRuntimeView(rt, s.d.Clock.Now().UTC()))
}
