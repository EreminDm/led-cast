package store

import (
	"database/sql"
	"time"

	"ledcasthub/internal/model"
)

// UpsertRuntime сохраняет последний снапшот-репорт плеера (spec_7.8, upsert по
// player_id). reported_at — момент приёма hub'ом.
func (s *Store) upsertRuntime(tenant string, rt model.PlayerRuntime) error {
	if err := s.assertOwnsPlayer(tenant, rt.PlayerID); err != nil {
		return err
	}
	_, err := s.db.Exec(`INSERT INTO player_runtime
		(player_id, applied_revision, playing_date, playing_playlist, playing_items, playing_active,
		 current_creative_id, media_ready, media_total, media_bytes_ready, media_bytes_total, media_detail,
		 disk_free_bytes, transfers_active, agent_version, hub_now, reported_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(player_id) DO UPDATE SET
			applied_revision=excluded.applied_revision, playing_date=excluded.playing_date,
			playing_playlist=excluded.playing_playlist, playing_items=excluded.playing_items,
			playing_active=excluded.playing_active, current_creative_id=excluded.current_creative_id,
			media_ready=excluded.media_ready, media_total=excluded.media_total,
			media_bytes_ready=excluded.media_bytes_ready, media_bytes_total=excluded.media_bytes_total,
			media_detail=excluded.media_detail,
			disk_free_bytes=excluded.disk_free_bytes, transfers_active=excluded.transfers_active,
			agent_version=excluded.agent_version, hub_now=excluded.hub_now, reported_at=excluded.reported_at`,
		rt.PlayerID, rt.AppliedRevision, rt.PlayingDate, rt.PlayingPlaylist, rt.PlayingItems, boolToInt(rt.PlayingActive),
		rt.CurrentCreativeID, rt.MediaReady, rt.MediaTotal, rt.MediaBytesReady, rt.MediaBytesTotal, rt.MediaDetail,
		rt.DiskFreeBytes, rt.TransfersActive, rt.AgentVersion, rt.HubNow, rt.ReportedAt.UTC().Format(time.RFC3339))
	return err
}

// GetRuntime читает снапшот плеера; ok=false, если репортов ещё не было.
func (s *Store) getRuntime(tenant, playerID string) (model.PlayerRuntime, bool, error) {
	row := s.db.QueryRow(`SELECT player_id, COALESCE(applied_revision,''), COALESCE(playing_date,''),
		COALESCE(playing_playlist,''), COALESCE(playing_items,0), COALESCE(playing_active,0),
		COALESCE(current_creative_id,''), COALESCE(media_ready,0), COALESCE(media_total,0),
		COALESCE(media_bytes_ready,0), COALESCE(media_bytes_total,0), COALESCE(media_detail,''),
		COALESCE(disk_free_bytes,0), COALESCE(transfers_active,0), COALESCE(agent_version,''),
		COALESCE(hub_now,''), reported_at FROM player_runtime
		WHERE player_id = ? AND player_id IN `+playersOfTenant, playerID, tenant)
	rt, err := scanRuntime(row)
	if err == sql.ErrNoRows {
		return model.PlayerRuntime{}, false, nil
	}
	if err != nil {
		return model.PlayerRuntime{}, false, err
	}
	return rt, true, nil
}

// listRuntime возвращает снапшоты по парку клиента.
func (s *Store) listRuntime(tenant string) ([]model.PlayerRuntime, error) {
	rows, err := s.db.Query(`SELECT player_id, COALESCE(applied_revision,''), COALESCE(playing_date,''),
		COALESCE(playing_playlist,''), COALESCE(playing_items,0), COALESCE(playing_active,0),
		COALESCE(current_creative_id,''), COALESCE(media_ready,0), COALESCE(media_total,0),
		COALESCE(media_bytes_ready,0), COALESCE(media_bytes_total,0), COALESCE(media_detail,''),
		COALESCE(disk_free_bytes,0), COALESCE(transfers_active,0), COALESCE(agent_version,''),
		COALESCE(hub_now,''), reported_at FROM player_runtime
		WHERE player_id IN `+playersOfTenant, tenant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.PlayerRuntime{}
	for rows.Next() {
		rt, err := scanRuntime(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rt)
	}
	return out, rows.Err()
}

// CampaignIDsForPlayerDate — id кампаний, таргетящих плеер на дату (для перехода
// scheduled→active по репорту, spec_7.8 §4).
func (s *Store) campaignIDsForPlayerDate(tenant, playerID, date string) ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT campaign_id FROM campaign_targets
		WHERE player_id = ? AND day = ? AND player_id IN `+playersOfTenant, playerID, date, tenant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func scanRuntime(sc scanner) (model.PlayerRuntime, error) {
	var rt model.PlayerRuntime
	var active int
	var reported string
	if err := sc.Scan(&rt.PlayerID, &rt.AppliedRevision, &rt.PlayingDate, &rt.PlayingPlaylist,
		&rt.PlayingItems, &active, &rt.CurrentCreativeID, &rt.MediaReady, &rt.MediaTotal,
		&rt.MediaBytesReady, &rt.MediaBytesTotal, &rt.MediaDetail,
		&rt.DiskFreeBytes, &rt.TransfersActive, &rt.AgentVersion, &rt.HubNow, &reported); err != nil {
		return rt, err
	}
	rt.PlayingActive = active != 0
	if t, err := time.Parse(time.RFC3339, reported); err == nil {
		rt.ReportedAt = t
	}
	return rt, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
