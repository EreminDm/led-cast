-- spec_17 §11.2 — лицензия экрана.
--
-- license_key задаёт оператор (уезжает в /provision → LEDCAST_LICENSE_KEY на
-- экране); остальные три поля — КЭШ вердикта лицензионного сервиса, который hub
-- получает, ретранслируя хартбиты плеера.
--
-- Кэш нужен затем, что гейт на GET /plan (§8.1) обязан отвечать мгновенно и не
-- ходить в лицензионный сервис на каждый поллинг парка. Плюс при недоступном
-- сервисе hub продолжает раздавать планы по последнему известному вердикту, а
-- не встаёт — падение лицензирования не имеет права останавливать раздачу.
ALTER TABLE players ADD COLUMN license_key TEXT NOT NULL DEFAULT '';
ALTER TABLE players ADD COLUMN license_state TEXT NOT NULL DEFAULT '';
ALTER TABLE players ADD COLUMN license_checked_at TEXT NOT NULL DEFAULT '';
ALTER TABLE players ADD COLUMN license_expires_at TEXT NOT NULL DEFAULT '';
