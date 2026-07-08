package store

import (
	"database/sql"
	"time"
)

// HubAsset — привязка манифестного sha (spec_7.2) к локальному ассету после
// ingest (spec_7.5 §3). Наличие строки помечает ассет как hub-управляемый.
type HubAsset struct {
	HubSHA256 string
	AssetID   string
	Name      string
	Size      int64
	AddedAt   string
}

// SaveHubAsset пишет/обновляет привязку sha→assetId (upsert по hub_sha256).
func (s *Store) SaveHubAsset(hubSHA, assetID, name string, size int64) error {
	_, err := s.db.Exec(`INSERT INTO hub_assets (hub_sha256, asset_id, name, size, added_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(hub_sha256) DO UPDATE SET
			asset_id=excluded.asset_id, name=excluded.name, size=excluded.size`,
		hubSHA, assetID, name, size, time.Now().UTC().Format(time.RFC3339))
	return err
}

// HubAssetID возвращает локальный assetId по манифестному sha; ok=false, если нет.
func (s *Store) HubAssetID(hubSHA string) (string, bool, error) {
	var id string
	err := s.db.QueryRow(`SELECT asset_id FROM hub_assets WHERE hub_sha256 = ?`, hubSHA).Scan(&id)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return id, true, nil
}

// ListHubAssets возвращает все hub-управляемые привязки.
func (s *Store) ListHubAssets() ([]HubAsset, error) {
	rows, err := s.db.Query(`SELECT hub_sha256, asset_id, COALESCE(name,''), COALESCE(size,0), added_at
		FROM hub_assets ORDER BY added_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HubAsset{}
	for rows.Next() {
		var h HubAsset
		if err := rows.Scan(&h.HubSHA256, &h.AssetID, &h.Name, &h.Size, &h.AddedAt); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// DeleteHubAsset снимает привязку (сам ассет/файлы удаляет вызывающий).
func (s *Store) DeleteHubAsset(hubSHA string) error {
	_, err := s.db.Exec(`DELETE FROM hub_assets WHERE hub_sha256 = ?`, hubSHA)
	return err
}

// AssetReferenced сообщает, используется ли ассет хоть в одном сохранённом
// плейлисте (как основной или оверлей) — защита GC (spec_7.5 §4.2).
func (s *Store) AssetReferenced(assetID string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(1) FROM playlist_items
		WHERE asset_id = ? OR overlay = ?`, assetID, assetID).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}
