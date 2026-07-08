-- spec_7.1: настройки hub (key/value) — TZ парка и ручная коррекция часов.
-- key/value, чтобы дальше в серии дописывать ключи без новых миграций
-- (public_base_url, plan_horizon_days — spec_7.2 и т.д.).

CREATE TABLE settings (
  key        TEXT PRIMARY KEY,
  value      TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

INSERT OR IGNORE INTO settings (key, value, updated_at) VALUES
  ('tz',               'Asia/Almaty', '1970-01-01T00:00:00Z'),
  ('clock_offset_sec', '0',           '1970-01-01T00:00:00Z');
