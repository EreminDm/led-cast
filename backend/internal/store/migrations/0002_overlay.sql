-- Альфа-оверлей у элемента плейлиста (играет одновременно с основным контентом).
-- overlay        — asset_id альфа-оверлея (alpha_video/PNG-альфа), пусто = нет;
-- overlay_target — куда показывать: 'ad_overlay' (над зоной ad) | 'fullscreen' (весь экран).
ALTER TABLE playlist_items ADD COLUMN overlay TEXT;
ALTER TABLE playlist_items ADD COLUMN overlay_target TEXT;
