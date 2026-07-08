package dayrotation

import (
	"log/slog"

	"ledcast/internal/model"
	"ledcast/internal/state"
	"ledcast/internal/store"
	"ledcast/internal/ws"
)

// LiveActivator активирует рекламную зону через существующий локальный путь
// spec_4: SavePlaylist → SetZonePlaylist → State.Reload → Hub.SendZonePlaylist
// (тот же, что api.bindZonePlaylist, но без HTTP к себе).
type LiveActivator struct {
	store    *store.Store
	state    *state.State
	hub      *ws.Hub
	override string // --hub-ad-zone; пусто = автоопределение по kind==ad
	log      *slog.Logger
}

// NewLiveActivator собирает активатор.
func NewLiveActivator(st *store.Store, sc *state.State, hub *ws.Hub, override string, log *slog.Logger) *LiveActivator {
	if log == nil {
		log = slog.Default()
	}
	return &LiveActivator{store: st, state: sc, hub: hub, override: override, log: log}
}

// AdZoneID — id рекламной зоны активной композиции: override (если существует)
// иначе первая zone с kind==ad; "" если нет.
func (a *LiveActivator) AdZoneID() string {
	zones := a.state.Composition().Zones
	if a.override != "" {
		for _, z := range zones {
			if z.ID == a.override {
				return a.override
			}
		}
		return "" // указанной зоны нет в композиции
	}
	for _, z := range zones {
		if z.Kind == model.ZoneAd {
			return z.ID
		}
	}
	return ""
}

// Activate сохраняет плейлист, привязывает к зоне, перечитывает state и рассылает.
func (a *LiveActivator) Activate(zoneID string, pl model.Playlist) error {
	if err := a.store.SavePlaylist(pl); err != nil {
		return err
	}
	if err := a.store.SetZonePlaylist(zoneID, pl.ID); err != nil {
		return err
	}
	if err := a.state.Reload(); err != nil {
		return err
	}
	a.hub.SendZonePlaylist(zoneID, pl)
	return nil
}

// Deactivate снимает плейлист с зоны — рендерер фейдит её в чёрное (spec_4 §3.3).
func (a *LiveActivator) Deactivate(zoneID string) error {
	if err := a.store.SetZonePlaylist(zoneID, ""); err != nil {
		return err
	}
	if err := a.state.Reload(); err != nil {
		return err
	}
	a.hub.SendZonePlaylist(zoneID, model.Playlist{Items: []model.PlaylistItem{}})
	return nil
}
