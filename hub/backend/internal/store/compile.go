package store

import (
	"encoding/json"

	"ledcasthub/internal/model"
)

// CompilePlaylist собирает рекламный плейлист плеера на день (spec_6 §6):
// активные на date кампании (scheduled/active, start≤date≤end) → сортировка по
// позиции слота → CompiledItem с атрибуцией. Кампании без креатива/ассета
// пропускаются. date — "YYYY-MM-DD" (ISO-строки сравниваются лексикографически).
func (s *Store) compilePlaylist(tenant, playerID, date string) (model.CompiledPlaylist, error) {
	pl := model.CompiledPlaylist{
		ID:       model.CompiledPlaylistID,
		PlayerID: playerID,
		Date:     date,
		Loop:     true,
		Items:    []model.CompiledItem{},
	}
	// Посуточные брони: слот берётся по t.day = date (ревизия 2).
	// dur_sec креатива 0 → наследуется от ассета (spec_6 §4.3/§4.5).
	rows, err := s.db.Query(`
		SELECT t.slot_pos, c.id, c.name, c.partner_id, COALESCE(p.name,''), c.contract_slot_id,
		       COALESCE(cr.id,''), COALESCE(cr.kind,''), COALESCE(cr.asset_id,''),
		       COALESCE(cr.overlay_asset_id,''),
		       CASE WHEN COALESCE(cr.dur_sec,0) > 0 THEN cr.dur_sec ELSE COALESCE(a.dur_sec,0) END,
		       COALESCE(cr.fit,'cover'), COALESCE(cr.base_json,''), COALESCE(cr.alpha_json,'')
		FROM campaign_targets t
		JOIN campaigns c ON c.id = t.campaign_id
		LEFT JOIN partners p ON p.id = c.partner_id
		LEFT JOIN creatives cr ON cr.campaign_id = c.id
		LEFT JOIN assets a ON a.id = cr.asset_id
		WHERE t.player_id = ? AND t.day = ?
		  AND c.status IN ('scheduled','active')
		ORDER BY t.slot_pos`, playerID, date)
	if err != nil {
		return pl, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			it                                            model.CompiledItem
			kind, overlayAsset, baseJSON, alphaJSON       string
			partnerName                                   string
			campaignID, campaignName, partnerID, contract string
		)
		if err := rows.Scan(&it.SlotPos, &campaignID, &campaignName, &partnerID, &partnerName, &contract,
			&it.CreativeID, &kind, &it.AssetID, &overlayAsset, &it.DurSec, &it.Fit, &baseJSON, &alphaJSON); err != nil {
			return pl, err
		}
		if it.AssetID == "" {
			continue // кампания без креатива — нечего играть
		}
		// Legacy-поля (зеркало Base[0]/Alpha[0]) — для push-пути и фолбэка (§8.3).
		it.Overlay, it.OverlayTarget = overlayFor(model.CreativeKind(kind), overlayAsset)
		// v2 (spec_13 §8): восстанавливаем креатив из JSON-колонок и раскладываем в
		// версии базы + альфа-слои. Legacy-строка (base_json пуст) → синтез из
		// legacy-полей через NormalizeCreative (§13).
		cr := model.Creative{
			ID: it.CreativeID, Kind: model.CreativeKind(kind),
			AssetID: it.AssetID, OverlayAssetID: overlayAsset,
		}
		if baseJSON != "" {
			if err := json.Unmarshal([]byte(baseJSON), &cr.Base); err != nil {
				return pl, err
			}
		}
		if alphaJSON != "" {
			if err := json.Unmarshal([]byte(alphaJSON), &cr.Alpha); err != nil {
				return pl, err
			}
		}
		model.NormalizeCreative(&cr)
		it.BaseVersions = compiledBaseVersions(cr.Base)
		it.Alpha = compiledAlphaLayers(cr.Alpha)
		it.PartnerID = partnerID
		it.ContractSlotID = contract
		it.CampaignID = campaignID
		it.CampaignName = campaignName
		it.PartnerName = partnerName
		pl.Items = append(pl.Items, it)
	}
	return pl, rows.Err()
}

// compiledBaseVersions раскладывает версии базы в скомпилированные (spec_13 §8,
// spec_15 §5): непустые assetId в порядке ротации + опциональный виджет версии
// (ассеты слотов резолвятся в sha в бандле). Версии с пустым assetId пропускаются.
func compiledBaseVersions(vs []model.CreativeVersion) []model.CompiledBaseVersion {
	if len(vs) == 0 {
		return nil
	}
	out := make([]model.CompiledBaseVersion, 0, len(vs))
	for _, v := range vs {
		if v.AssetID == "" {
			continue
		}
		out = append(out, model.CompiledBaseVersion{AssetID: v.AssetID, Widget: v.Widget})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// versionAssetIDs выбирает непустые assetId версий в порядке ротации (spec_13 §5).
func versionAssetIDs(vs []model.CreativeVersion) []string {
	if len(vs) == 0 {
		return nil
	}
	out := make([]string, 0, len(vs))
	for _, v := range vs {
		if v.AssetID != "" {
			out = append(out, v.AssetID)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// compiledAlphaLayers раскладывает альфа-слои креатива в скомпилированные слои
// (spec_13 §8): только local-слои с ≥1 версией; api-слои (§7) и пустые пропускаются.
func compiledAlphaLayers(layers []model.AlphaLayer) []model.CompiledAlpha {
	var out []model.CompiledAlpha
	for _, l := range layers {
		if l.Source != model.AlphaSourceLocal {
			continue // api-слой — в план не попадает (spec_13 §7)
		}
		ids := versionAssetIDs(l.Versions)
		if len(ids) == 0 {
			continue
		}
		out = append(out, model.CompiledAlpha{
			Placement: string(l.Placement),
			Regions:   l.Regions,
			Versions:  ids,
		})
	}
	return out
}

// overlayFor маппит тип креатива в overlay-поля слота (spec_6 §4.3).
func overlayFor(kind model.CreativeKind, overlayAsset string) (overlay, target string) {
	switch kind {
	case model.CreativeAlphaOverlay:
		return overlayAsset, "ad_overlay"
	case model.CreativeAlphaFullscreen:
		return overlayAsset, "fullscreen"
	default: // standard
		return "", ""
	}
}
