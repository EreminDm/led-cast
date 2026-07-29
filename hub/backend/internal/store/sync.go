package store

import (
	"database/sql"
	"time"

	"ledcasthub/internal/model"
)

// playersOfTenant — подзапрос-фильтр для дочерних таблиц.
//
// sync_state, player_runtime, player_assets и campaign_targets колонки
// tenant_id не имеют по решению spec_18 §11.1: они висят на владельце через
// player_id и достаются только через уже отфильтрованного родителя.
// Дублировать тенанта туда — значит завести второй источник истины, который
// однажды разъедется.
const playersOfTenant = `(SELECT id FROM players WHERE tenant_id = ?)`

// assertOwnsPlayer отказывает, если экран принадлежит другому клиенту.
//
// Нужен там, где запись идёт в дочернюю таблицу: подзапросом в INSERT это не
// выражается, а писать в чужую строку нельзя.
func (s *Store) assertOwnsPlayer(tenant, playerID string) error {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM players WHERE id = ? AND tenant_id = ?`,
		playerID, tenant).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// --- Соответствие hub-ассет → player-ассет (spec_6 §8) ---

// PlayerAssetID возвращает asset_id на плеере для hub-ассета (если уже пушили).
func (s *Store) playerAssetID(tenant, playerID, hubAssetID string) (string, bool, error) {
	var pid string
	err := s.db.QueryRow(`SELECT player_asset_id FROM player_assets
		WHERE player_id = ? AND hub_asset_id = ?
		  AND player_id IN `+playersOfTenant, playerID, hubAssetID, tenant).Scan(&pid)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return pid, true, nil
}

// SavePlayerAsset запоминает соответствие после успешного push+ingest.
func (s *Store) savePlayerAsset(tenant, playerID, hubAssetID, playerAssetID, sha string) error {
	if err := s.assertOwnsPlayer(tenant, playerID); err != nil {
		return err
	}
	_, err := s.db.Exec(`INSERT INTO player_assets (player_id, hub_asset_id, player_asset_id, sha256)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(player_id, hub_asset_id) DO UPDATE SET
			player_asset_id=excluded.player_asset_id, sha256=excluded.sha256`,
		playerID, hubAssetID, playerAssetID, sha)
	return err
}

// --- Состояние раздачи (spec_6 §8) ---

// SetSyncState создаёт/обновляет запись состояния раздачи (upsert по player_id).
func (s *Store) setSyncState(tenant string, st model.SyncState) error {
	if err := s.assertOwnsPlayer(tenant, st.PlayerID); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`INSERT INTO sync_state (player_id, day, status, reason, items, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(player_id) DO UPDATE SET
			day=excluded.day, status=excluded.status, reason=excluded.reason,
			items=excluded.items, updated_at=excluded.updated_at`,
		st.PlayerID, st.Day, st.Status, st.Reason, st.Items, now)
	return err
}

// GetSyncState читает последнее состояние раздачи плеера; sql.ErrNoRows если нет.
func (s *Store) getSyncState(tenant, playerID string) (model.SyncState, error) {
	row := s.db.QueryRow(`SELECT player_id, day, status, reason, items, updated_at
		FROM sync_state WHERE player_id = ? AND player_id IN `+playersOfTenant, playerID, tenant)
	return scanSyncState(row)
}

// listSyncStates возвращает состояния раздачи по экранам клиента.
func (s *Store) listSyncStates(tenant string) ([]model.SyncState, error) {
	rows, err := s.db.Query(`SELECT player_id, day, status, reason, items, updated_at
		FROM sync_state WHERE player_id IN `+playersOfTenant, tenant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.SyncState{}
	for rows.Next() {
		st, err := scanSyncState(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// scanSyncState считывает одну строку sync_state из *sql.Row или *sql.Rows.
func scanSyncState(sc scanner) (model.SyncState, error) {
	var st model.SyncState
	var updated string
	if err := sc.Scan(&st.PlayerID, &st.Day, &st.Status, &st.Reason, &st.Items, &updated); err != nil {
		return st, err
	}
	st.UpdatedAt = parseTimePtr(updated)
	return st, nil
}
