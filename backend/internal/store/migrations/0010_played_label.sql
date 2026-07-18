-- spec_15 §10: атрибуция сыгравшего ролика при виджете — ярлык окна (напр. «Утро»).
-- Проигранный asset_id уже пишется в asset_id/asset_name (реально сыгравшая версия/
-- окно); played_label добавляет человекочитаемый ярлык окна виджета.
ALTER TABLE play_events ADD COLUMN played_label TEXT;
