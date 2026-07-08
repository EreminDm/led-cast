package store

import (
	"database/sql"
	"time"

	"ledcast/internal/model"
)

// --- Transfers (spec_3 §5) ---

// CreateTransfer вставляет новую запись передачи.
func (s *Store) CreateTransfer(t model.Transfer) error {
	now := time.Now().UTC().Format(time.RFC3339)
	if t.CreatedAt.IsZero() {
		t.CreatedAt, _ = time.Parse(time.RFC3339, now)
	}
	_, err := s.db.Exec(`INSERT INTO transfers
		(id, name, size, sha256, chunk_size, mode, source_url, kind, received, status, reason, asset_id, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.ID, t.Name, t.Size, t.SHA256, t.ChunkSize, t.Mode, nullStr(t.SourceURL), nullStr(t.Kind),
		t.Received, t.Status, nullStr(t.Reason), nullStr(t.AssetID), now, now)
	return err
}

// GetTransfer читает передачу по id.
func (s *Store) GetTransfer(id string) (model.Transfer, error) {
	row := s.db.QueryRow(`SELECT id, name, size, sha256, chunk_size, mode,
		COALESCE(source_url,''), COALESCE(kind,''), received, status,
		COALESCE(reason,''), COALESCE(asset_id,''), created_at, updated_at
		FROM transfers WHERE id = ?`, id)
	return scanTransfer(row)
}

// ListTransfers возвращает все передачи (новые сверху).
func (s *Store) ListTransfers() ([]model.Transfer, error) {
	rows, err := s.db.Query(`SELECT id, name, size, sha256, chunk_size, mode,
		COALESCE(source_url,''), COALESCE(kind,''), received, status,
		COALESCE(reason,''), COALESCE(asset_id,''), created_at, updated_at
		FROM transfers ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Transfer{}
	for rows.Next() {
		t, err := scanTransfer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ResumableTransfers — незавершённые передачи для возобновления при старте.
func (s *Store) ResumableTransfers() ([]model.Transfer, error) {
	all, err := s.ListTransfers()
	if err != nil {
		return nil, err
	}
	out := []model.Transfer{}
	for _, t := range all {
		if t.Status == model.TransferAnnounced || t.Status == model.TransferDownloading {
			out = append(out, t)
		}
	}
	return out, nil
}

// CountActiveTransfers — число незавершённых передач (для лимита).
func (s *Store) CountActiveTransfers() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM transfers
		WHERE status IN (?,?,?,?)`,
		model.TransferAnnounced, model.TransferDownloading,
		model.TransferVerifying, model.TransferIngesting).Scan(&n)
	return n, err
}

// SetTransferStatus обновляет статус и причину.
func (s *Store) SetTransferStatus(id, status, reason string) error {
	_, err := s.db.Exec(`UPDATE transfers SET status=?, reason=?, updated_at=? WHERE id=?`,
		status, nullStr(reason), time.Now().UTC().Format(time.RFC3339), id)
	return err
}

// SetTransferReady помечает передачу готовой с привязкой к ассету.
func (s *Store) SetTransferReady(id, assetID string) error {
	_, err := s.db.Exec(`UPDATE transfers SET status=?, asset_id=?, reason=NULL, updated_at=? WHERE id=?`,
		model.TransferReady, assetID, time.Now().UTC().Format(time.RFC3339), id)
	return err
}

// DeleteTransfer удаляет передачу (чанки — каскадом).
func (s *Store) DeleteTransfer(id string) error {
	res, err := s.db.Exec(`DELETE FROM transfers WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// PresetChunkHashes пред-вставляет строки чанков с хешами из манифеста (received=0).
func (s *Store) PresetChunkHashes(id string, hashes map[int]string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for idx, h := range hashes {
		if _, err := tx.Exec(`INSERT INTO transfer_chunks (transfer_id, idx, received, sha256)
			VALUES (?,?,0,?) ON CONFLICT(transfer_id, idx) DO UPDATE SET sha256=excluded.sha256`,
			id, idx, h); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MarkChunkReceived помечает чанк принятым (идемпотентно) и атомарно прибавляет
// его длину к transfers.received. Возвращает true, если чанк был отмечен впервые.
func (s *Store) MarkChunkReceived(id string, idx int, chunkLen int64) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var received int
	err = tx.QueryRow(`SELECT received FROM transfer_chunks WHERE transfer_id=? AND idx=?`, id, idx).Scan(&received)
	switch {
	case err == sql.ErrNoRows:
		if _, err := tx.Exec(`INSERT INTO transfer_chunks (transfer_id, idx, received) VALUES (?,?,1)`, id, idx); err != nil {
			return false, err
		}
	case err != nil:
		return false, err
	default:
		if received == 1 {
			return false, tx.Commit() // уже был — ничего не меняем
		}
		if _, err := tx.Exec(`UPDATE transfer_chunks SET received=1 WHERE transfer_id=? AND idx=?`, id, idx); err != nil {
			return false, err
		}
	}
	if _, err := tx.Exec(`UPDATE transfers SET received = received + ?, updated_at=? WHERE id=?`,
		chunkLen, time.Now().UTC().Format(time.RFC3339), id); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// ChunkState возвращает множество принятых чанков и их хеши из манифеста.
func (s *Store) ChunkState(id string) (done map[int]bool, hashes map[int]string, err error) {
	rows, err := s.db.Query(`SELECT idx, received, COALESCE(sha256,'') FROM transfer_chunks WHERE transfer_id=?`, id)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	done = map[int]bool{}
	hashes = map[int]string{}
	for rows.Next() {
		var idx, rec int
		var h string
		if err := rows.Scan(&idx, &rec, &h); err != nil {
			return nil, nil, err
		}
		if rec == 1 {
			done[idx] = true
		}
		if h != "" {
			hashes[idx] = h
		}
	}
	return done, hashes, rows.Err()
}

func scanTransfer(sc scanner) (model.Transfer, error) {
	var t model.Transfer
	var created, updated string
	if err := sc.Scan(&t.ID, &t.Name, &t.Size, &t.SHA256, &t.ChunkSize, &t.Mode,
		&t.SourceURL, &t.Kind, &t.Received, &t.Status, &t.Reason, &t.AssetID,
		&created, &updated); err != nil {
		return t, err
	}
	t.CreatedAt, _ = time.Parse(time.RFC3339, created)
	t.UpdatedAt, _ = time.Parse(time.RFC3339, updated)
	return t, nil
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}
