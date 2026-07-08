package api

import (
	"ledcasthub/internal/hubclock"
	"ledcasthub/internal/model"
	"ledcasthub/internal/notify"
	"ledcasthub/internal/store"
)

// PlanNudgeSource реализует notify.PlanSource (spec_7.3 §4): revision текущего
// плана pull-плеера считается тем же CompileBundle, что и эндпоинт /plan
// (spec_7.2) — так nudge и бандл несут одинаковую revision (критерий 4).
type PlanNudgeSource struct {
	store *store.Store
	clock *hubclock.Clock
}

// NewPlanNudgeSource собирает источник revision для nudge-слоя.
func NewPlanNudgeSource(st *store.Store, clock *hubclock.Clock) PlanNudgeSource {
	return PlanNudgeSource{store: st, clock: clock}
}

// PullPlayerRevision — revision плана pull-плеера; ok=false для push/несуществующих
// плееров и при ошибке сборки.
func (p PlanNudgeSource) PullPlayerRevision(id string) (string, bool) {
	pl, err := p.store.GetPlayer(id)
	if err != nil || pl.Mode != model.PlayerModePull {
		return "", false
	}
	cfg, err := p.store.GetSettings()
	if err != nil {
		return "", false
	}
	b, err := p.store.CompileBundle(id, p.clock.Today(), cfg.PlanHorizonDays, cfg.PublicBaseURL)
	if err != nil {
		return "", false
	}
	return b.Revision, true
}

// PullPlayerIDs — id всех pull-плееров реестра (для NudgeFleet).
func (p PlanNudgeSource) PullPlayerIDs() []string {
	players, err := p.store.ListPlayers()
	if err != nil {
		return nil
	}
	ids := make([]string, 0, len(players))
	for _, pl := range players {
		if pl.Mode == model.PlayerModePull {
			ids = append(ids, pl.ID)
		}
	}
	return ids
}

var _ notify.PlanSource = PlanNudgeSource{}
