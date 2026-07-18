package store

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"ledcast/internal/model"
)

// PlayFilter — фильтры выборки истории/агрегатов (spec_5 §7.3).
type PlayFilter struct {
	From     time.Time
	To       time.Time
	Name     string // подстрока имени ролика
	Partner  string
	Player   string
	Playlist string
	Zone     string
	Limit    int
	Offset   int
}

// CountRow — строка агрегата «сколько раз проигран ролик/слот».
type CountRow struct {
	PlaylistID string `json:"playlistId"`
	SlotIndex  int    `json:"slotIndex"`
	AssetID    string `json:"assetId"`
	AssetName  string `json:"assetName"`
	Count      int    `json:"count"`
}

// ScreenTimeRow — экранное время и доля по партнёру (share of voice).
type ScreenTimeRow struct {
	PartnerID   string  `json:"partnerId"`
	PartnerName string  `json:"partnerName"`
	Plays       int     `json:"plays"`
	ScreenTimeS float64 `json:"screenTimeS"`
	SharePct    float64 `json:"sharePct"`
}

// CreatePlayEvent присваивает монотонный sequence (на плеер) и вставляет событие.
func (s *Store) CreatePlayEvent(ev model.PlayEvent) (model.PlayEvent, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return ev, err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`INSERT INTO play_seq (player_id, last_seq) VALUES (?, 1)
		ON CONFLICT(player_id) DO UPDATE SET last_seq = last_seq + 1`, ev.PlayerID); err != nil {
		return ev, err
	}
	if err := tx.QueryRow(`SELECT last_seq FROM play_seq WHERE player_id = ?`, ev.PlayerID).Scan(&ev.Sequence); err != nil {
		return ev, err
	}
	if ev.ID == "" {
		ev.ID = "pe_" + randHex(8)
	}
	if ev.StartedAt.IsZero() {
		ev.StartedAt = time.Now().UTC()
	}
	var endedAt any
	if ev.EndedAt != nil {
		endedAt = ev.EndedAt.UTC().Format(time.RFC3339)
	}
	okv := 0
	if ev.OK {
		okv = 1
	}
	if _, err := tx.Exec(`INSERT INTO play_events
		(id, sequence, player_id, player_name, zone_id, playlist_id, slot_index,
		 asset_id, asset_name, overlay_asset_id, overlay_name, played_label, played_temp_c,
		 creative_id, partner_id, partner_name, contract_slot_id,
		 started_at, ended_at, duration_s, ok)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		ev.ID, ev.Sequence, ev.PlayerID, ev.PlayerName, ev.ZoneID, ev.PlaylistID, ev.SlotIndex,
		ev.AssetID, ev.AssetName, ev.OverlayAssetID, ev.OverlayName, ev.PlayedLabel, ev.PlayedTempC,
		ev.CreativeID, ev.PartnerID, ev.PartnerName, ev.ContractSlotID,
		ev.StartedAt.UTC().Format(time.RFC3339), endedAt, ev.DurationS, okv); err != nil {
		return ev, err
	}
	return ev, tx.Commit()
}

// SetPlayEnded проставляет конец показа и фактическую длительность.
func (s *Store) SetPlayEnded(id string, endedAt time.Time, durationS float64) error {
	_, err := s.db.Exec(`UPDATE play_events SET ended_at = ?, duration_s = ? WHERE id = ?`,
		endedAt.UTC().Format(time.RFC3339), durationS, id)
	return err
}

// PlayEventExists проверяет наличие события (для приёма скриншотов).
func (s *Store) PlayEventExists(id string) bool {
	var n int
	s.db.QueryRow(`SELECT COUNT(1) FROM play_events WHERE id = ?`, id).Scan(&n)
	return n > 0
}

// AddPlayShot регистрирует скриншот фазы.
func (s *Store) AddPlayShot(sh model.PlayShot) error {
	if sh.ID == "" {
		sh.ID = "ps_" + randHex(8)
	}
	if sh.CapturedAt.IsZero() {
		sh.CapturedAt = time.Now().UTC()
	}
	_, err := s.db.Exec(`INSERT INTO play_shots (id, event_id, phase, captured_at, path, width, height)
		VALUES (?,?,?,?,?,?,?)`,
		sh.ID, sh.EventID, sh.Phase, sh.CapturedAt.UTC().Format(time.RFC3339), sh.Path, sh.Width, sh.Height)
	return err
}

// ListPlays возвращает историю показов по фильтру (со скриншотами).
func (s *Store) ListPlays(f PlayFilter) ([]model.PlayEvent, error) {
	where, args := f.where()
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	q := `SELECT id, sequence, player_id, COALESCE(player_name,''), COALESCE(zone_id,''),
		COALESCE(playlist_id,''), slot_index, COALESCE(asset_id,''), COALESCE(asset_name,''),
		COALESCE(overlay_asset_id,''), COALESCE(overlay_name,''), COALESCE(played_label,''), played_temp_c,
		COALESCE(creative_id,''), COALESCE(partner_id,''), COALESCE(partner_name,''), COALESCE(contract_slot_id,''),
		started_at, ended_at, duration_s, ok
		FROM play_events ` + where + ` ORDER BY started_at DESC, sequence DESC LIMIT ? OFFSET ?`
	args = append(args, limit, f.Offset)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.PlayEvent{}
	ids := []string{}
	for rows.Next() {
		var ev model.PlayEvent
		var started string
		var ended *string
		var okv int
		if err := rows.Scan(&ev.ID, &ev.Sequence, &ev.PlayerID, &ev.PlayerName, &ev.ZoneID,
			&ev.PlaylistID, &ev.SlotIndex, &ev.AssetID, &ev.AssetName, &ev.OverlayAssetID, &ev.OverlayName, &ev.PlayedLabel, &ev.PlayedTempC,
			&ev.CreativeID, &ev.PartnerID, &ev.PartnerName, &ev.ContractSlotID,
			&started, &ended, &ev.DurationS, &okv); err != nil {
			return nil, err
		}
		ev.StartedAt, _ = time.Parse(time.RFC3339, started)
		if ended != nil {
			if t, e := time.Parse(time.RFC3339, *ended); e == nil {
				ev.EndedAt = &t
			}
		}
		ev.OK = okv != 0
		ev.Shots = []model.PlayShot{}
		out = append(out, ev)
		ids = append(ids, ev.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.attachShots(out, ids); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) attachShots(events []model.PlayEvent, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	ph := strings.TrimRight(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.db.Query(`SELECT id, event_id, phase, captured_at, path, COALESCE(width,0), COALESCE(height,0)
		FROM play_shots WHERE event_id IN (`+ph+`) ORDER BY captured_at`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	byEvent := map[string][]model.PlayShot{}
	for rows.Next() {
		var sh model.PlayShot
		var cap string
		if err := rows.Scan(&sh.ID, &sh.EventID, &sh.Phase, &cap, &sh.Path, &sh.Width, &sh.Height); err != nil {
			return err
		}
		sh.CapturedAt, _ = time.Parse(time.RFC3339, cap)
		byEvent[sh.EventID] = append(byEvent[sh.EventID], sh)
	}
	for i := range events {
		if sh, ok := byEvent[events[i].ID]; ok {
			events[i].Shots = sh
		}
	}
	return rows.Err()
}

// Counts — сколько раз проигран ролик/слот (spec_5 §7.3).
func (s *Store) Counts(f PlayFilter) ([]CountRow, error) {
	where, args := f.where()
	rows, err := s.db.Query(`SELECT COALESCE(playlist_id,''), slot_index, COALESCE(asset_id,''),
		COALESCE(asset_name,''), COUNT(*) AS c
		FROM play_events `+where+`
		GROUP BY playlist_id, slot_index, asset_id ORDER BY c DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CountRow{}
	for rows.Next() {
		var r CountRow
		if err := rows.Scan(&r.PlaylistID, &r.SlotIndex, &r.AssetID, &r.AssetName, &r.Count); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ScreenTime — экранное время и share of voice по партнёрам (spec_5 §7.3).
func (s *Store) ScreenTime(f PlayFilter) ([]ScreenTimeRow, error) {
	where, args := f.where()
	rows, err := s.db.Query(`SELECT COALESCE(partner_id,''), COALESCE(partner_name,''),
		COUNT(*), COALESCE(SUM(duration_s),0)
		FROM play_events `+where+`
		GROUP BY partner_id ORDER BY SUM(duration_s) DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ScreenTimeRow{}
	var total float64
	for rows.Next() {
		var r ScreenTimeRow
		if err := rows.Scan(&r.PartnerID, &r.PartnerName, &r.Plays, &r.ScreenTimeS); err != nil {
			return nil, err
		}
		total += r.ScreenTimeS
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if total > 0 {
			out[i].SharePct = round1(out[i].ScreenTimeS / total * 100)
		}
	}
	return out, nil
}

// DeleteOlderThan удаляет события старше cutoff и возвращает их id (для чистки файлов).
func (s *Store) DeleteOlderThan(cutoff time.Time) ([]string, error) {
	cut := cutoff.UTC().Format(time.RFC3339)
	rows, err := s.db.Query(`SELECT id FROM play_events WHERE started_at < ?`, cut)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) == 0 {
		return nil, nil
	}
	// play_shots уходят каскадом (FK ON DELETE CASCADE).
	if _, err := s.db.Exec(`DELETE FROM play_events WHERE started_at < ?`, cut); err != nil {
		return nil, err
	}
	return ids, nil
}

func (f PlayFilter) where() (string, []any) {
	var conds []string
	var args []any
	if !f.From.IsZero() {
		conds = append(conds, "started_at >= ?")
		args = append(args, f.From.UTC().Format(time.RFC3339))
	}
	if !f.To.IsZero() {
		conds = append(conds, "started_at <= ?")
		args = append(args, f.To.UTC().Format(time.RFC3339))
	}
	if f.Name != "" {
		conds = append(conds, "asset_name LIKE ?")
		args = append(args, "%"+f.Name+"%")
	}
	if f.Partner != "" {
		conds = append(conds, "partner_id = ?")
		args = append(args, f.Partner)
	}
	if f.Player != "" {
		conds = append(conds, "player_id = ?")
		args = append(args, f.Player)
	}
	if f.Playlist != "" {
		conds = append(conds, "playlist_id = ?")
		args = append(args, f.Playlist)
	}
	if f.Zone != "" {
		conds = append(conds, "zone_id = ?")
		args = append(args, f.Zone)
	}
	if len(conds) == 0 {
		return "", args
	}
	return "WHERE " + strings.Join(conds, " AND "), args
}

func round1(f float64) float64 { return float64(int(f*10+0.5)) / 10 }

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}
