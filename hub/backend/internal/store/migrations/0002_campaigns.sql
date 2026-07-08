-- Hub: партнёры, медиатека креативов, кампании, брони позиций (spec_6 §4).

CREATE TABLE IF NOT EXISTS partners (
  id   TEXT PRIMARY KEY,
  name TEXT NOT NULL
);

-- Медиатека hub (spec_6 §7): креативы хранятся «как есть», плеер нормализует их сам.
CREATE TABLE IF NOT EXISTS assets (
  id         TEXT PRIMARY KEY,
  kind       TEXT NOT NULL,
  name       TEXT NOT NULL DEFAULT '',
  path       TEXT NOT NULL,
  thumb      TEXT NOT NULL DEFAULT '',
  sha256     TEXT NOT NULL DEFAULT '',
  size       INTEGER NOT NULL DEFAULT 0,
  width      INTEGER NOT NULL DEFAULT 0,
  height     INTEGER NOT NULL DEFAULT 0,
  duration_s REAL NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS campaigns (
  id               TEXT PRIMARY KEY,
  name             TEXT NOT NULL,
  partner_id       TEXT NOT NULL DEFAULT '',
  contract_slot_id TEXT NOT NULL DEFAULT '',
  start_date       TEXT NOT NULL,
  end_date         TEXT NOT NULL,
  slots_per_player INTEGER NOT NULL DEFAULT 1,
  status           TEXT NOT NULL DEFAULT 'draft',
  created_at       TEXT NOT NULL
);

-- Один креатив на кампанию в MVP (таблица — под будущую ротацию нескольких).
CREATE TABLE IF NOT EXISTS creatives (
  id               TEXT PRIMARY KEY,
  campaign_id      TEXT NOT NULL REFERENCES campaigns(id) ON DELETE CASCADE,
  kind             TEXT NOT NULL,
  asset_id         TEXT NOT NULL DEFAULT '',
  overlay_asset_id TEXT NOT NULL DEFAULT '',
  dur_sec          INTEGER NOT NULL DEFAULT 0,
  fit              TEXT NOT NULL DEFAULT 'cover'
);
CREATE INDEX IF NOT EXISTS idx_creatives_campaign ON creatives(campaign_id);

-- Бронь позиции слота: единица эксклюзивности (player, slot_pos, [даты кампании]).
CREATE TABLE IF NOT EXISTS campaign_targets (
  campaign_id TEXT NOT NULL REFERENCES campaigns(id) ON DELETE CASCADE,
  player_id   TEXT NOT NULL,
  slot_pos    INTEGER NOT NULL,
  PRIMARY KEY (campaign_id, player_id, slot_pos)
);
CREATE INDEX IF NOT EXISTS idx_targets_player ON campaign_targets(player_id);
