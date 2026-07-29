package store

// Применение состояния, приехавшего из суперадминки (spec_18 §5.2, §5.3).
//
// РАСЩЕПЛЁННОЕ ВЛАДЕНИЕ, коротко:
//
//	суперадминка владеет ЖИЗНЕННЫМ ЦИКЛОМ — существует / отключён / роль /
//	  «выдан новый временный пароль»; постоянного пароля она не знает;
//	хаб владеет ТЕКУЩИМ СЕКРЕТОМ — хэшем того пароля, который действует сейчас.
//
// Стыкуются монотонной эпохой: temp_hash применяется, ТОЛЬКО когда pw_epoch
// вырос. Смена пароля клиентом эпоху не двигает — поэтому временный пароль
// никогда не переприменяется и не может молча вернуть старый секрет в строй.

import (
	"database/sql"
	"errors"
	"strconv"
	"time"

	"ledcasthub/internal/model"
)

// AccountUpdate — одна учётка из суперадминки.
type AccountUpdate struct {
	ID       string
	TenantID string
	Login    string
	Role     string
	Status   string
	PwEpoch  int64
	TempHash string
	Rev      int64
}

// TenantUpdate — состояние клиента из суперадминки.
type TenantUpdate struct {
	ID          string
	Name        string
	Status      string
	ScreenQuota int
}

// SyncResult — что применилось. Возвращается для журнала и логов.
type SyncResult struct {
	TenantsUpserted  int
	AccountsUpserted int
	PasswordsReset   int
	SessionsKilled   int64
}

