-- Аналитика / proof-of-play (spec_5 §8).
CREATE TABLE IF NOT EXISTS play_events (
  id               TEXT PRIMARY KEY,        -- pe_<rand>
  sequence         INTEGER NOT NULL,        -- монотонный № в рамках плеера
  player_id        TEXT NOT NULL,
  player_name      TEXT,
  zone_id          TEXT,
  playlist_id      TEXT,
  slot_index       INTEGER NOT NULL DEFAULT 0,
  asset_id         TEXT,
  asset_name       TEXT,
  overlay_asset_id TEXT,
  overlay_name     TEXT,
  creative_id      TEXT,
  partner_id       TEXT,
  partner_name     TEXT,
  contract_slot_id TEXT,
  started_at       TEXT NOT NULL,
  ended_at         TEXT,
  duration_s       REAL NOT NULL DEFAULT 0,
  ok               INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX IF NOT EXISTS idx_play_events_started ON play_events (started_at);
CREATE INDEX IF NOT EXISTS idx_play_events_name    ON play_events (asset_name);
CREATE INDEX IF NOT EXISTS idx_play_events_player  ON play_events (player_id);
CREATE INDEX IF NOT EXISTS idx_play_events_partner ON play_events (partner_id);

CREATE TABLE IF NOT EXISTS play_shots (
  id          TEXT PRIMARY KEY,             -- ps_<rand>
  event_id    TEXT NOT NULL,
  phase       TEXT NOT NULL,                -- start | middle | end
  captured_at TEXT NOT NULL,
  path        TEXT NOT NULL,
  width       INTEGER,
  height      INTEGER,
  FOREIGN KEY (event_id) REFERENCES play_events (id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_play_shots_event ON play_shots (event_id);

-- Персистентный счётчик sequence на плеер; НЕ сбрасывается ретенцией (spec_5 §5.2).
CREATE TABLE IF NOT EXISTS play_seq (
  player_id TEXT PRIMARY KEY,
  last_seq  INTEGER NOT NULL DEFAULT 0
);
