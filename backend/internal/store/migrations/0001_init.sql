-- Схема ledcast (§4.2). Один файл-миграция, применяется идемпотентно.
PRAGMA journal_mode = WAL;
PRAGMA foreign_keys = ON;

CREATE TABLE IF NOT EXISTS assets (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL,
  path TEXT NOT NULL,
  thumb TEXT,
  width INTEGER,
  height INTEGER,
  duration_s REAL,
  widget_url TEXT,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS playlists (
  id TEXT PRIMARY KEY,
  loop INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS playlist_items (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  playlist_id TEXT NOT NULL,
  asset_id TEXT NOT NULL,
  position INTEGER NOT NULL,
  dur_sec INTEGER,
  fit TEXT,
  FOREIGN KEY (playlist_id) REFERENCES playlists (id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_playlist_items_pl ON playlist_items (playlist_id, position);

CREATE TABLE IF NOT EXISTS compositions (
  id TEXT PRIMARY KEY,
  name TEXT,
  canvas_w INTEGER,
  canvas_h INTEGER
);

CREATE TABLE IF NOT EXISTS zones (
  id TEXT PRIMARY KEY,
  composition_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  x INTEGER, y INTEGER, w INTEGER, h INTEGER,
  playlist_id TEXT,
  FOREIGN KEY (composition_id) REFERENCES compositions (id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS layers (
  id TEXT PRIMARY KEY,
  composition_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  z INTEGER,
  target TEXT,
  source TEXT,
  opacity REAL,
  visible INTEGER,
  enter_kind TEXT, enter_dur INTEGER,
  exit_kind TEXT, exit_dur INTEGER,
  FOREIGN KEY (composition_id) REFERENCES compositions (id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS schedules (
  id TEXT PRIMARY KEY,
  composition_id TEXT NOT NULL,
  days TEXT,
  start TEXT,
  end TEXT,
  priority INTEGER DEFAULT 0
);
