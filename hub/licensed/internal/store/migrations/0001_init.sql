-- spec_17 §11.1 — реестр лицензий, клиентов, инстансов и событий.
--
-- Разделение licenses.status и licenses.state намеренное:
--   status — решение владельца (active | suspended | revoked), меняется руками;
--   state  — наблюдение детектора (ok | suspect | conflict), меняется само.
-- Смешивать их нельзя: отозванная лицензия не «конфликтует», а конфликтующая
-- не «отозвана», и в журнале это должны быть разные события.

CREATE TABLE clients (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  name       TEXT NOT NULL UNIQUE,
  contact    TEXT NOT NULL DEFAULT '',
  note       TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  archived   INTEGER NOT NULL DEFAULT 0   -- не удаляем: за клиентом висит история
);

CREATE TABLE licenses (
  key               TEXT PRIMARY KEY,     -- LC-XXXXX-XXXXX-XXXXX, нормализованный
  client_id         INTEGER NOT NULL REFERENCES clients(id),
  status            TEXT NOT NULL,        -- active | suspended | revoked
  state             TEXT NOT NULL,        -- ok | suspect | conflict
  enforcement       TEXT NOT NULL,        -- freeze | blackout
  label             TEXT NOT NULL,
  issued_at         TEXT NOT NULL,
  expires_at        TEXT,                 -- NULL = бессрочная
  bound_player      TEXT,                 -- жёсткая привязка (§2.1); NULL = ждём TOFU
  bound_at          TEXT,
  suspect_since     TEXT,                 -- когда заметили второй инстанс
  suspect_incumbent TEXT,                 -- какой инстанс был тут до него
  note              TEXT NOT NULL DEFAULT ''
);

CREATE INDEX idx_licenses_client ON licenses(client_id);
CREATE INDEX idx_licenses_state  ON licenses(state) WHERE state <> 'ok';
CREATE INDEX idx_licenses_bound  ON licenses(bound_player);

-- Живые процессы, предъявлявшие ключ. instance_id генерируется в память при
-- каждом старте плеера и на диск не пишется — это единственное, что отличает
-- клон от оригинала (§2.2).
CREATE TABLE license_instances (
  license_key   TEXT NOT NULL REFERENCES licenses(key) ON DELETE CASCADE,
  instance_id   TEXT NOT NULL,
  player_id     TEXT NOT NULL,
  hub_id        TEXT NOT NULL DEFAULT '',
  agent_version TEXT NOT NULL DEFAULT '',
  last_ip       TEXT NOT NULL DEFAULT '',
  first_seen    TEXT NOT NULL,
  last_seen     TEXT NOT NULL,
  PRIMARY KEY (license_key, instance_id)
);

CREATE INDEX idx_instances_last_seen ON license_instances(license_key, last_seen);

-- Append-only. Ничего не UPDATE и не DELETE: когда клиент позвонит со словами
-- «у меня всё погасло», единственное, что спасёт, — возможность прочитать, что
-- именно и когда произошло.
CREATE TABLE license_events (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  at          TEXT NOT NULL,
  license_key TEXT,
  kind        TEXT NOT NULL,
  instance_id TEXT,
  actor       TEXT NOT NULL DEFAULT '',
  detail      TEXT NOT NULL DEFAULT ''
);

CREATE INDEX idx_events_at      ON license_events(at DESC);
CREATE INDEX idx_events_license ON license_events(license_key, at DESC);
CREATE INDEX idx_events_kind    ON license_events(kind, license_key, instance_id, at DESC);

-- Сессии суперадминки (§9.2). Хранится ХЭШ токена, не сам токен.
CREATE TABLE sessions (
  token_hash TEXT PRIMARY KEY,
  created_at TEXT NOT NULL,
  last_seen  TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  ip         TEXT NOT NULL DEFAULT ''
);

-- Одноразовые коды восстановления (§9.5, уровень 1).
CREATE TABLE recovery_codes (
  code_hash TEXT PRIMARY KEY,
  used_at   TEXT
);
