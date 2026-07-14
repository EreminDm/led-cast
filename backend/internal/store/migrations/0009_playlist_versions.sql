-- spec_13 §8/§9: слот плейлиста получает версии базового ролика (ротация по циклам)
-- и альфа-слои (fullscreen/adzone/regions) — как JSON. Legacy-колонки asset_id/
-- overlay/overlay_target остаются зеркалом Base[0]/Alpha[0] для фолбэка (§8.3).
ALTER TABLE playlist_items ADD COLUMN base_json TEXT NOT NULL DEFAULT '';
ALTER TABLE playlist_items ADD COLUMN alpha_json TEXT NOT NULL DEFAULT '';
