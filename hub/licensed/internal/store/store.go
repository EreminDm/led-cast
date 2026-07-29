// Package store — SQLite-хранилище лицензионного сервиса (spec_17 §11.1).
// Чистый Go (modernc.org/sqlite, без cgo). Зеркалит подход hub/backend.
package store

import (
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"time"

	_ "modernc.org/sqlite"

	"ledcastlicensed/internal/model"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// ErrNotFound — запрошенной лицензии/клиента нет.
var ErrNotFound = errors.New("не найдено")

// Store оборачивает соединение с SQLite.
type Store struct {
	db *sql.DB
}

// Open открывает БД по пути и применяет миграции.
func Open(path string) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=journal_mode(WAL)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1) // SQLite + WAL: один писатель
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		return nil, err
	}
	// Внешние идентификаторы клиентов (spec_18 §4.1) — после миграций: SQL не
	// умеет чеканить случайное значение построчно.
	if err := s.EnsureTenantUIDs(); err != nil {
		return nil, err
	}
	return s, nil
}

// Close закрывает соединение.
func (s *Store) Close() error { return s.db.Close() }

// migrate применяет pending SQL-миграции из embed.FS в алфавитном порядке.
func (s *Store) migrate() error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		name TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	entries, err := fs.Glob(migrationsFS, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(entries)
	for _, name := range entries {
		var done int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE name = ?`, name).Scan(&done); err != nil {
			return err
		}
		if done > 0 {
			continue // уже применена (ALTER-миграции не идемпотентны)
		}
		b, err := migrationsFS.ReadFile(name)
		if err != nil {
			return err
		}
		if _, err := s.db.Exec(string(b)); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := s.db.Exec(`INSERT INTO schema_migrations (name, applied_at) VALUES (?, ?)`,
			name, time.Now().UTC().Format(time.RFC3339)); err != nil {
			return err
		}
	}
	return nil
}

// ts — единый формат времени в базе: RFC3339 в UTC.
func ts(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// --- Клиенты (§9.1) ---

// CreateClient заводит клиента и пишет событие.
func (s *Store) CreateClient(name, contact, note string, now time.Time) (model.Client, error) {
	// Внешний идентификатор чеканится ЗДЕСЬ, а не при старте сервиса
	// (spec_18 §4.1). EnsureTenantUIDs проходит по базе один раз при открытии и
	// клиента, заведённого позже, уже не увидит — такой клиент остался бы без
	// идентификатора, то есть невидимым для хаба, и это выяснилось бы только
	// при попытке выдать ему доступ.
	uid, err := NewTenantUID()
	if err != nil {
		return model.Client{}, err
	}
	res, err := s.db.Exec(`INSERT INTO clients (name, contact, note, created_at, tenant_uid) VALUES (?, ?, ?, ?, ?)`,
		name, contact, note, ts(now), uid)
	if err != nil {
		return model.Client{}, fmt.Errorf("создание клиента: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return model.Client{}, err
	}
	c := model.Client{ID: id, Name: name, Contact: contact, Note: note, CreatedAt: ts(now)}
	if err := s.AddEvent(model.Event{At: ts(now), Kind: model.EventClientCreated,
		Actor: "owner", Detail: name}); err != nil {
		return c, err
	}
	return c, nil
}

// GetClient возвращает клиента по id.
func (s *Store) GetClient(id int64) (model.Client, error) {
	var c model.Client
	var archived int
	err := s.db.QueryRow(`SELECT id, name, contact, note, COALESCE(tenant_uid,''), created_at, archived
		FROM clients WHERE id = ?`, id).
		Scan(&c.ID, &c.Name, &c.Contact, &c.Note, &c.TenantUID, &c.CreatedAt, &archived)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	c.Archived = archived != 0
	return c, err
}

// ListClients возвращает всех клиентов по имени.
func (s *Store) ListClients() ([]model.Client, error) {
	rows, err := s.db.Query(`SELECT id, name, contact, note, COALESCE(tenant_uid,''), created_at, archived
		FROM clients ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Client
	for rows.Next() {
		var c model.Client
		var archived int
		if err := rows.Scan(&c.ID, &c.Name, &c.Contact, &c.Note, &c.TenantUID, &c.CreatedAt, &archived); err != nil {
			return nil, err
		}
		c.Archived = archived != 0
		out = append(out, c)
	}
	return out, rows.Err()
}

// --- Лицензии ---

// nullable превращает пустую строку в NULL — чтобы «нет значения» в базе было
// одним понятием, а не двумя (” и NULL).
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func str(ns sql.NullString) string {
	if ns.Valid {
		return ns.String
	}
	return ""
}

const licenseCols = `key, client_id, status, state, enforcement, label, issued_at,
	expires_at, bound_player, bound_at, suspect_since, suspect_incumbent, note`

func scanLicense(sc interface{ Scan(...any) error }) (model.License, error) {
	var l model.License
	var expires, bound, boundAt, suspSince, suspInc sql.NullString
	err := sc.Scan(&l.Key, &l.ClientID, &l.Status, &l.State, &l.Enforcement, &l.Label,
		&l.IssuedAt, &expires, &bound, &boundAt, &suspSince, &suspInc, &l.Note)
	if err != nil {
		return l, err
	}
	l.ExpiresAt, l.BoundPlayer, l.BoundAt = str(expires), str(bound), str(boundAt)
	l.SuspectSince, l.SuspectIncumbent = str(suspSince), str(suspInc)
	return l, nil
}

// CreateLicense сохраняет выпущенную лицензию.
func (s *Store) CreateLicense(l model.License, now time.Time) error {
	_, err := s.db.Exec(`INSERT INTO licenses (`+licenseCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		l.Key, l.ClientID, l.Status, l.State, l.Enforcement, l.Label, l.IssuedAt,
		nullable(l.ExpiresAt), nullable(l.BoundPlayer), nullable(l.BoundAt),
		nullable(l.SuspectSince), nullable(l.SuspectIncumbent), l.Note)
	if err != nil {
		return fmt.Errorf("создание лицензии: %w", err)
	}
	return s.AddEvent(model.Event{At: ts(now), LicenseKey: l.Key, Kind: model.EventIssued,
		Actor: "owner", Detail: l.Label})
}

// GetLicense возвращает лицензию по нормализованному ключу.
func (s *Store) GetLicense(key string) (model.License, error) {
	row := s.db.QueryRow(`SELECT `+licenseCols+` FROM licenses WHERE key = ?`, key)
	l, err := scanLicense(row)
	if errors.Is(err, sql.ErrNoRows) {
		return l, ErrNotFound
	}
	return l, err
}

// ListLicenses возвращает все лицензии: конфликтующие первыми (это то, что
// требует решения сегодня), дальше по дате выпуска.
func (s *Store) ListLicenses() ([]model.License, error) {
	rows, err := s.db.Query(`SELECT ` + licenseCols + ` FROM licenses
		ORDER BY (state = 'conflict') DESC, issued_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.License
	for rows.Next() {
		l, err := scanLicense(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// SetLicenseStatus меняет решение владельца (active/suspended/revoked).
func (s *Store) SetLicenseStatus(key, status, actor, detail string, now time.Time) error {
	res, err := s.db.Exec(`UPDATE licenses SET status = ? WHERE key = ?`, status, key)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	kind := map[string]string{
		model.StatusRevoked:   model.EventRevoked,
		model.StatusSuspended: model.EventSuspended,
		model.StatusActive:    model.EventResumed,
	}[status]
	return s.AddEvent(model.Event{At: ts(now), LicenseKey: key, Kind: kind, Actor: actor, Detail: detail})
}

// SetLicenseState фиксирует наблюдение детектора (§6). События пишет вызывающий:
// только он знает, был ли это переход или подтверждение прежнего состояния.
func (s *Store) SetLicenseState(key, state, suspectSince, suspectIncumbent string) error {
	_, err := s.db.Exec(`UPDATE licenses SET state = ?, suspect_since = ?, suspect_incumbent = ?
		WHERE key = ?`, state, nullable(suspectSince), nullable(suspectIncumbent), key)
	return err
}

// BindLicense замыкает лицензию на player_id (§2.1) — при выпуске или TOFU.
func (s *Store) BindLicense(key, playerID string, now time.Time, kind, actor, detail string) error {
	res, err := s.db.Exec(`UPDATE licenses SET bound_player = ?, bound_at = ? WHERE key = ?`,
		playerID, ts(now), key)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return s.AddEvent(model.Event{At: ts(now), LicenseKey: key, Kind: kind,
		Actor: actor, Detail: detail})
}

// SetExpiry меняет срок действия. Пустая строка = сделать бессрочной.
func (s *Store) SetExpiry(key, expiresAt, actor string, now time.Time) error {
	res, err := s.db.Exec(`UPDATE licenses SET expires_at = ? WHERE key = ?`,
		nullable(expiresAt), key)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	detail := "бессрочная"
	if expiresAt != "" {
		detail = "до " + expiresAt
	}
	return s.AddEvent(model.Event{At: ts(now), LicenseKey: key,
		Kind: model.EventExtended, Actor: actor, Detail: detail})
}

// SetEnforcement переключает freeze/blackout по конкретной лицензии (§8).
func (s *Store) SetEnforcement(key, mode string, now time.Time) error {
	res, err := s.db.Exec(`UPDATE licenses SET enforcement = ? WHERE key = ?`, mode, key)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return s.AddEvent(model.Event{At: ts(now), LicenseKey: key,
		Kind: model.EventEnforcementChange, Actor: "owner", Detail: mode})
}

// --- Инстансы (§6) ---

// TouchInstance отмечает, что инстанс жив. Первый контакт запоминается
// отдельно: в карточке конфликта нужно видеть, кто из двух появился раньше.
func (s *Store) TouchInstance(in model.Instance, now time.Time) error {
	_, err := s.db.Exec(`INSERT INTO license_instances
		(license_key, instance_id, player_id, hub_id, agent_version, last_ip, first_seen, last_seen)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(license_key, instance_id) DO UPDATE SET
			player_id = excluded.player_id,
			hub_id = excluded.hub_id,
			agent_version = excluded.agent_version,
			last_ip = excluded.last_ip,
			last_seen = excluded.last_seen`,
		in.LicenseKey, in.InstanceID, in.PlayerID, in.HubID, in.AgentVersion, in.LastIP,
		ts(now), ts(now))
	return err
}

// LiveInstances возвращает инстансы, отзывавшиеся не раньше since.
func (s *Store) LiveInstances(key string, since time.Time) ([]model.Instance, error) {
	rows, err := s.db.Query(`SELECT license_key, instance_id, player_id, hub_id,
		agent_version, last_ip, first_seen, last_seen
		FROM license_instances WHERE license_key = ? AND last_seen >= ?
		ORDER BY last_seen DESC`, key, ts(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Instance
	for rows.Next() {
		var in model.Instance
		if err := rows.Scan(&in.LicenseKey, &in.InstanceID, &in.PlayerID, &in.HubID,
			&in.AgentVersion, &in.LastIP, &in.FirstSeen, &in.LastSeen); err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

// AllInstances возвращает все известные инстансы лицензии — для карточки
// конфликта, где нужно и то, что уже умолкло.
func (s *Store) AllInstances(key string) ([]model.Instance, error) {
	return s.LiveInstances(key, time.Time{})
}

// PruneInstances вычёркивает инстансы, молчащие дольше окна активности.
func (s *Store) PruneInstances(key string, before time.Time) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM license_instances WHERE license_key = ? AND last_seen < ?`,
		key, ts(before))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DropInstances вычёркивает все инстансы кроме keep — ручное разрешение
// конфликта «признать этот» (§6.3).
func (s *Store) DropInstances(key, keep string) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM license_instances WHERE license_key = ? AND instance_id <> ?`,
		key, keep)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ResolveConflict закрепляет один инстанс и снимает конфликт (§6.3).
//
// Нужно для честного случая: клиент перенёс экран на новое железо, а старый
// ящик остался включённым в углу и продолжает стучаться. Без этой кнопки
// такое чинится только выездом на объект.
//
// Всё делается одной транзакцией: если оборвать посередине, лицензия осталась
// бы в состоянии ok с двумя живыми инстансами — то есть конфликт был бы снят,
// но не разрешён, и детектор объявил бы его заново через минуту.
func (s *Store) ResolveConflict(key, keepInstance string, now time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM license_instances
		WHERE license_key = ? AND instance_id = ?`, key, keepInstance).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: инстанс %s не числится за лицензией", ErrNotFound, keepInstance)
	}
	dropped, err := tx.Exec(`DELETE FROM license_instances
		WHERE license_key = ? AND instance_id <> ?`, key, keepInstance)
	if err != nil {
		return err
	}
	cnt, _ := dropped.RowsAffected()

	if _, err := tx.Exec(`UPDATE licenses
		SET state = ?, suspect_since = NULL, suspect_incumbent = NULL
		WHERE key = ?`, model.StateOK, key); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO license_events (at, license_key, kind, instance_id, actor, detail)
		VALUES (?, ?, ?, ?, ?, ?)`,
		ts(now), key, model.EventConflictResolved, keepInstance, "owner",
		fmt.Sprintf("признан один инстанс, вычеркнуто: %d", cnt)); err != nil {
		return err
	}
	return tx.Commit()
}

// ConflictedLicenses — лицензии, требующие решения сегодня.
func (s *Store) ConflictedLicenses() ([]model.License, error) {
	rows, err := s.db.Query(`SELECT `+licenseCols+` FROM licenses WHERE state = ? ORDER BY key`,
		model.StateConflict)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.License
	for rows.Next() {
		l, err := scanLicense(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// --- Журнал ---

// AddEvent добавляет запись. Журнал только растёт (§11.1).
func (s *Store) AddEvent(e model.Event) error {
	_, err := s.db.Exec(`INSERT INTO license_events (at, license_key, kind, instance_id, actor, detail)
		VALUES (?, ?, ?, ?, ?, ?)`,
		e.At, nullable(e.LicenseKey), e.Kind, nullable(e.InstanceID), e.Actor, e.Detail)
	return err
}

// AddEventThrottled пишет событие, только если такого же (ключ + вид +
// инстанс) не было в пределах within.
//
// Нужно для повторяющихся отказов: неверно настроенный экран стучится каждые
// пять минут, и без ограничителя журнал за сутки превратился бы в 288
// одинаковых строк, похоронив под собой всё, ради чего он заведён.
func (s *Store) AddEventThrottled(e model.Event, now time.Time, within time.Duration) error {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM license_events
		WHERE kind = ? AND license_key IS ? AND instance_id IS ? AND at >= ?`,
		e.Kind, nullable(e.LicenseKey), nullable(e.InstanceID), ts(now.Add(-within))).Scan(&n)
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	return s.AddEvent(e)
}

