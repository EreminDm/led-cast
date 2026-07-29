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
//
// Тенант выводится из строки плеера, как и на плеерных путях (spec_18 §2.4):
// сюда приходит id экрана, а не запрос пользователя.
func (p PlanNudgeSource) PullPlayerRevision(id string) (string, bool) {
	tenant, err := p.store.TenantOfPlayer(id)
	if err != nil {
		return "", false
	}
	sc := p.store.For(tenant)
	pl, err := sc.GetPlayer(id)
	if err != nil || pl.Mode != model.PlayerModePull {
		return "", false
	}
	cfg, err := p.store.GetSettings()
	if err != nil {
		return "", false
	}
	b, err := sc.CompileBundle(id, p.clock.Today(), cfg.PlanHorizonDays, cfg.PublicBaseURL)
	if err != nil {
		return "", false
	}
	return b.Revision, true
}

// PullPlayerIDsFor — id pull-плееров КЛИЕНТА (для NudgeTenant).
//
// Раньше это был PullPlayerIDs() по всему реестру, и на нём держался
// NudgeFleet — канал, уходивший мимо всякой изоляции (spec_18 §6.6.1). Одна
// кнопка «Раздать» у клиента A будила все экраны клиента B: утечки данных нет,
// но есть разбег нагрузки и чужая активность, видимая в админке B.
func (p PlanNudgeSource) PullPlayerIDsFor(tenant string) []string {
	players, err := p.store.For(tenant).ListPlayers()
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

// TenantOfPlayer — клиент-владелец экрана; пусто, если экран неизвестен.
// Нужен нотификатору, чтобы собрать subject с сегментом клиента (§6.6.2).
func (p PlanNudgeSource) TenantOfPlayer(id string) string {
	tenant, err := p.store.TenantOfPlayer(id)
	if err != nil {
		return ""
	}
	return tenant
}

var _ notify.PlanSource = PlanNudgeSource{}
