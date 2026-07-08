package store

import (
	"ledcasthub/internal/model"
)

// CompilePlaylist собирает рекламный плейлист плеера на день (spec_6 §6):
// активные на date кампании (scheduled/active, start≤date≤end) → сортировка по
// позиции слота → CompiledItem с атрибуцией. Кампании без креатива/ассета
// пропускаются. date — "YYYY-MM-DD" (ISO-строки сравниваются лексикографически).
func (s *Store) CompilePlaylist(playerID, date string) (model.CompiledPlaylist, error) {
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
		       COALESCE(cr.fit,'cover')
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
			it                                          model.CompiledItem
			kind, overlayAsset                          string
			partnerName                                 string
			campaignID, campaignName, partnerID, contract string
		)
		if err := rows.Scan(&it.SlotPos, &campaignID, &campaignName, &partnerID, &partnerName, &contract,
			&it.CreativeID, &kind, &it.AssetID, &overlayAsset, &it.DurSec, &it.Fit); err != nil {
			return pl, err
		}
		if it.AssetID == "" {
			continue // кампания без креатива — нечего играть
		}
		it.Overlay, it.OverlayTarget = overlayFor(model.CreativeKind(kind), overlayAsset)
		it.PartnerID = partnerID
		it.ContractSlotID = contract
		it.CampaignID = campaignID
		it.CampaignName = campaignName
		it.PartnerName = partnerName
		pl.Items = append(pl.Items, it)
	}
	return pl, rows.Err()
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
