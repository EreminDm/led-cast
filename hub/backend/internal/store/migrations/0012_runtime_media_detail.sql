-- spec_11: детализация прогресса загрузки в снапшоте рантайма плеера.
-- Байтовый прогресс окна недели + компактная карта НЕ-готовых ассетов (JSON
-- notReady[{sha,state,percent}]) — для байтового % в дашборде и модалки слотов.
ALTER TABLE player_runtime ADD COLUMN media_bytes_ready INTEGER NOT NULL DEFAULT 0;
ALTER TABLE player_runtime ADD COLUMN media_bytes_total INTEGER NOT NULL DEFAULT 0;
ALTER TABLE player_runtime ADD COLUMN media_detail       TEXT    NOT NULL DEFAULT '';
