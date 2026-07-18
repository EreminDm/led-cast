-- spec_15 §6: IANA-таймзона экрана для местного времени виджетов (time_of_day).
-- Пусто => используется TZ парка (settings.tz). Хаб штампует её в план (§5).
ALTER TABLE players ADD COLUMN timezone TEXT;
