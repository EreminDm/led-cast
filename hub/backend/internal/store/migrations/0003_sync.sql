-- Hub: раздача на плееры (spec_6 §8).

-- Соответствие hub-ассета → asset_id, назначенному ПЛЕЕРОМ после push+ingest
-- (плеер нормализует медиа и присваивает свой id; кэшируем, чтобы не пушить дважды).
CREATE TABLE IF NOT EXISTS player_assets (
  player_id       TEXT NOT NULL,
  hub_asset_id    TEXT NOT NULL,
  player_asset_id TEXT NOT NULL,
  sha256          TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (player_id, hub_asset_id)
);

-- Последнее состояние раздачи по плееру.
CREATE TABLE IF NOT EXISTS sync_state (
  player_id  TEXT PRIMARY KEY,
  day        TEXT NOT NULL DEFAULT '',
  status     TEXT NOT NULL DEFAULT 'pending',
  reason     TEXT NOT NULL DEFAULT '',
  items      INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL DEFAULT ''
);
