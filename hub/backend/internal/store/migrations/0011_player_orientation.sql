-- spec_9: ориентация раскладки блоков экрана (vertical|horizontal|'' = авто).
-- Доли блоков (pct) хранятся в расширенном формате колонки players.blocks
-- (kind:pct, обратно совместимо со spec_8 'kind' без доли).
ALTER TABLE players ADD COLUMN orientation TEXT NOT NULL DEFAULT '';
