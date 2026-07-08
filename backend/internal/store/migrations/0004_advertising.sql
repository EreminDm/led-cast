-- Рекламная атрибуция (spec_5 §5.3): реестр партнёров + привязка на слотах.
CREATE TABLE IF NOT EXISTS partners (
  id   TEXT PRIMARY KEY,
  name TEXT NOT NULL
);

ALTER TABLE playlist_items ADD COLUMN creative_id TEXT;
ALTER TABLE playlist_items ADD COLUMN partner_id TEXT;
ALTER TABLE playlist_items ADD COLUMN contract_slot_id TEXT;
