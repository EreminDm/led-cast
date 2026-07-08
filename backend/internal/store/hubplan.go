package store

import (
	"database/sql"
	"time"
)

// HubPlan — сохранённый недельный план от hub (spec_7.4 §4). Singleton-строка;
// raw — сырой бандл (spec_7.2), остальное — денормализация для дебага/проверок.
type HubPlan struct {
	Revision    string
	GeneratedAt string
	ServerUTC   string
	TZ          string
	HorizonDays int
	Raw         string
	FetchedAt   string
	UpdatedAt   string
}

// GetHubPlan читает сохранённый план; ok=false, если плана ещё нет.
func (s *Store) GetHubPlan() (HubPlan, bool, error) {
	var p HubPlan
	err := s.db.QueryRow(`SELECT revision, generated_at, server_utc, tz, horizon_days, raw, fetched_at, updated_at
		FROM hub_plan WHERE id = 1`).
		Scan(&p.Revision, &p.GeneratedAt, &p.ServerUTC, &p.TZ, &p.HorizonDays, &p.Raw, &p.FetchedAt, &p.UpdatedAt)
	if err == sql.ErrNoRows {
		return HubPlan{}, false, nil
	}
	if err != nil {
		return HubPlan{}, false, err
	}
	return p, true, nil
}

// SaveHubPlan сохраняет план (upsert singleton id=1). updated_at ставится сейчас.
func (s *Store) SaveHubPlan(p HubPlan) error {
	now := time.Now().UTC().Format(time.RFC3339)
	if p.FetchedAt == "" {
		p.FetchedAt = now
	}
	_, err := s.db.Exec(`INSERT INTO hub_plan
		(id, revision, generated_at, server_utc, tz, horizon_days, raw, fetched_at, updated_at)
		VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			revision=excluded.revision, generated_at=excluded.generated_at,
			server_utc=excluded.server_utc, tz=excluded.tz, horizon_days=excluded.horizon_days,
			raw=excluded.raw, fetched_at=excluded.fetched_at, updated_at=excluded.updated_at`,
		p.Revision, p.GeneratedAt, p.ServerUTC, p.TZ, p.HorizonDays, p.Raw, p.FetchedAt, now)
	return err
}
