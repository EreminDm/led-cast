-- Ревизия 2 spec_6 (§4.5): ролик жёстко привязан к партнёру + собственная
-- длительность показа (видео — из ffprobe, картинка — 5с по умолчанию).
-- Legacy-ассеты получают partner_id='' — в кампаниях не предлагаются.

ALTER TABLE assets ADD COLUMN partner_id TEXT NOT NULL DEFAULT '';
ALTER TABLE assets ADD COLUMN dur_sec INTEGER NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_assets_partner ON assets(partner_id);