// ApplyTenants создаёт и обновляет клиентов.
//
// Удалённых (status=deleted) здесь НЕ трогаем: их контур сносит отдельная
// операция (§9.6), а не побочный эффект синхронизации.
func (s *Store) ApplyTenants(list []TenantUpdate, now time.Time) (int, error) {
	n := 0
	for _, t := range list {
		if t.ID == "" {
			continue
		}
		status := t.Status
		if status == "deleted" {
			// В хабе надгробие ставится ПОСЛЕ фактического удаления данных.
			// До тех пор клиент числится заблокированным: входы закрыты, но
			// экраны работают (§9.4).
			status = model.TenantSuspended
		}
		// Надгробие необратимо. Без этой проверки синхронизация возвращала бы
		// его в suspended, и снос контура запускался бы каждый цикл заново:
		// журнал засорялся бы событием удаления раз в минуту, а любые новые
		// данные клиента исчезали бы молча.
		if cur, err := s.GetTenant(t.ID); err == nil && cur.Status == model.TenantDeleted {
			if err := s.SetTenantQuota(t.ID, t.ScreenQuota); err != nil {
				return n, err
			}
			n++
			continue
		}
		if err := s.SaveTenant(model.Tenant{
			ID: t.ID, Name: t.Name, Status: status,
			ScreenQuota: t.ScreenQuota, CreatedAt: now.UTC().Format(time.RFC3339),
		}); err != nil {
			return n, err
		}
		// Квота приезжает отдельным полем: SaveTenant её намеренно не трогает
		// при обновлении, чтобы обычная правка имени не сбрасывала наблюдение.
		if err := s.SetTenantQuota(t.ID, t.ScreenQuota); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// ApplyAccounts применяет дельту учёток.
func (s *Store) ApplyAccounts(list []AccountUpdate, now time.Time) (SyncResult, error) {
	var res SyncResult
	for _, a := range list {
		if a.ID == "" || a.TenantID == "" {
			continue
		}
		// Клиент обязан существовать: учётка без контура — объект-невидимка.
		if _, err := s.GetTenant(a.TenantID); err != nil {
			continue
		}
		existing, err := s.GetUser(a.ID)
		switch {
		case errors.Is(err, ErrNotFound):
			// Новая учётка: временный хэш становится текущим секретом, и первый
			// вход обязан потребовать смены.
			if err := s.CreateUser(model.User{
				ID: a.ID, TenantID: a.TenantID, Login: a.Login, Role: a.Role,
				Status: a.Status, PasswordHash: a.TempHash, PwEpoch: a.PwEpoch,
				MustChange: true, Origin: model.OriginSuperadmin, Rev: a.Rev,
				CreatedAt: now.UTC().Format(time.RFC3339),
			}); err != nil && !errors.Is(err, ErrLoginTaken) {
				return res, err
			}
			res.AccountsUpserted++
			continue
		case err != nil:
			return res, err
		}

		// Существующая: роль, статус и логин — из суперадминки, она ими владеет.
		if _, err := s.db.Exec(`UPDATE users SET login = ?, role = ?, status = ?, rev = ? WHERE id = ?`,
			a.Login, a.Role, a.Status, a.Rev, a.ID); err != nil {
			return res, err
		}
		if a.Status != model.UserActive {
			// Отключение обязано выбрасывать немедленно, а не по истечении TTL.
			killed, err := s.DeleteUserSessions(a.ID, "")
			if err != nil {
				return res, err
			}
			res.SessionsKilled += killed
		}
		res.AccountsUpserted++

		// ГЛАВНОЕ: временный хэш применяется, только если эпоха выросла.
		if a.PwEpoch > existing.PwEpoch && a.TempHash != "" {
			if _, err := s.db.Exec(`UPDATE users
				SET password_hash = ?, pw_epoch = ?, must_change = 1 WHERE id = ?`,
				a.TempHash, a.PwEpoch, a.ID); err != nil {
				return res, err
			}
			killed, err := s.DeleteUserSessions(a.ID, "")
			if err != nil {
				return res, err
			}
			res.SessionsKilled += killed
			res.PasswordsReset++
			_ = s.AddEvent(model.HubEvent{
				TenantID: a.TenantID, UserID: a.ID, Kind: model.EventPasswordReset,
				Target: a.Login, Detail: "сброс из суперадминки",
			})
		}
	}
	return res, nil
}

// LocalAccounts — учётки, заведённые админами клиентов в самом хабе (§9.3).
// Уезжают в суперадминку росписью: владелец обязан видеть всех, у кого есть
// доступ к контуру, включая тех, кого он не заводил.
func (s *Store) LocalAccounts() ([]model.User, error) {
	rows, err := s.db.Query(`SELECT ` + userCols + ` FROM users WHERE origin = 'tenant' ORDER BY login`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// --- Ревизия синхронизации ---

// SyncRev — последняя применённая ревизия суперадминки.
func (s *Store) SyncRev() (int64, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = 'accounts_rev'`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		// Мусор в значении трактуем как «ещё не синхронизировались»: лучше
		// перечитать всё с нуля, чем молча пропустить изменения.
		return 0, nil
	}
	return n, nil
}

// SetSyncRev запоминает применённую ревизию.
//
// Лежит в settings, а не в отдельной таблице: это одно число, и заводить под
// него таблицу — значит платить миграцией за строку.
func (s *Store) SetSyncRev(rev int64, now time.Time) error {
	_, err := s.db.Exec(`INSERT INTO settings (key, value, updated_at) VALUES ('accounts_rev', ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		strconv.FormatInt(rev, 10), now.UTC().Format(time.RFC3339))
	return err
}

// OrphanTenant — клиент, который есть в хабе, но которого суперадминка не
// знает, и при этом за ним числятся данные.
type OrphanTenant struct {
	ID      string
	Name    string
	Players int
}

// OrphanTenants ищет таких клиентов после синхронизации.
//
// ЗАЧЕМ. На боевом обновлении хаб при первом старте заводит ПОСЕВНОГО клиента
// со свежим идентификатором и приписывает ему все существующие экраны и
// кампании (§12). Если оператор забыл передать LEDCAST_SEED_TENANT_UID, этот
// идентификатор не совпадёт с тем, что у клиента в суперадминке, — и
// синхронизация заведёт ВТОРОГО клиента с тем же именем.
//
// Отказ при этом тихий и худший из возможных: человек входит по выданному
// логину, попадает в новый пустой контур и видит, что «все экраны и кампании
// пропали», хотя данные целы и лежат под посевным клиентом.
//
// Молчать об этом нельзя, а чинить автоматически — тем более: слить двух
// клиентов может только тот, кто знает, который из них настоящий.
func (s *Store) OrphanTenants(known map[string]bool) ([]OrphanTenant, error) {
	// ⚠️ Сначала ВЫЧИТЫВАЕМ курсор целиком, и только потом считаем экраны.
	//
	// У хранилища одно соединение (SetMaxOpenConns(1) — SQLite + WAL, один
	// писатель). Запрос внутри незавершённого цикла rows.Next() ждёт
	// соединение, которое держит сам же цикл, — это взаимная блокировка,
	// вешающая воркер намертво. Найдено тестом; в проде проявилось бы как
	// «синхронизация молча перестала работать».
	rows, err := s.db.Query(`SELECT id, name FROM tenants WHERE status <> ?`, model.TenantDeleted)
	if err != nil {
		return nil, err
	}
	var candidates []OrphanTenant
	for rows.Next() {
		var t OrphanTenant
		if err := rows.Scan(&t.ID, &t.Name); err != nil {
			rows.Close()
			return nil, err
		}
		if !known[t.ID] {
			candidates = append(candidates, t)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var out []OrphanTenant
	for _, t := range candidates {
		n, err := s.CountPlayers(t.ID)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			continue // пустой контур без пары ничего не ломает
		}
		t.Players = n
		out = append(out, t)
	}
	return out, nil
}
