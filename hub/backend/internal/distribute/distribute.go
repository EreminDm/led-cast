// Package distribute раскатывает собранный плейлист на плееры (spec_6 §8):
// compile → доставка медиа (spec_3 push) → PUT playlist (spec_2) → activate
// рекламной зоны (spec_4). Ведёт состояние раздачи по плееру.
package distribute

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"

	"ledcasthub/internal/model"
	"ledcasthub/internal/playerapi"
	"ledcasthub/internal/store"
)

// Distributor оркестрирует раздачу.
type Distributor struct {
	store    *store.Store
	mediaDir string
	logger   *slog.Logger
}

func New(st *store.Store, mediaDir string, logger *slog.Logger) *Distributor {
	return &Distributor{store: st, mediaDir: mediaDir, logger: logger}
}

// SyncPlayer раскатывает плейлист плеера на date. Обновляет и возвращает sync_state.
func (d *Distributor) SyncPlayer(ctx context.Context, playerID, date string) model.SyncState {
	fail := func(reason string) model.SyncState {
		st := model.SyncState{PlayerID: playerID, Day: date, Status: model.SyncFailed, Reason: reason}
		_ = d.store.SetSyncState(st)
		d.logger.Warn("sync failed", "player", playerID, "reason", reason)
		return st
	}

	p, err := d.store.GetPlayer(playerID)
	if err != nil {
		return fail("player not in registry")
	}
	// pull-плеер сам забирает план (spec_7.2): hub на него не ходит и не пишет
	// sync_state — раздача идёт через GET /plan + nudge (7.3).
	if p.Mode == model.PlayerModePull {
		return model.SyncState{PlayerID: playerID, Day: date, Status: model.SyncSkipped, Reason: "pull-режим (раздаётся через /plan)"}
	}
	_ = d.store.SetSyncState(model.SyncState{PlayerID: playerID, Day: date, Status: model.SyncSyncing})
	if p.BaseURL == "" {
		return fail("player has no baseURL")
	}
	cli := playerapi.New(p.BaseURL, p.APIToken)

	pl, err := d.store.CompilePlaylist(playerID, date)
	if err != nil {
		return fail("compile: " + err.Error())
	}

	// Рекламная зона: из реестра или автоопределение по kind==ad.
	adZone := p.AdZoneID
	if adZone == "" {
		if adZone, err = cli.AdZoneID(ctx); err != nil {
			return fail("resolve ad zone: " + err.Error())
		}
	}

	// Доставка медиа: уникальные hub-ассеты (основной + оверлей) → player asset ids.
	idmap := map[string]string{}
	ensure := func(hubAssetID string) error {
		if hubAssetID == "" {
			return nil
		}
		if _, done := idmap[hubAssetID]; done {
			return nil
		}
		if pid, found, err := d.store.PlayerAssetID(playerID, hubAssetID); err != nil {
			return err
		} else if found {
			idmap[hubAssetID] = pid
			return nil
		}
		a, err := d.store.GetAsset(hubAssetID)
		if err != nil {
			return fmt.Errorf("hub asset %s: %w", hubAssetID, err)
		}
		abs := filepath.Join(d.mediaDir, filepath.FromSlash(a.Path))
		pid, err := cli.PushAsset(ctx, abs, a.Name, a.SHA256, a.Size, a.Kind)
		if err != nil {
			return fmt.Errorf("push %s: %w", a.Name, err)
		}
		if err := d.store.SavePlayerAsset(playerID, hubAssetID, pid, a.SHA256); err != nil {
			return err
		}
		idmap[hubAssetID] = pid
		return nil
	}
	for _, it := range pl.Items {
		if err := ensure(it.AssetID); err != nil {
			return fail(err.Error())
		}
		if err := ensure(it.Overlay); err != nil {
			return fail(err.Error())
		}
	}

	// Сборка плеерного DTO с переназначенными asset id.
	dto := playerapi.PlaylistDTO{ID: model.CompiledPlaylistID, Loop: true, Items: []playerapi.PlaylistItemDTO{}}
	for _, it := range pl.Items {
		item := playerapi.PlaylistItemDTO{
			AssetID:        idmap[it.AssetID],
			DurSec:         it.DurSec,
			Fit:            it.Fit,
			OverlayTarget:  it.OverlayTarget,
			CreativeID:     it.CreativeID,
			PartnerID:      it.PartnerID,
			ContractSlotID: it.ContractSlotID,
		}
		if it.Overlay != "" {
			item.Overlay = idmap[it.Overlay]
		}
		dto.Items = append(dto.Items, item)
	}

	if err := cli.PutPlaylist(ctx, dto); err != nil {
		return fail("put playlist: " + err.Error())
	}
	if err := cli.ActivateZone(ctx, adZone, model.CompiledPlaylistID); err != nil {
		return fail("activate: " + err.Error())
	}

	// Кампании, чьи слоты доехали до экрана, переходят scheduled → active
	// (spec_6 §4.2: активна = расписание реально обновлено на экране).
	campaignIDs := []string{}
	seenCmp := map[string]bool{}
	for _, it := range pl.Items {
		if it.CampaignID != "" && !seenCmp[it.CampaignID] {
			seenCmp[it.CampaignID] = true
			campaignIDs = append(campaignIDs, it.CampaignID)
		}
	}
	if err := d.store.MarkCampaignsActive(campaignIDs); err != nil {
		d.logger.Warn("mark campaigns active failed", "err", err)
	}

	st := model.SyncState{PlayerID: playerID, Day: date, Status: model.SyncSynced, Items: len(pl.Items)}
	_ = d.store.SetSyncState(st)
	d.logger.Info("sync ok", "player", playerID, "date", date, "items", len(pl.Items), "zone", adZone)
	return st
}

// SyncAll раскатывает всех плееров реестра на date.
// Перед раздачей переводит истёкшие active-кампании в completed (spec_6 §4.2).
func (d *Distributor) SyncAll(ctx context.Context, date string) []model.SyncState {
	if err := d.store.MarkCampaignsCompleted(date); err != nil {
		d.logger.Warn("sync all: mark completed failed", "err", err)
	}
	players, err := d.store.ListPlayers()
	if err != nil {
		d.logger.Warn("sync all: list players failed", "err", err)
		return nil
	}
	out := make([]model.SyncState, 0, len(players))
	for _, p := range players {
		if p.Mode == model.PlayerModePull {
			continue // pull-плеер сам забирает план (spec_7.2); push-раздача его не трогает
		}
		out = append(out, d.SyncPlayer(ctx, p.ID, date))
	}
	return out
}

// SyncPlayers раскатывает подмножество плееров (триггер по изменению кампании).
func (d *Distributor) SyncPlayers(ctx context.Context, playerIDs []string, date string) {
	for _, id := range playerIDs {
		d.SyncPlayer(ctx, id, date)
	}
}
