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
//
// Хранилища в себе НЕ держит: область видимости приезжает параметром на каждый
// вызов (spec_18 §6.2). Иначе распределитель стал бы дырой в изоляции — один
// объект на весь процесс, видящий весь парк независимо от того, кто нажал
// кнопку.
type Distributor struct {
	mediaDir string
	logger   *slog.Logger
}

func New(mediaDir string, logger *slog.Logger) *Distributor {
	return &Distributor{mediaDir: mediaDir, logger: logger}
}

// SyncPlayer раскатывает плейлист плеера на date. Обновляет и возвращает sync_state.
func (d *Distributor) SyncPlayer(ctx context.Context, sc *store.Scoped, playerID, date string) model.SyncState {
	fail := func(reason string) model.SyncState {
		st := model.SyncState{PlayerID: playerID, Day: date, Status: model.SyncFailed, Reason: reason}
		_ = sc.SetSyncState(st)
		d.logger.Warn("sync failed", "player", playerID, "reason", reason)
		return st
	}

	p, err := sc.GetPlayer(playerID)
	if err != nil {
		return fail("player not in registry")
	}
	// pull-плеер сам забирает план (spec_7.2): hub на него не ходит и не пишет
	// sync_state — раздача идёт через GET /plan + nudge (7.3).
	if p.Mode == model.PlayerModePull {
		return model.SyncState{PlayerID: playerID, Day: date, Status: model.SyncSkipped, Reason: "pull-режим (раздаётся через /plan)"}
	}
	_ = sc.SetSyncState(model.SyncState{PlayerID: playerID, Day: date, Status: model.SyncSyncing})
	if p.BaseURL == "" {
		return fail("player has no baseURL")
	}
	cli := playerapi.New(p.BaseURL, p.APIToken)

	pl, err := sc.CompilePlaylist(playerID, date)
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
		if pid, found, err := sc.PlayerAssetID(playerID, hubAssetID); err != nil {
			return err
		} else if found {
			idmap[hubAssetID] = pid
			return nil
		}
		a, err := sc.GetAsset(hubAssetID)
		if err != nil {
			return fmt.Errorf("hub asset %s: %w", hubAssetID, err)
		}
		abs := filepath.Join(d.mediaDir, filepath.FromSlash(a.Path))
		pid, err := cli.PushAsset(ctx, abs, a.Name, a.SHA256, a.Size, a.Kind)
		if err != nil {
			return fmt.Errorf("push %s: %w", a.Name, err)
		}
		if err := sc.SavePlayerAsset(playerID, hubAssetID, pid, a.SHA256); err != nil {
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
		// Креатив v2 (spec_13 §8.2): доставляем ВСЕ версии базы и local-альфа-слоёв,
		// а не только legacy-зеркало Base[0]/Alpha[0]. spec_15 §5: плюс ассеты окон
		// виджета каждой версии.
		for _, v := range it.BaseVersions {
			if err := ensure(v.AssetID); err != nil {
				return fail(err.Error())
			}
			for _, id := range widgetAssetIDs(v.Widget) {
				if err := ensure(id); err != nil {
					return fail(err.Error())
				}
			}
		}
		for _, l := range it.Alpha {
			for _, id := range l.Versions {
				if err := ensure(id); err != nil {
					return fail(err.Error())
				}
			}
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
		// v2 (spec_13 §9): версии базы + альфа-слои по player asset_id (ремап через idmap).
		// spec_15 §5: виджет версии ремапится вместе с ассетами окон.
		item.BaseVersions = mapBaseVersions(idmap, it.BaseVersions)
		for _, l := range it.Alpha {
			item.Alpha = append(item.Alpha, playerapi.PlaylistAlphaDTO{
				Placement: l.Placement,
				Regions:   toQuadDTOs(l.Regions),
				Versions:  mapIDs(idmap, l.Versions),
			})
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
	if err := sc.MarkCampaignsActive(campaignIDs); err != nil {
		d.logger.Warn("mark campaigns active failed", "err", err)
	}

	st := model.SyncState{PlayerID: playerID, Day: date, Status: model.SyncSynced, Items: len(pl.Items)}
	_ = sc.SetSyncState(st)
	d.logger.Info("sync ok", "player", playerID, "date", date, "items", len(pl.Items), "zone", adZone)
	return st
}

// mapIDs переводит hub asset id версий в player asset id через карту доставки;
// уже гарантированно доставленные (ensure) присутствуют. Пустые/недоставленные пропускает.
func mapIDs(idmap map[string]string, hubIDs []string) []string {
	if len(hubIDs) == 0 {
		return nil
	}
	out := make([]string, 0, len(hubIDs))
	for _, id := range hubIDs {
		if pid := idmap[id]; pid != "" {
			out = append(out, pid)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// widgetAssetIDs — hub asset ID всех окон/порогов виджета версии (spec_14/15 §5) для
// доставки push-путём; nil-виджет/неизвестный тип → пусто.
func widgetAssetIDs(w *model.Widget) []string {
	if w == nil {
		return nil
	}
	var out []string
	if w.Type == model.WidgetTimeOfDay && w.TimeOfDay != nil {
		for _, s := range w.TimeOfDay.Slots {
			if s.AssetID != "" {
				out = append(out, s.AssetID)
			}
		}
	}
	if w.Type == model.WidgetTemperature && w.Temperature != nil {
		for _, t := range w.Temperature.Thresholds {
			if t.AssetID != "" {
				out = append(out, t.AssetID)
			}
		}
	}
	return out
}

// mapBaseVersions ремапит версии базы в player asset_id (spec_13 §9, spec_15 §5):
// база + виджет с ассетами окон. Версии без доставленного ассета выпадают; окна с
// недоставленным ассетом выпадают (плеер в это время играет базу).
func mapBaseVersions(idmap map[string]string, vs []model.CompiledBaseVersion) []playerapi.BaseVersionDTO {
	if len(vs) == 0 {
		return nil
	}
	out := make([]playerapi.BaseVersionDTO, 0, len(vs))
	for _, v := range vs {
		pid := idmap[v.AssetID]
		if pid == "" {
			continue
		}
		out = append(out, playerapi.BaseVersionDTO{AssetID: pid, Widget: mapWidget(idmap, v.Widget)})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// mapWidget ремапит виджет версии в player asset_id (spec_14/15 §5). Окна/пороги с
// недоставленным ассетом выпадают; виджет без слотов → nil.
func mapWidget(idmap map[string]string, w *model.Widget) *playerapi.WidgetDTO {
	if w == nil {
		return nil
	}
	switch w.Type {
	case model.WidgetTimeOfDay:
		if w.TimeOfDay == nil {
			return nil
		}
		var slots []playerapi.TimeSlotDTO
		for _, s := range w.TimeOfDay.Slots {
			pid := idmap[s.AssetID]
			if pid == "" {
				continue
			}
			slots = append(slots, playerapi.TimeSlotDTO{FromMin: s.FromMin, ToMin: s.ToMin, AssetID: pid, Label: s.Label})
		}
		if len(slots) == 0 {
			return nil
		}
		return &playerapi.WidgetDTO{Type: string(w.Type), TimeOfDay: &playerapi.TimeOfDayWidgetDTO{Slots: slots}}
	case model.WidgetTemperature:
		if w.Temperature == nil {
			return nil
		}
		var ths []playerapi.TempThresholdDTO
		for _, t := range w.Temperature.Thresholds {
			pid := idmap[t.AssetID]
			if pid == "" {
				continue
			}
			ths = append(ths, playerapi.TempThresholdDTO{AtOrAboveC: t.AtOrAboveC, AssetID: pid, Label: t.Label})
		}
		if len(ths) == 0 {
			return nil
		}
		return &playerapi.WidgetDTO{Type: string(w.Type), Temperature: &playerapi.TemperatureWidgetDTO{
			CitySource:    w.Temperature.CitySource,
			FixedCity:     w.Temperature.FixedCity,
			Thresholds:    ths,
			StaleAfterMin: w.Temperature.EffectiveStaleAfterMin(),
			HysteresisC:   w.Temperature.HysteresisC,
		}}
	default:
		return nil
	}
}

// toQuadDTOs переводит области альфы (px панели) в DTO плеера (spec_13 §6.2).
func toQuadDTOs(qs []model.Quad) []playerapi.QuadDTO {
	if len(qs) == 0 {
		return nil
	}
	out := make([]playerapi.QuadDTO, len(qs))
	for i, q := range qs {
		out[i] = playerapi.QuadDTO{
			TL: playerapi.PointDTO{X: q.TL.X, Y: q.TL.Y},
			TR: playerapi.PointDTO{X: q.TR.X, Y: q.TR.Y},
			BR: playerapi.PointDTO{X: q.BR.X, Y: q.BR.Y},
			BL: playerapi.PointDTO{X: q.BL.X, Y: q.BL.Y},
		}
	}
	return out
}

// SyncAll раскатывает парк КЛИЕНТА на date.
// Перед раздачей переводит истёкшие active-кампании в completed (spec_6 §4.2).
//
// Именно парк клиента, а не весь физический парк (spec_18 §6.6.1): кнопки,
// действующей на все экраны хаба, у клиента не существует ни при какой роли.
func (d *Distributor) SyncAll(ctx context.Context, sc *store.Scoped, date string) []model.SyncState {
	if err := sc.MarkCampaignsCompleted(date); err != nil {
		d.logger.Warn("sync all: mark completed failed", "err", err)
	}
	players, err := sc.ListPlayers()
	if err != nil {
		d.logger.Warn("sync all: list players failed", "err", err)
		return nil
	}
	out := make([]model.SyncState, 0, len(players))
	for _, p := range players {
		if p.Mode == model.PlayerModePull {
			continue // pull-плеер сам забирает план (spec_7.2); push-раздача его не трогает
		}
		out = append(out, d.SyncPlayer(ctx, sc, p.ID, date))
	}
	return out
}

// SyncPlayers раскатывает подмножество плееров (триггер по изменению кампании).
func (d *Distributor) SyncPlayers(ctx context.Context, sc *store.Scoped, playerIDs []string, date string) {
	for _, id := range playerIDs {
		d.SyncPlayer(ctx, sc, id, date)
	}
}
