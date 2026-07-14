-- spec_13 §4/§13: версии базового ролика (base) и альфа-слои (alpha) креатива
-- хранятся JSON-массивами. Legacy-колонки kind/asset_id/overlay_asset_id остаются
-- как зеркало Base[0]/Alpha[0] (NormalizeCreative) для компилятора плана
-- (store/compile.go) до перехода на v2. Пустой *_json → creativeFor синтезирует
-- Base/Alpha из legacy-колонок при чтении (бэкофилл не нужен).
ALTER TABLE creatives ADD COLUMN base_json  TEXT NOT NULL DEFAULT '';
ALTER TABLE creatives ADD COLUMN alpha_json TEXT NOT NULL DEFAULT '';
