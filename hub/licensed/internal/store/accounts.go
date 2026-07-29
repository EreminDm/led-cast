package store

// Учётные записи клиентов в хабе (spec_18 §5.2, §11.4).
//
// Здесь живёт ЖИЗНЕННЫЙ ЦИКЛ: кто существует, с какой ролью, включён ли,
// и «выдан ли новый временный пароль». Постоянного пароля суперадминка не
// знает никогда — его задаёт клиент в хабе, и хэш живёт там.
//
// Стык — монотонный счётчик pw_epoch: он растёт только при сбросе, поэтому
// temp_hash не может переприменяться и молча вернуть старый пароль в строй.

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"ledcastlicensed/internal/model"
)

// ErrLoginTaken — логин занят (он уникален глобально по всем клиентам, §4.2).
var ErrLoginTaken = errors.New("логин уже занят")

// crockford — алфавит без I, L, O, U: идентификаторы диктуют по телефону и
// вписывают в .env руками (тот же выбор, что у лицензионных ключей).
const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

func randomID(prefix string, n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("store: идентификатор: %w", err)
	}
	var sb strings.Builder
	sb.WriteString(prefix)
	for _, b := range buf {
		sb.WriteByte(crockford[int(b)%32])
	}
	return sb.String(), nil
}

// NewTenantUID чеканит внешний идентификатор клиента: t_7K4NP9WQ2MXR.
func NewTenantUID() (string, error) { return randomID("t_", 12) }

// NewAccountID чеканит идентификатор учётки: u_3F8K2NPQ.
func NewAccountID() (string, error) { return randomID("u_", 8) }

// nextRev увеличивает глобальный счётчик изменений и возвращает новое значение.
//
// Счётчик, а не время: часы могут прыгнуть назад (переезд, NTP, виртуалка), и
// тогда хаб пропустил бы изменения навсегда.
func (s *Store) nextRev(tx *sql.Tx) (int64, error) {
	if _, err := tx.Exec(`UPDATE sequences SET value = value + 1 WHERE name = 'accounts_rev'`); err != nil {
		return 0, err
	}
	var v int64
	err := tx.QueryRow(`SELECT value FROM sequences WHERE name = 'accounts_rev'`).Scan(&v)
	return v, err
}

// CurrentRev — текущее значение счётчика.
func (s *Store) CurrentRev() (int64, error) {
	var v int64
	err := s.db.QueryRow(`SELECT value FROM sequences WHERE name = 'accounts_rev'`).Scan(&v)
	return v, err
}

// EnsureTenantUIDs проставляет внешние идентификаторы клиентам, у которых их
// ещё нет. Вызывается при старте: миграция этого сделать не может — SQL не
// умеет чеканить случайное значение построчно.
func (s *Store) EnsureTenantUIDs() error {
	rows, err := s.db.Query(`SELECT id FROM clients WHERE tenant_uid IS NULL OR tenant_uid = ''`)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		uid, err := NewTenantUID()
		if err != nil {
			return err
		}
		if _, err := s.db.Exec(`UPDATE clients SET tenant_uid = ? WHERE id = ?`, uid, id); err != nil {
			return err
		}
	}
	return nil
}

// TenantUID возвращает внешний идентификатор клиента.
func (s *Store) TenantUID(clientID int64) (string, error) {
	var uid sql.NullString
	err := s.db.QueryRow(`SELECT tenant_uid FROM clients WHERE id = ?`, clientID).Scan(&uid)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return uid.String, err
}

// --- Учётные записи ---

const accountCols = `id, client_id, login, role, status, pw_epoch, temp_hash, note, created_at, rev`

func scanAccount(sc interface{ Scan(...any) error }) (model.HubAccount, error) {
	var a model.HubAccount
	err := sc.Scan(&a.ID, &a.ClientID, &a.Login, &a.Role, &a.Status,
		&a.PwEpoch, &a.TempHash, &a.Note, &a.CreatedAt, &a.Rev)
	return a, err
}

// CreateHubAccount заводит учётку и двигает счётчик — чтобы хаб её забрал.
func (s *Store) CreateHubAccount(a model.HubAccount, now time.Time) (model.HubAccount, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return a, err
	}
	defer tx.Rollback()

	rev, err := s.nextRev(tx)
	if err != nil {
		return a, err
	}
	a.Rev = rev
	a.CreatedAt = ts(now)
	if a.Status == "" {
		a.Status = model.AccountActive
	}
	if a.PwEpoch == 0 {
		a.PwEpoch = 1
	}
	_, err = tx.Exec(`INSERT INTO hub_accounts (`+accountCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.ClientID, a.Login, a.Role, a.Status, a.PwEpoch, a.TempHash,
		a.Note, a.CreatedAt, a.Rev)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return a, ErrLoginTaken
		}
		return a, err
	}
	return a, tx.Commit()
}

