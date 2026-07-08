// Package store — SQLite-хранилище hub (spec_6 §4): миграции и репозитории.
// Чистый Go (modernc.org/sqlite, без cgo). Зеркалит подход плеерного store.
package store

import (
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"time"

	_ "modernc.org/sqlite"

	"ledcasthub/internal/model"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Store оборачивает соединение с SQLite hub.
type Store struct {
	db *sql.DB
}

// Open открывает БД по пути и применяет миграции.
func Open(path string) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=journal_mode(WAL)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1) // SQLite + WAL: один писатель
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

// migrate выполняет pending SQL-миграции из embed.FS (migrations/*.sql)
// в алфавитном порядке; применённые миграции записываются в schema_migrations.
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

// --- Players (реестр экранов, spec_6 §4.1) ---

// ListPlayers возвращает все плееры, отсортированные по имени.
func (s *Store) ListPlayers() ([]model.Player, error) {
	rows, err := s.db.Query(`SELECT id, name, city, base_url, api_token, ad_zone_id, ad_slots,
		status, last_seen_at, created_at, mode, pull_token FROM players ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Player{}
	for rows.Next() {
		p, err := scanPlayer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetPlayer читает один плеер; sql.ErrNoRows если нет.
func (s *Store) GetPlayer(id string) (model.Player, error) {
	row := s.db.QueryRow(`SELECT id, name, city, base_url, api_token, ad_zone_id, ad_slots,
		status, last_seen_at, created_at, mode, pull_token FROM players WHERE id = ?`, id)
	return scanPlayer(row)
}

// SavePlayer создаёт/обновляет плеер (upsert по id). created_at сохраняется.
func (s *Store) SavePlayer(p model.Player) error {
	if p.AdSlots <= 0 {
		p.AdSlots = model.DefaultAdSlots
	}
	if p.Status == "" {
		p.Status = model.PlayerUnknown
	}
	if p.Mode == "" {
		p.Mode = model.PlayerModePush
	}
	created := time.Now().UTC().Format(time.RFC3339)
	if !p.CreatedAt.IsZero() {
		created = p.CreatedAt.UTC().Format(time.RFC3339)
	}
	_, err := s.db.Exec(`
		INSERT INTO players (id, name, city, base_url, api_token, ad_zone_id, ad_slots, status, last_seen_at, created_at, mode, pull_token)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name, city=excluded.city, base_url=excluded.base_url,
			api_token=excluded.api_token, ad_zone_id=excluded.ad_zone_id, ad_slots=excluded.ad_slots,
			mode=excluded.mode, pull_token=excluded.pull_token`,
		p.ID, p.Name, p.City, p.BaseURL, p.APIToken, p.AdZoneID, p.AdSlots, p.Status, fmtTimePtr(p.LastSeenAt), created, p.Mode, p.PullToken)
	return err
}

// SetPullToken перезаписывает pull-токен плеера (ротация, spec_7.9 §3.1). Старый
// токен немедленно инвалидируется — плеер надо переконфигурировать.
func (s *Store) SetPullToken(id, token string) error {
	res, err := s.db.Exec(`UPDATE players SET pull_token = ? WHERE id = ?`, token, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// PlayerIDByToken возвращает id плеера с данным pull-токеном (ok=false, если
// токен пуст или не совпал ни с кем). Для авторизации файл-сервера /media
// (spec_7.9 §3.3): «свой среди парка».
func (s *Store) PlayerIDByToken(token string) (string, bool) {
	if token == "" {
		return "", false
	}
	var id string
	err := s.db.QueryRow(`SELECT id FROM players WHERE pull_token = ? AND pull_token <> '' LIMIT 1`, token).Scan(&id)
	if err != nil {
		return "", false
	}
	return id, true
}

// DeletePlayer удаляет плеер; sql.ErrNoRows если нет.
func (s *Store) DeletePlayer(id string) error {
	res, err := s.db.Exec(`DELETE FROM players WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// SetPlayerStatus обновляет статус пинга и время последнего контакта.
func (s *Store) SetPlayerStatus(id, status string, seen *time.Time) error {
	_, err := s.db.Exec(`UPDATE players SET status = ?, last_seen_at = ? WHERE id = ?`,
		status, fmtTimePtr(seen), id)
	return err
}

// scanner — общий интерфейс *sql.Row и *sql.Rows.
type scanner interface{ Scan(...any) error }

// scanPlayer считывает одну строку плеера из *sql.Row или *sql.Rows.
func scanPlayer(sc scanner) (model.Player, error) {
	var p model.Player
	var seen, created string
	if err := sc.Scan(&p.ID, &p.Name, &p.City, &p.BaseURL, &p.APIToken, &p.AdZoneID,
		&p.AdSlots, &p.Status, &seen, &created, &p.Mode, &p.PullToken); err != nil {
		return p, err
	}
	p.LastSeenAt = parseTimePtr(seen)
	if t, err := time.Parse(time.RFC3339, created); err == nil {
		p.CreatedAt = t
	}
	return p, nil
}

// fmtTimePtr форматирует *time.Time в строку RFC3339; nil/zero → "".
func fmtTimePtr(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// parseTimePtr парсит строку RFC3339 в *time.Time; пустая или невалидная строка → nil.
func parseTimePtr(s string) *time.Time {
	if s == "" {
		return nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return &t
	}
	return nil
}
