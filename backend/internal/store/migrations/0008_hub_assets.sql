-- spec_7.5: карта контент-адреса hub_sha256 → локальный assetId. При ingest плеер
-- нормализует файл, поэтому sha готового ассета ≠ sha из манифеста (spec_7.2) —
-- нужна явная привязка. Наличие строки ⇔ ассет hub-управляемый (ретеншн окна GC
-- трогает только их; локальная библиотека плеера не затрагивается).
CREATE TABLE hub_assets (
  hub_sha256 TEXT PRIMARY KEY,   -- sha из манифеста, контент-адрес
  asset_id   TEXT NOT NULL,      -- локальный assets.id после ingest
  name       TEXT,
  size       INTEGER,
  added_at   TEXT NOT NULL
);
