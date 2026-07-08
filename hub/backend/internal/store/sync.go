package store

import (
	"database/sql"
	"time"

	"ledcasthub/internal/model"
)

// --- Соответствие hub-ассет → player-ассет (spec_6 §8) ---

// PlayerAssetID возвращает asset_id на плеере для hub-ассета (если уже пушили).
func (s *Store) PlayerAssetID(playerID, hubAssetID string) (string, bool, error) {
	var pid string
	err := s.db.QueryRow(`SELECT player_asset_id FROM player_assets
		WHERE player_id = ? AND hub_asset_id = ?`, playerID, hubAssetID).Scan(&pid)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return pid, true, nil
}

// SavePlayerAsset запоминает соответствие после успешного push+ingest.
func (s *Store) SavePlayerAsset(playerID, hubAssetID, playerAssetID, sha string) error {
	_, err := s.db.Exec(`INSERT INTO player_assets (player_id, hub_asset_id, player_asset_id, sha256)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(player_id, hub_asset_id) DO UPDATE SET
			player_asset_id=excluded.player_asset_id, sha256=excluded.sha256`,
		playerID, hubAssetID, playerAssetID, sha)
	return err
}

// --- Состояние раздачи (spec_6 §8) ---

// SetSyncState создаёт/обновляет запись состояния раздачи (upsert по player_id).
func (s *Store) SetSyncState(st model.SyncState) error {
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
func (s *Store) GetSyncState(playerID string) (model.SyncState, error) {
	row := s.db.QueryRow(`SELECT player_id, day, status, reason, items, updated_at
		FROM sync_state WHERE player_id = ?`, playerID)
	return scanSyncState(row)
}

// ListSyncStates возвращает состояния раздачи по всем плеерам.
func (s *Store) ListSyncStates() ([]model.SyncState, error) {
	rows, err := s.db.Query(`SELECT player_id, day, status, reason, items, updated_at FROM sync_state`)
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
