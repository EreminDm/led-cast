-- spec_8: разрешение экрана и набор блоков (зон) плеера. Источник истины — hub;
-- плеер забирает их из плана и строит композицию. 0/0/'' = не задано (плеер
-- оставляет свою дефолтную композицию — обратная совместимость).
ALTER TABLE players ADD COLUMN width INTEGER NOT NULL DEFAULT 0;
ALTER TABLE players ADD COLUMN height INTEGER NOT NULL DEFAULT 0;
ALTER TABLE players ADD COLUMN blocks TEXT NOT NULL DEFAULT '';
