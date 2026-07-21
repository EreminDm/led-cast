-- spec_17 §11.3 — действующая аренда лицензии.
--
-- Singleton-строка, как hub_plan: у плеера одна лицензия, как и один хаб.
--
-- Аренда хранится, чтобы пережить перезапуск: она привязана к player_id, а не к
-- instance_id (§7.3), и потому остаётся действительной после рестарта. Иначе
-- перезагрузка в офлайне обнуляла бы разрешение и морозила экран ровно тогда,
-- когда он и так отрезан от сети.
--
-- raw хранит БАЙТЫ аренды ровно как они пришли: подпись считается по
-- конкретному представлению, и пересборка JSON её сломает.
CREATE TABLE license_lease (
  id          INTEGER PRIMARY KEY CHECK (id = 1),
  raw         TEXT NOT NULL,  -- тело аренды как пришло
  sig         TEXT NOT NULL,  -- base64 Ed25519
  license_key TEXT NOT NULL,
  expires_at  TEXT NOT NULL,
  enforcement TEXT NOT NULL,
  updated_at  TEXT NOT NULL
);
