-- spec_14 §8: атрибуция температурного виджета — t° на момент показа. NULL, если
-- виджет не температурный или t° была неизвестна (играла база версии).
ALTER TABLE play_events ADD COLUMN played_temp_c REAL;
