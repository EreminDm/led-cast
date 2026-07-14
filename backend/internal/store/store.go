// Package store — SQLite-хранилище ledcast (§4.2): миграции и репозитории.
// Чистый Go (modernc.org/sqlite, без cgo).
package store

import (
	"database/sql"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"ledcast/internal/model"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Store оборачивает соединение с SQLite.
type Store struct {
	db *sql.DB
}

// Open открывает БД по пути и применяет миграции.
func Open(path string) (*Store, error) {
	// busy_timeout + foreign_keys через DSN-параметры modernc.
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=journal_mode(WAL)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1) // SQLite + WAL: один писатель; упрощает консистентность
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		return nil, err
	}
	return s, nil
}

// Close закрывает соединение.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		name TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	entries, err := fs.Glob(migrationsFS, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(entries)
	for _, name := range entries {
		var done int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE name = ?`, name).Scan(&done); err != nil {
			return err
		}
		if done > 0 {
			continue // уже применена (ALTER-миграции не идемпотентны)
		}
		b, err := migrationsFS.ReadFile(name)
		if err != nil {
			return err
		}
		if _, err := s.db.Exec(string(b)); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := s.db.Exec(`INSERT INTO schema_migrations (name, applied_at) VALUES (?, ?)`,
			name, time.Now().UTC().Format(time.RFC3339)); err != nil {
			return err
		}
	}
	return nil
}

// --- Compositions ---

// GetComposition собирает композицию (зоны + слои) по id.
func (s *Store) GetComposition(id string) (model.Composition, error) {
	var c model.Composition
	row := s.db.QueryRow(`SELECT id, name, canvas_w, canvas_h FROM compositions WHERE id = ?`, id)
	if err := row.Scan(&c.ID, &c.Name, &c.Canvas.W, &c.Canvas.H); err != nil {
		return c, err
	}

	zr, err := s.db.Query(`SELECT id, kind, x, y, w, h, COALESCE(playlist_id, '')
		FROM zones WHERE composition_id = ? ORDER BY rowid`, id)
	if err != nil {
		return c, err
	}
	defer zr.Close()
	for zr.Next() {
		var z model.Zone
		if err := zr.Scan(&z.ID, &z.Kind, &z.Rect.X, &z.Rect.Y, &z.Rect.W, &z.Rect.H, &z.Playlist); err != nil {
			return c, err
		}
		c.Zones = append(c.Zones, z)
	}

	lr, err := s.db.Query(`SELECT id, kind, z, COALESCE(target,''), COALESCE(source,''),
		COALESCE(opacity,1), COALESCE(visible,0),
		COALESCE(enter_kind,'cut'), COALESCE(enter_dur,0), COALESCE(exit_kind,'cut'), COALESCE(exit_dur,0)
		FROM layers WHERE composition_id = ? ORDER BY z`, id)
	if err != nil {
		return c, err
	}
	defer lr.Close()
	for lr.Next() {
		var l model.Layer
		var vis int
		if err := lr.Scan(&l.ID, &l.Kind, &l.Z, &l.Target, &l.Source, &l.Opacity, &vis,
			&l.Enter.Kind, &l.Enter.DurMs, &l.Exit.Kind, &l.Exit.DurMs); err != nil {
			return c, err
		}
		l.Visible = vis != 0
		c.Layers = append(c.Layers, l)
	}
	return c, nil
}

// SaveComposition пересобирает композицию по id (spec_8): upsert строки +
// полная замена зон и слоёв. В транзакции. Используется применением экрана из
// плана (разрешение/блоки с hub) — зоны/canvas перестраиваются целиком.
func (s *Store) SaveComposition(c model.Composition) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`INSERT INTO compositions (id, name, canvas_w, canvas_h)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, canvas_w=excluded.canvas_w, canvas_h=excluded.canvas_h`,
		c.ID, c.Name, c.Canvas.W, c.Canvas.H); err != nil {
		return err
	}

	if _, err := tx.Exec(`DELETE FROM zones WHERE composition_id = ?`, c.ID); err != nil {
		return err
	}
	for _, z := range c.Zones {
		var pl any
		if z.Playlist != "" {
			pl = z.Playlist
		}
		if _, err := tx.Exec(`INSERT INTO zones (id, composition_id, kind, x, y, w, h, playlist_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			z.ID, c.ID, z.Kind, z.Rect.X, z.Rect.Y, z.Rect.W, z.Rect.H, pl); err != nil {
			return err
		}
	}

	if _, err := tx.Exec(`DELETE FROM layers WHERE composition_id = ?`, c.ID); err != nil {
		return err
	}
	for _, l := range c.Layers {
		vis := 0
		if l.Visible {
			vis = 1
		}
		if _, err := tx.Exec(`INSERT INTO layers
			(id, composition_id, kind, z, target, source, opacity, visible, enter_kind, enter_dur, exit_kind, exit_dur)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			l.ID, c.ID, l.Kind, l.Z, l.Target, l.Source, l.Opacity, vis,
			l.Enter.Kind, l.Enter.DurMs, l.Exit.Kind, l.Exit.DurMs); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// FirstCompositionID возвращает id первой композиции (для bootstrap M2).
func (s *Store) FirstCompositionID() (string, error) {
	var id string
	err := s.db.QueryRow(`SELECT id FROM compositions ORDER BY rowid LIMIT 1`).Scan(&id)
	return id, err
}

// --- Assets ---

// ListAssets возвращает каталог ассетов (новые сверху).
func (s *Store) ListAssets() ([]model.Asset, error) {
	rows, err := s.db.Query(`SELECT id, kind, COALESCE(name,''), path, COALESCE(thumb,''), COALESCE(width,0),
		COALESCE(height,0), COALESCE(duration_s,0), COALESCE(widget_url,''), created_at
		FROM assets ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Asset
	for rows.Next() {
		a, err := scanAsset(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetAsset возвращает ассет по id.
func (s *Store) GetAsset(id string) (model.Asset, error) {
	row := s.db.QueryRow(`SELECT id, kind, COALESCE(name,''), path, COALESCE(thumb,''), COALESCE(width,0),
		COALESCE(height,0), COALESCE(duration_s,0), COALESCE(widget_url,''), created_at
		FROM assets WHERE id = ?`, id)
	return scanAsset(row)
}

// CreateAsset вставляет запись ассета.
func (s *Store) CreateAsset(a model.Asset) error {
	if a.CreatedAt.IsZero() {
		a.CreatedAt = time.Now().UTC()
	}
	_, err := s.db.Exec(`INSERT INTO assets (id, kind, name, path, thumb, width, height, duration_s, widget_url, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?)`,
		a.ID, a.Kind, nullStr(a.Name), a.Path, a.Thumb, a.Width, a.Height, a.DurationS, a.WidgetURL, a.CreatedAt.Format(time.RFC3339))
	return err
}

// DeleteAsset удаляет запись ассета.
func (s *Store) DeleteAsset(id string) error {
	_, err := s.db.Exec(`DELETE FROM assets WHERE id = ?`, id)
	return err
}

type scanner interface {
	Scan(dest ...any) error
}

func scanAsset(sc scanner) (model.Asset, error) {
	var a model.Asset
	var created string
	if err := sc.Scan(&a.ID, &a.Kind, &a.Name, &a.Path, &a.Thumb, &a.Width, &a.Height,
		&a.DurationS, &a.WidgetURL, &created); err != nil {
		return a, err
	}
	a.CreatedAt, _ = time.Parse(time.RFC3339, created)
	return a, nil
}

// --- Playlists ---

// GetPlaylist собирает плейлист с элементами по id.
func (s *Store) GetPlaylist(id string) (model.Playlist, error) {
	var p model.Playlist
	var loop int
	if err := s.db.QueryRow(`SELECT id, loop FROM playlists WHERE id = ?`, id).Scan(&p.ID, &loop); err != nil {
		return p, err
	}
	p.Loop = loop != 0
	rows, err := s.db.Query(`SELECT asset_id, COALESCE(dur_sec,0), COALESCE(fit,'cover'),
		COALESCE(overlay,''), COALESCE(overlay_target,'ad_overlay'),
		COALESCE(creative_id,''), COALESCE(partner_id,''), COALESCE(contract_slot_id,''),
		COALESCE(base_json,''), COALESCE(alpha_json,'')
		FROM playlist_items WHERE playlist_id = ? ORDER BY position`, id)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var it model.PlaylistItem
		var baseJSON, alphaJSON string
		if err := rows.Scan(&it.AssetID, &it.DurSec, &it.Fit, &it.Overlay, &it.OverlayTarget,
			&it.CreativeID, &it.PartnerID, &it.ContractSlotID, &baseJSON, &alphaJSON); err != nil {
			return p, err
		}
		// Креатив v2 (spec_13 §9): версии базы + альфа-слои из JSON-колонок.
		if baseJSON != "" {
			if err := json.Unmarshal([]byte(baseJSON), &it.BaseVersions); err != nil {
				return p, err
			}
		}
		if alphaJSON != "" {
			if err := json.Unmarshal([]byte(alphaJSON), &it.Alpha); err != nil {
				return p, err
			}
		}
		p.Items = append(p.Items, it)
	}
	return p, rows.Err()
}

// ListPlaylists возвращает все плейлисты с элементами.
func (s *Store) ListPlaylists() ([]model.Playlist, error) {
	rows, err := s.db.Query(`SELECT id FROM playlists ORDER BY rowid`)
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
	out := make([]model.Playlist, 0, len(ids))
	for _, id := range ids {
		p, err := s.GetPlaylist(id)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// SavePlaylist создаёт/обновляет плейлист и его элементы (полная замена items) в транзакции.
func (s *Store) SavePlaylist(p model.Playlist) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	loop := 0
	if p.Loop {
		loop = 1
	}
	if _, err := tx.Exec(`INSERT INTO playlists (id, loop) VALUES (?, ?)
		ON CONFLICT(id) DO UPDATE SET loop = excluded.loop`, p.ID, loop); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM playlist_items WHERE playlist_id = ?`, p.ID); err != nil {
		return err
	}
	for i, it := range p.Items {
		fit := it.Fit
		if fit == "" {
			fit = "cover"
		}
		target := it.OverlayTarget
		if target == "" {
			target = "ad_overlay"
		}
		// Креатив v2 (spec_13 §9): версии базы + альфа-слои в JSON-колонках. Пустые
		// (legacy-плейлист) сохраняем как "", чтобы GetPlaylist не разбирал пустышку.
		var baseJSON, alphaJSON string
		if len(it.BaseVersions) > 0 {
			b, err := json.Marshal(it.BaseVersions)
			if err != nil {
				return err
			}
			baseJSON = string(b)
		}
		if len(it.Alpha) > 0 {
			b, err := json.Marshal(it.Alpha)
			if err != nil {
				return err
			}
			alphaJSON = string(b)
		}
		if _, err := tx.Exec(`INSERT INTO playlist_items
			(playlist_id, asset_id, position, dur_sec, fit, overlay, overlay_target,
			 creative_id, partner_id, contract_slot_id, base_json, alpha_json)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, p.ID, it.AssetID, i, it.DurSec, fit, it.Overlay, target,
			it.CreativeID, it.PartnerID, it.ContractSlotID, baseJSON, alphaJSON); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MissingAssets возвращает отсортированный список упомянутых в плейлисте ассетов,
// которых нет в медиатеке (spec_2 §5). Учитывает все ассеты слота — версии базы,
// версии альфа-слоёв и legacy-зеркало (PlaylistItem.AssetRefs, spec_13 §10);
// дубликаты схлопываются.
func (s *Store) MissingAssets(p model.Playlist) ([]string, error) {
	seen := map[string]bool{}
	var refs []string
	add := func(id string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		refs = append(refs, id)
	}
	for _, it := range p.Items {
		for _, id := range it.AssetRefs() { // все версии базы + альфы + legacy-зеркало (spec_13 §10)
			add(id)
		}
	}
	var missing []string
	for _, id := range refs {
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(1) FROM assets WHERE id = ?`, id).Scan(&n); err != nil {
			return nil, err
		}
		if n == 0 {
			missing = append(missing, id)
		}
	}
	sort.Strings(missing)
	return missing, nil
}

// DeletePlaylist удаляет плейлист; playlist_items уходят каскадом (FK ON DELETE CASCADE).
// Возвращает sql.ErrNoRows, если плейлиста нет.
func (s *Store) DeletePlaylist(id string) error {
	res, err := s.db.Exec(`DELETE FROM playlists WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// SetZonePlaylist назначает плейлист зоне.
func (s *Store) SetZonePlaylist(zoneID, playlistID string) error {
	res, err := s.db.Exec(`UPDATE zones SET playlist_id = ? WHERE id = ?`, playlistID, zoneID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// --- Partners (spec_5 §5.3) ---

// ListPartners возвращает всех партнёров (по имени).
func (s *Store) ListPartners() ([]model.Partner, error) {
	rows, err := s.db.Query(`SELECT id, name FROM partners ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Partner{}
	for rows.Next() {
		var p model.Partner
		if err := rows.Scan(&p.ID, &p.Name); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetPartner возвращает партнёра по id.
func (s *Store) GetPartner(id string) (model.Partner, error) {
	var p model.Partner
	err := s.db.QueryRow(`SELECT id, name FROM partners WHERE id = ?`, id).Scan(&p.ID, &p.Name)
	return p, err
}

// SavePartner создаёт/переименовывает партнёра.
func (s *Store) SavePartner(p model.Partner) error {
	_, err := s.db.Exec(`INSERT INTO partners (id, name) VALUES (?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name`, p.ID, p.Name)
	return err
}

// DeletePartner удаляет партнёра.
func (s *Store) DeletePartner(id string) error {
	res, err := s.db.Exec(`DELETE FROM partners WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// --- Layers ---

// GetLayer возвращает слой по id (в рамках любой композиции).
func (s *Store) GetLayer(id string) (model.Layer, error) {
	var l model.Layer
	var vis int
	err := s.db.QueryRow(`SELECT id, kind, z, COALESCE(target,''), COALESCE(source,''),
		COALESCE(opacity,1), COALESCE(visible,0),
		COALESCE(enter_kind,'cut'), COALESCE(enter_dur,0), COALESCE(exit_kind,'cut'), COALESCE(exit_dur,0)
		FROM layers WHERE id = ?`, id).
		Scan(&l.ID, &l.Kind, &l.Z, &l.Target, &l.Source, &l.Opacity, &vis,
			&l.Enter.Kind, &l.Enter.DurMs, &l.Exit.Kind, &l.Exit.DurMs)
	l.Visible = vis != 0
	return l, err
}

// SetLayerVisible переключает видимость слоя.
func (s *Store) SetLayerVisible(id string, visible bool) error {
	v := 0
	if visible {
		v = 1
	}
	res, err := s.db.Exec(`UPDATE layers SET visible = ? WHERE id = ?`, v, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// PatchLayer обновляет opacity и/или source слоя (nil — не трогать).
func (s *Store) PatchLayer(id string, opacity *float64, source *string) error {
	if opacity != nil {
		if _, err := s.db.Exec(`UPDATE layers SET opacity = ? WHERE id = ?`, *opacity, id); err != nil {
			return err
		}
	}
	if source != nil {
		if _, err := s.db.Exec(`UPDATE layers SET source = ? WHERE id = ?`, *source, id); err != nil {
			return err
		}
	}
	return nil
}

// --- Schedules (§4.2, §8) ---

// ListSchedules возвращает все расписания.
func (s *Store) ListSchedules() ([]model.Schedule, error) {
	rows, err := s.db.Query(`SELECT id, composition_id, COALESCE(days,''), COALESCE(start,''),
		COALESCE(end,''), COALESCE(priority,0) FROM schedules ORDER BY priority DESC, rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Schedule{}
	for rows.Next() {
		var sc model.Schedule
		var days string
		if err := rows.Scan(&sc.ID, &sc.CompositionID, &days, &sc.Window.Start, &sc.Window.End, &sc.Priority); err != nil {
			return nil, err
		}
		sc.Window.Days = parseDays(days)
		out = append(out, sc)
	}
	return out, rows.Err()
}

// SaveSchedule создаёт/обновляет расписание.
func (s *Store) SaveSchedule(sc model.Schedule) error {
	_, err := s.db.Exec(`INSERT INTO schedules (id, composition_id, days, start, end, priority)
		VALUES (?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET composition_id=excluded.composition_id, days=excluded.days,
			start=excluded.start, end=excluded.end, priority=excluded.priority`,
		sc.ID, sc.CompositionID, formatDays(sc.Window.Days), sc.Window.Start, sc.Window.End, sc.Priority)
	return err
}

// DeleteSchedule удаляет расписание.
func (s *Store) DeleteSchedule(id string) error {
	_, err := s.db.Exec(`DELETE FROM schedules WHERE id = ?`, id)
	return err
}

func parseDays(csv string) []int {
	csv = strings.TrimSpace(csv)
	if csv == "" {
		return nil
	}
	var out []int
	for _, p := range strings.Split(csv, ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(p)); err == nil {
			out = append(out, n)
		}
	}
	return out
}

func formatDays(days []int) string {
	parts := make([]string, len(days))
	for i, d := range days {
		parts[i] = strconv.Itoa(d)
	}
	return strings.Join(parts, ",")
}
