package store

import (
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"ledcasthub/internal/model"
)

// ErrBadTimezone — TZ не парсится time.LoadLocation (→ 422 BAD_TIMEZONE в API).
var ErrBadTimezone = errors.New("bad timezone")

// GetSettings читает настройки hub (spec_7.1 §3, spec_7.2 §3.2). Отсутствующие
// ключи → дефолты (позволяет дописывать ключи без миграций).
func (s *Store) GetSettings() (model.Settings, error) {
	out := model.Settings{TZ: model.DefaultTZ, ClockOffsetSec: 0, PublicBaseURL: "", PlanHorizonDays: model.DefaultPlanHorizonDays}
	rows, err := s.db.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return out, err
		}
		switch k {
		case model.SettingTZ:
			if v != "" {
				out.TZ = v
			}
		case model.SettingClockOffsetSec:
			if n, err := strconv.Atoi(v); err == nil {
				out.ClockOffsetSec = n
			}
		case model.SettingPublicBaseURL:
			out.PublicBaseURL = v
		case model.SettingPlanHorizonDays:
			if n, err := strconv.Atoi(v); err == nil && n >= 1 {
				out.PlanHorizonDays = n
			}
		}
	}
	return out, rows.Err()
}

// SetSettings валидирует и сохраняет настройки (upsert по ключам). TZ проверяется
// через time.LoadLocation до записи; невалидная → ErrBadTimezone (ничего не пишем).
// Горизонт плана и публичный URL нормализуются (§3.2).
func (s *Store) SetSettings(cfg model.Settings) error {
	if _, err := time.LoadLocation(cfg.TZ); err != nil {
		return ErrBadTimezone
	}
	if cfg.PlanHorizonDays < 1 {
		cfg.PlanHorizonDays = model.DefaultPlanHorizonDays
	}
	if cfg.PlanHorizonDays > model.MaxPlanHorizonDays {
		cfg.PlanHorizonDays = model.MaxPlanHorizonDays
	}
	cfg.PublicBaseURL = strings.TrimRight(strings.TrimSpace(cfg.PublicBaseURL), "/")
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	pairs := [][2]string{
		{model.SettingTZ, cfg.TZ},
		{model.SettingClockOffsetSec, strconv.Itoa(cfg.ClockOffsetSec)},
		{model.SettingPublicBaseURL, cfg.PublicBaseURL},
		{model.SettingPlanHorizonDays, strconv.Itoa(cfg.PlanHorizonDays)},
	}
	for _, kv := range pairs {
		if err := upsertSetting(tx, kv[0], kv[1], now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// upsertSetting пишет одну пару key/value.
func upsertSetting(tx *sql.Tx, key, value, at string) error {
	_, err := tx.Exec(`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, at)
	return err
}
