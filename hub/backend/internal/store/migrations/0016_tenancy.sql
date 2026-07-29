-- spec_18 §11.1 — многоклиентность хаба: тенанты, учётные записи, журнал.
--
-- Схема здесь только создаётся. Посев тенанта и бэкофилл существующих строк
-- (spec_18 §12) делает Go сразу после миграций: SQL не умеет ни читать
-- окружение, ни чеканить случайный идентификатор, а тенант обязан получить
-- и то, и другое.
--
-- Миграция аддитивна (только CREATE TABLE и ADD COLUMN): старый бинарь
-- поднимается на новой базе и игнорирует новые колонки. Это единственный
-- безопасный путь назад, если выкат пойдёт не так.

-- Тенант = клиент (spec_18 §4.1). Идентификатор чеканит суперадминка; хаб
-- получает его при синхронизации или при посеве.
CREATE TABLE tenants (
  id           TEXT PRIMARY KEY,                -- t_XXXXXXXXXXXX
  name         TEXT NOT NULL,
  status       TEXT NOT NULL DEFAULT 'active',  -- active | suspended | deleted (надгробие, §9.6)
  -- Квота экранов (§9.5) = число активных лицензий клиента. -1 = ещё не узнали:
  -- отличать «квота ноль» от «квоты не знаем» обязательно, иначе холодный старт
  -- при недоступном лицензионном сервисе запретит заводить экраны вообще.
  screen_quota INTEGER NOT NULL DEFAULT -1,
  rev          INTEGER NOT NULL DEFAULT 0,      -- ревизия из суперадминки
  created_at   TEXT NOT NULL
);

-- Учётная запись входа в хаб (§4.2). Принадлежит ровно одному тенанту:
-- межтенантных пользователей не бывает.
CREATE TABLE users (
  id            TEXT PRIMARY KEY,          -- u_XXXXXXXX
  tenant_id     TEXT NOT NULL REFERENCES tenants(id),
  -- Логин уникален глобально, а не внутри тенанта: иначе форма входа обязана
  -- спрашивать ещё и клиента — лишний шаг и подсказка перебирающему.
  login         TEXT NOT NULL UNIQUE,
  role          TEXT NOT NULL,             -- admin | operator | viewer
  status        TEXT NOT NULL,             -- active | disabled
  -- ТЕКУЩИЙ секрет: временный из суперадминки либо выбранный клиентом (§5.2).
  password_hash TEXT NOT NULL,
  -- Последняя применённая эпоха пароля. Смена пароля клиентом её НЕ двигает —
  -- поэтому временный хэш из суперадминки не может переприменяться (§5.2).
  pw_epoch      INTEGER NOT NULL DEFAULT 0,
  must_change   INTEGER NOT NULL DEFAULT 1,
  origin        TEXT NOT NULL,             -- superadmin | tenant (кто завёл, §9.3)
  -- Второй фактор (§7.6). Пусто = выключен; включает сам пользователь.
  totp_secret    TEXT NOT NULL DEFAULT '',
  totp_last_step INTEGER NOT NULL DEFAULT 0,  -- одноразовость подсмотренного кода
  rev           INTEGER NOT NULL DEFAULT 0,
  created_at    TEXT NOT NULL,
  last_login_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_users_tenant ON users(tenant_id);

-- Сессия. В базе лежит ХЭШ токена: сам токен есть только у браузера (§7.1).
CREATE TABLE user_sessions (
  token_hash TEXT PRIMARY KEY,
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at TEXT NOT NULL,
  last_seen  TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  ip         TEXT NOT NULL DEFAULT '',
  user_agent TEXT NOT NULL DEFAULT '',
  kind       TEXT NOT NULL DEFAULT 'user'  -- user | owner_view (§10)
);
CREATE INDEX idx_user_sessions_user ON user_sessions(user_id);

-- Журнал (§7.5). Append-only ПО КОНТРАКТУ: ничего не UPDATE и не DELETE.
-- Когда клиент позвонит со словами «у меня пропала кампания», единственное,
-- что на это ответит, — эта таблица.
CREATE TABLE hub_events (
  id        INTEGER PRIMARY KEY AUTOINCREMENT,
  at        TEXT NOT NULL,
  tenant_id TEXT NOT NULL DEFAULT '',   -- пусто = событие уровня хаба
  user_id   TEXT NOT NULL DEFAULT '',
  kind      TEXT NOT NULL,
  target    TEXT NOT NULL DEFAULT '',   -- id объекта
  ip        TEXT NOT NULL DEFAULT '',
  detail    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_hub_events_tenant ON hub_events(tenant_id, id DESC);

-- Тенант на владеющих сущностях (§11.1).
--
-- DEFAULT '' обязателен: SQLite не умеет ALTER TABLE ADD COLUMN NOT NULL без
-- DEFAULT. Непустота обеспечивается бэкофиллом (§12), слоем Scoped (§6.2) и
-- проверкой целостности при старте — хаб не поднимается, если осталась хоть
-- одна строка с пустым тенантом.
--
-- creatives, campaign_targets, player_assets, player_runtime и sync_state
-- колонку НЕ получают: они висят на владельце через campaign_id / player_id и
-- достаются только через уже отфильтрованного родителя. Дублировать тенанта
-- туда — значит завести второй источник истины, который однажды разъедется.
ALTER TABLE players   ADD COLUMN tenant_id TEXT NOT NULL DEFAULT '';
ALTER TABLE partners  ADD COLUMN tenant_id TEXT NOT NULL DEFAULT '';
ALTER TABLE assets    ADD COLUMN tenant_id TEXT NOT NULL DEFAULT '';
ALTER TABLE campaigns ADD COLUMN tenant_id TEXT NOT NULL DEFAULT '';

CREATE INDEX idx_players_tenant   ON players(tenant_id);
CREATE INDEX idx_partners_tenant  ON partners(tenant_id);
CREATE INDEX idx_assets_tenant    ON assets(tenant_id);
CREATE INDEX idx_campaigns_tenant ON campaigns(tenant_id);
