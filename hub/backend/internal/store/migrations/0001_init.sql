-- Hub: реестр плееров (spec_6 §4.1). Отдельная БД от плееров (hub.db).
CREATE TABLE IF NOT EXISTS players (
  id           TEXT PRIMARY KEY,
  name         TEXT NOT NULL,
  city         TEXT NOT NULL DEFAULT '',
  base_url     TEXT NOT NULL DEFAULT '',
  api_token    TEXT NOT NULL DEFAULT '',
  ad_zone_id   TEXT NOT NULL DEFAULT '',
  ad_slots     INTEGER NOT NULL DEFAULT 14,
  status       TEXT NOT NULL DEFAULT 'unknown',
  last_seen_at TEXT NOT NULL DEFAULT '',
  created_at   TEXT NOT NULL
);