// GetHubAccount читает учётку по id.
func (s *Store) GetHubAccount(id string) (model.HubAccount, error) {
	a, err := scanAccount(s.db.QueryRow(`SELECT `+accountCols+` FROM hub_accounts WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

// ListHubAccounts — учётки клиента.
func (s *Store) ListHubAccounts(clientID int64) ([]model.HubAccount, error) {
	rows, err := s.db.Query(`SELECT `+accountCols+` FROM hub_accounts WHERE client_id = ? ORDER BY login`, clientID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.HubAccount{}
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AccountsSince — учётки, изменённые после rev. Это и есть дельта для хаба.
func (s *Store) AccountsSince(rev int64) ([]model.HubAccount, error) {
	rows, err := s.db.Query(`SELECT `+accountCols+` FROM hub_accounts WHERE rev > ? ORDER BY rev`, rev)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.HubAccount{}
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ResetHubAccountPassword ставит новый временный хэш и ДВИГАЕТ ЭПОХУ.
//
// Именно эпоха отличает сброс от обычной смены пароля клиентом (§5.2): хаб
// применяет temp_hash, только когда эпоха выросла.
func (s *Store) ResetHubAccountPassword(id, tempHash string) error {
	return s.bumpAccount(id, func(tx *sql.Tx, rev int64) error {
		res, err := tx.Exec(`UPDATE hub_accounts
			SET temp_hash = ?, pw_epoch = pw_epoch + 1, rev = ? WHERE id = ?`, tempHash, rev, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// SetHubAccountStatus включает или отключает учётку.
func (s *Store) SetHubAccountStatus(id, status string) error {
	return s.bumpAccount(id, func(tx *sql.Tx, rev int64) error {
		res, err := tx.Exec(`UPDATE hub_accounts SET status = ?, rev = ? WHERE id = ?`, status, rev, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// SetHubAccountRole меняет роль.
func (s *Store) SetHubAccountRole(id, role string) error {
	return s.bumpAccount(id, func(tx *sql.Tx, rev int64) error {
		res, err := tx.Exec(`UPDATE hub_accounts SET role = ?, rev = ? WHERE id = ?`, role, rev, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// bumpAccount — общий каркас: взять новую ревизию и применить изменение под ней.
func (s *Store) bumpAccount(_ string, fn func(*sql.Tx, int64) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rev, err := s.nextRev(tx)
	if err != nil {
		return err
	}
	if err := fn(tx, rev); err != nil {
		return err
	}
	return tx.Commit()
}

// --- Роспись учёток, заведённых в самом хабе (§9.3) ---

// SyncLocalAccounts заменяет роспись хаба целиком.
//
// Целиком, а не по одной: роспись — это снимок состояния хаба на момент
// синхронизации. Удалённая там учётка обязана исчезнуть и здесь, иначе владелец
// будет видеть людей, которых давно нет.
func (s *Store) SyncLocalAccounts(hubID string, accs []model.HubLocalAccount, now time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM hub_local_accounts WHERE hub_id = ?`, hubID); err != nil {
		return err
	}
	for _, a := range accs {
		must := 0
		if a.MustChange {
			must = 1
		}
		if _, err := tx.Exec(`INSERT INTO hub_local_accounts
			(hub_id, id, client_id, login, role, status, must_change, last_login_at, seen_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			hubID, a.ID, a.ClientID, a.Login, a.Role, a.Status, must, a.LastLoginAt, ts(now)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListLocalAccounts — учётки клиента, заведённые в хабе.
func (s *Store) ListLocalAccounts(clientID int64) ([]model.HubLocalAccount, error) {
	rows, err := s.db.Query(`SELECT hub_id, id, client_id, login, role, status, must_change, last_login_at, seen_at
		FROM hub_local_accounts WHERE client_id = ? ORDER BY login`, clientID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.HubLocalAccount{}
	for rows.Next() {
		var a model.HubLocalAccount
		var must int
		if err := rows.Scan(&a.HubID, &a.ID, &a.ClientID, &a.Login, &a.Role,
			&a.Status, &must, &a.LastLoginAt, &a.SeenAt); err != nil {
			return nil, err
		}
		a.MustChange = must != 0
		out = append(out, a)
	}
	return out, rows.Err()
}

// --- Квота экранов (§9.5) ---

// ActiveLicenseCount — сколько у клиента действующих лицензий. Это и есть
// квота экранов: больше, чем оплачено, в реестре не заводится.
func (s *Store) ActiveLicenseCount(clientID int64) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM licenses
		WHERE client_id = ? AND status = ?`, clientID, model.StatusActive).Scan(&n)
	return n, err
}

// --- Удаление контура клиента (§9.6) ---

// RequestTenantDelete помечает контур к удалению. Исполняет его ХАБ — данные
// там; здесь только отметка, которую он заберёт опросом.
func (s *Store) RequestTenantDelete(clientID int64, now time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rev, err := s.nextRev(tx)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE clients SET delete_requested_at = ? WHERE id = ?`,
		ts(now), clientID); err != nil {
		return err
	}
	// Двигаем ревизию, чтобы хаб пришёл за состоянием, а не ждал следующего
	// изменения учёток.
	if _, err := tx.Exec(`UPDATE hub_accounts SET rev = ? WHERE client_id = ?`, rev, clientID); err != nil {
		return err
	}
	return tx.Commit()
}

// ConfirmTenantDeleted отмечает, что хаб отчитался о выполнении.
func (s *Store) ConfirmTenantDeleted(tenantUID string, now time.Time) error {
	_, err := s.db.Exec(`UPDATE clients SET deleted_at = ? WHERE tenant_uid = ? AND deleted_at IS NULL`,
		ts(now), tenantUID)
	return err
}

// TenantState — состояние клиента для синхронизации с хабом.
type TenantState struct {
	ClientID    int64
	UID         string
	Name        string
	Status      string // active | suspended | deleted
	ScreenQuota int
}

// TenantStates собирает состояние всех клиентов: статус и квоту экранов.
func (s *Store) TenantStates() ([]TenantState, error) {
	// ⚠️ Курсор ВЫЧИТЫВАЕТСЯ целиком до подсчёта квот ниже. У хранилища одно
	// соединение (SetMaxOpenConns(1)), и запрос внутри незавершённого цикла
	// ждал бы соединение, которое держит сам же цикл, — взаимная блокировка.
	// Тот же дефект был найден в хабе (OrphanTenants) и обошёлся бы молчаливым
	// зависанием синхронизации.
	rows, err := s.db.Query(`SELECT id, COALESCE(tenant_uid,''), name, archived,
		delete_requested_at, deleted_at FROM clients`)
	if err != nil {
		return nil, err
	}
	var out []TenantState
	for rows.Next() {
		var t TenantState
		var archived int
		var delReq, delDone sql.NullString
		if err := rows.Scan(&t.ClientID, &t.UID, &t.Name, &archived, &delReq, &delDone); err != nil {
			rows.Close()
			return nil, err
		}
		if t.UID == "" {
			continue // клиент без внешнего идентификатора хабу неизвестен
		}
		switch {
		case delReq.Valid && delReq.String != "":
			t.Status = "deleted"
		case archived != 0:
			t.Status = "suspended"
		default:
			t.Status = "active"
		}
		out = append(out, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Квота считается отдельным запросом на клиента: их единицы, а JOIN с
	// группировкой здесь читался бы хуже, чем цикл.
	for i := range out {
		n, err := s.ActiveLicenseCount(out[i].ClientID)
		if err != nil {
			return nil, err
		}
		out[i].ScreenQuota = n
	}
	return out, nil
}

// --- Режим наблюдения владельца (spec_18 §10) ---

// CreateOwnerViewTicket чеканит одноразовый билет на просмотр контура клиента.
//
// В базе — только хэш: сам токен уходит владельцу и больше нигде не хранится.
func (s *Store) CreateOwnerViewTicket(tokenHash string, clientID int64, now, expires time.Time) error {
	_, err := s.db.Exec(`INSERT INTO owner_view_tickets (token_hash, client_id, created_at, expires_at)
		VALUES (?, ?, ?, ?)`, tokenHash, clientID, ts(now), ts(expires))
	return err
}

// RedeemOwnerViewTicket гасит билет и возвращает клиента, чей контур открывать.
//
// Одноразовость обеспечивается тем же UPDATE, что и проверка: между чтением и
// гашением нет окна, в которое билет можно было бы использовать дважды.
func (s *Store) RedeemOwnerViewTicket(tokenHash string, now time.Time) (int64, string, error) {
	res, err := s.db.Exec(`UPDATE owner_view_tickets SET used_at = ?
		WHERE token_hash = ? AND used_at IS NULL AND expires_at > ?`,
		ts(now), tokenHash, ts(now))
	if err != nil {
		return 0, "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, "", ErrNotFound
	}
	var clientID int64
	var uid sql.NullString
	err = s.db.QueryRow(`SELECT t.client_id, c.tenant_uid FROM owner_view_tickets t
		JOIN clients c ON c.id = t.client_id WHERE t.token_hash = ?`, tokenHash).Scan(&clientID, &uid)
	return clientID, uid.String, err
}
