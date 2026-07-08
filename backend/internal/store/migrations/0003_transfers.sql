-- Удалённые торрент-подобные передачи медиа (spec_3 §5).
CREATE TABLE IF NOT EXISTS transfers (
  id          TEXT PRIMARY KEY,            -- tr_<rand>
  name        TEXT NOT NULL,
  size        INTEGER NOT NULL,
  sha256      TEXT NOT NULL,               -- заявленный хеш всего файла
  chunk_size  INTEGER NOT NULL,
  mode        TEXT NOT NULL,               -- 'pull' | 'push'
  source_url  TEXT,                        -- для pull
  kind        TEXT,                        -- хинт ingest
  received    INTEGER NOT NULL DEFAULT 0,  -- принято байт
  status      TEXT NOT NULL,
  reason      TEXT,                        -- при failed
  asset_id    TEXT,                        -- при ready
  created_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS transfer_chunks (
  transfer_id TEXT NOT NULL,
  idx         INTEGER NOT NULL,
  received    INTEGER NOT NULL DEFAULT 0,  -- 0/1
  sha256      TEXT,                        -- опциональный хеш чанка (манифест)
  PRIMARY KEY (transfer_id, idx),
  FOREIGN KEY (transfer_id) REFERENCES transfers (id) ON DELETE CASCADE
);
