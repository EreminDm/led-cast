-- spec_7.4: недельный план от hub (pull-раздача). Singleton-строка — источник
-- истины сырой бандл (raw, формат spec_7.2); отдельные колонки для быстрых
-- проверок/дебага. Плеер играет последний известный план даже при оффлайне hub.
CREATE TABLE hub_plan (
  id            INTEGER PRIMARY KEY CHECK (id = 1),  -- singleton
  revision      TEXT NOT NULL,
  generated_at  TEXT NOT NULL,
  server_utc    TEXT NOT NULL,   -- serverTime.utc из бандла (spec_7.1)
  tz            TEXT NOT NULL,
  horizon_days  INTEGER NOT NULL,
  raw           TEXT NOT NULL,   -- полный JSON бандла (spec_7.2)
  fetched_at    TEXT NOT NULL,   -- когда плеер применил
  updated_at    TEXT NOT NULL
);
