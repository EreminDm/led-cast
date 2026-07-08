-- spec_7.8: последний снапшот-репорт pull-плеера (spec_7.7). Upsert по player_id —
-- источник истины «что играет сейчас»; онлайн pull-плеера считается по свежести
-- reported_at (пинг для них недоступен).
CREATE TABLE player_runtime (
  player_id           TEXT PRIMARY KEY REFERENCES players(id) ON DELETE CASCADE,
  applied_revision    TEXT,
  playing_date        TEXT,     -- YYYY-MM-DD, текущий день ротации плеера
  playing_playlist    TEXT,     -- "hub-ad"
  playing_items       INTEGER,
  playing_active      INTEGER,  -- 0/1: ad-зона реально играет
  current_creative_id TEXT,
  media_ready         INTEGER,
  media_total         INTEGER,
  disk_free_bytes     INTEGER,
  transfers_active    INTEGER,
  agent_version       TEXT,
  hub_now             TEXT,
  reported_at         TEXT NOT NULL   -- когда hub принял репорт (UTC)
);