// HasEvent сообщает, было ли по лицензии событие такого вида хоть раз.
// Нужно для однократных отметок вроде «первая активация».
func (s *Store) HasEvent(key, kind string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM license_events WHERE license_key = ? AND kind = ?`,
		key, kind).Scan(&n)
	return n > 0, err
}

// Events возвращает последние записи журнала: по одной лицензии (key != "")
// либо по всем.
func (s *Store) Events(key string, limit int) ([]model.Event, error) {
	if limit <= 0 {
		limit = 200
	}
	var (
		rows *sql.Rows
		err  error
	)
	if key == "" {
		rows, err = s.db.Query(`SELECT id, at, license_key, kind, instance_id, actor, detail
			FROM license_events ORDER BY at DESC, id DESC LIMIT ?`, limit)
	} else {
		rows, err = s.db.Query(`SELECT id, at, license_key, kind, instance_id, actor, detail
			FROM license_events WHERE license_key = ? ORDER BY at DESC, id DESC LIMIT ?`, key, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Event
	for rows.Next() {
		var e model.Event
		var lk, inst sql.NullString
		if err := rows.Scan(&e.ID, &e.At, &lk, &e.Kind, &inst, &e.Actor, &e.Detail); err != nil {
			return nil, err
		}
		e.LicenseKey, e.InstanceID = str(lk), str(inst)
		out = append(out, e)
	}
	return out, rows.Err()
}
