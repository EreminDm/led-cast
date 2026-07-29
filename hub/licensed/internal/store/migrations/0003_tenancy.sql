-- spec_18 §11.4 — доступ клиентов в хаб: внешний идентификатор клиента,
-- реестр учётных записей и монотонный счётчик изменений.
--
-- Здесь ЖИЗНЕННЫЙ ЦИКЛ учёток: существует / отключена / роль / «выдан новый
-- временный пароль». Постоянного пароля суперадминка не знает никогда — его
-- задаёт клиент в хабе, и там же живёт его хэш (§5.2).

-- Внешний идентификатор клиента (§4.1): t_XXXXXXXXXXXX, Crockford Base32.
--
-- Не переиспользуем clients.id: он связал бы первичные ключи двух независимых
-- баз (восстановление одной из бэкапа рассинхронизирует обе), не переживает
-- план «несколько хабов» и угадываем, а идентификатор попадает в URL и логи.
--
-- NULL у существующих строк заполняет Go при старте: SQL не умеет чеканить
-- случайное значение построчно.
ALTER TABLE clients ADD COLUMN tenant_uid TEXT;
CREATE UNIQUE INDEX idx_clients_uid ON clients(tenant_uid) WHERE tenant_uid IS NOT NULL;

-- Учётные записи входа в хаб.
CREATE TABLE hub_accounts (
  id         TEXT PRIMARY KEY,                        -- u_XXXXXXXX
  client_id  INTEGER NOT NULL REFERENCES clients(id),
  login      TEXT NOT NULL UNIQUE,                    -- уникален глобально (§4.2)
  role       TEXT NOT NULL,                           -- admin | operator | viewer
  status     TEXT NOT NULL DEFAULT 'active',          -- active | disabled
  -- Эпоха пароля. Растёт ТОЛЬКО при сбросе. Смена пароля клиентом в хабе её не
  -- двигает — благодаря этому temp_hash ниже никогда не переприменяется и не
  -- может молча вернуть старый временный пароль в строй (§5.2).
  pw_epoch   INTEGER NOT NULL DEFAULT 1,
  -- Argon2id-хэш ВРЕМЕННОГО пароля. Сам пароль показывается один раз и нигде
  -- не сохраняется: дамп licensed.db не даёт входа в хаб (§1, инвариант 3).
  temp_hash  TEXT NOT NULL,
  note       TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  -- rev — номер последнего изменения этой строки по общему счётчику ниже.
  rev        INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_hub_accounts_client ON hub_accounts(client_id);
CREATE INDEX idx_hub_accounts_rev ON hub_accounts(rev);

-- Роспись учёток, заведённых АДМИНОМ КЛИЕНТА в самом хабе (§9.3, правило 5).
--
-- Суперадминка их не чеканила, но обязана видеть: иначе у владельца слепое
-- пятно — часть людей с доступом к контуру ему неизвестна. Хаб присылает их
-- при каждой синхронизации, здесь они только зеркалятся.
CREATE TABLE hub_local_accounts (
  hub_id        TEXT NOT NULL,
  id            TEXT NOT NULL,
  client_id     INTEGER NOT NULL REFERENCES clients(id),
  login         TEXT NOT NULL,
  role          TEXT NOT NULL,
  status        TEXT NOT NULL,
  must_change   INTEGER NOT NULL DEFAULT 0,
  last_login_at TEXT NOT NULL DEFAULT '',
  seen_at       TEXT NOT NULL,
  PRIMARY KEY (hub_id, id)
);
CREATE INDEX idx_hub_local_client ON hub_local_accounts(client_id);

-- Глобальный монотонный счётчик изменений.
--
-- Именно счётчик, а не время: часы могут прыгнуть назад (переезд, NTP,
-- виртуалка), и тогда хаб пропустил бы изменения навсегда. Счётчик не прыгает.
CREATE TABLE sequences (
  name  TEXT PRIMARY KEY,
  value INTEGER NOT NULL DEFAULT 0
);
INSERT OR IGNORE INTO sequences (name, value) VALUES ('accounts_rev', 0);

-- Состояние удаления контура клиента (§9.6).
--
-- Удаление исполняет ХАБ (данные там), поэтому оно асинхронно: суперадминка
-- ставит отметку, хаб забирает её опросом и подтверждает выполнение. Владелец
-- обязан видеть, что операция не закончена, а не догадываться.
ALTER TABLE clients ADD COLUMN delete_requested_at TEXT;
ALTER TABLE clients ADD COLUMN deleted_at TEXT;
