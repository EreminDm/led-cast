package store

// Учётные записи, сессии и журнал хаба (spec_18 §7).
//
// Всё в этом файле — межтенантное по природе: логин проверяется до того, как
// тенант известен, сессия разрешается до того, как известен пользователь.
// Поэтому методы живут на *Store, а не на *Scoped, и входят в короткий
// перечислимый список исключений (§6.3).

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"ledcasthub/internal/model"
)

// ErrNotFound — строки нет. Обёртка над sql.ErrNoRows, чтобы вызывающему не
// приходилось тянуть database/sql ради одного сравнения.
var ErrNotFound = errors.New("не найдено")

const userCols = `id, tenant_id, login, role, status, password_hash, pw_epoch,
	must_change, origin, totp_secret, totp_last_step, rev, created_at, last_login_at`

func scanUser(sc scanner) (model.User, error) {
	var u model.User
	var mustChange int
	if err := sc.Scan(&u.ID, &u.TenantID, &u.Login, &u.Role, &u.Status, &u.PasswordHash,
		&u.PwEpoch, &mustChange, &u.Origin, &u.TOTPSecret, &u.TOTPLastStep,
		&u.Rev, &u.CreatedAt, &u.LastLoginAt); err != nil {
		return u, err
	}
	u.MustChange = mustChange != 0
	u.TOTPEnabled = u.TOTPSecret != ""
	return u, nil
}

// UserByLogin ищет учётку по логину. Логин уникален глобально (§4.2), поэтому
// тенант знать заранее не нужно — он выясняется из найденной строки.
func (s *Store) UserByLogin(login string) (model.User, error) {
	u, err := scanUser(s.db.QueryRow(`SELECT `+userCols+` FROM users WHERE login = ?`, login))
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

// GetUser читает учётку по id.
func (s *Store) GetUser(id string) (model.User, error) {
	u, err := scanUser(s.db.QueryRow(`SELECT `+userCols+` FROM users WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

// ListUsers возвращает учётки одного клиента.
func (s *Store) ListUsers(tenantID string) ([]model.User, error) {
	rows, err := s.db.Query(`SELECT `+userCols+` FROM users WHERE tenant_id = ? ORDER BY login`, tenantID)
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

// CreateUser заводит учётку. Логин занят → ErrLoginTaken.
func (s *Store) CreateUser(u model.User) error {
	if u.CreatedAt == "" {
		u.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if u.Status == "" {
		u.Status = model.UserActive
	}
	mustChange := 0
	if u.MustChange {
		mustChange = 1
	}
	_, err := s.db.Exec(`INSERT INTO users (`+userCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		u.ID, u.TenantID, u.Login, u.Role, u.Status, u.PasswordHash, u.PwEpoch,
		mustChange, u.Origin, u.TOTPSecret, u.TOTPLastStep, u.Rev, u.CreatedAt, u.LastLoginAt)
	if err != nil && isUniqueViolation(err) {
		return ErrLoginTaken
	}
	return err
}

// ErrLoginTaken — логин уже занят (он уникален глобально по хабу).
var ErrLoginTaken = errors.New("логин уже занят")

func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// SetUserPassword заменяет текущий секрет и снимает флаг обязательной смены.
//
// pw_epoch НЕ трогается намеренно (spec_18 §5.2): эпоху двигает только
// суперадминка при сбросе. Благодаря этому временный хэш, приехавший из неё,
// никогда не переприменяется и не может молча вернуть старый пароль в строй.
func (s *Store) SetUserPassword(id, hash string) error {
	res, err := s.db.Exec(`UPDATE users SET password_hash = ?, must_change = 0 WHERE id = ?`, hash, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ResetUserPassword ставит временный пароль и требует его смены.
//
// В отличие от SetUserPassword двигает pw_epoch: сброс — это заявление «прежний
// секрет недействителен», и именно эпоха отличает его от обычной смены (§5.2).
func (s *Store) ResetUserPassword(id, hash string) error {
	res, err := s.db.Exec(`UPDATE users
		SET password_hash = ?, must_change = 1, pw_epoch = pw_epoch + 1 WHERE id = ?`, hash, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	// Сброс обязан выбрасывать всех: если доступ меняют из-за угона, угонщик не
	// должен пережить операцию в своей сессии.
	_, err = s.DeleteUserSessions(id, "")
	return err
}

// SetUserStatus включает или отключает учётку.
func (s *Store) SetUserStatus(id, status string) error {
	res, err := s.db.Exec(`UPDATE users SET status = ? WHERE id = ?`, status, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if status != model.UserActive {
		_, err = s.DeleteUserSessions(id, "")
	}
	return err
}

// TouchUserLogin отмечает время удачного входа.
func (s *Store) TouchUserLogin(id string, now time.Time) error {
	_, err := s.db.Exec(`UPDATE users SET last_login_at = ? WHERE id = ?`,
		now.UTC().Format(time.RFC3339), id)
	return err
}

// --- Сессии ---

// CreateSession заводит сессию. В базу кладётся ХЭШ токена: сам токен есть
// только у браузера, и утечка дампа базы сессий не даёт.
func (s *Store) CreateSession(sess model.UserSession) error {
	if sess.Kind == "" {
		sess.Kind = model.SessionUser
	}
	_, err := s.db.Exec(`INSERT INTO user_sessions
		(token_hash, user_id, created_at, last_seen, expires_at, ip, user_agent, kind)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.TokenHash, sess.UserID, sess.CreatedAt, sess.LastSeen, sess.ExpiresAt,
		sess.IP, sess.UserAgent, sess.Kind)
	return err
}

// Session возвращает живую сессию: не истёкшую по сроку и не протухшую по
// простою. Обе проверки делаются в SQL, чтобы не было окна между чтением и
// сравнением.
func (s *Store) Session(tokenHash string, now time.Time, idle time.Duration) (model.UserSession, error) {
	var sess model.UserSession
	err := s.db.QueryRow(`SELECT token_hash, user_id, created_at, last_seen, expires_at, ip, user_agent, kind
		FROM user_sessions WHERE token_hash = ? AND expires_at > ? AND last_seen > ?`,
		tokenHash,
		now.UTC().Format(time.RFC3339),
		now.Add(-idle).UTC().Format(time.RFC3339)).
		Scan(&sess.TokenHash, &sess.UserID, &sess.CreatedAt, &sess.LastSeen,
			&sess.ExpiresAt, &sess.IP, &sess.UserAgent, &sess.Kind)
	if errors.Is(err, sql.ErrNoRows) {
		return sess, ErrNotFound
	}
	return sess, err
}

// TouchSession продлевает простой.
func (s *Store) TouchSession(tokenHash string, now time.Time) error {
	_, err := s.db.Exec(`UPDATE user_sessions SET last_seen = ? WHERE token_hash = ?`,
		now.UTC().Format(time.RFC3339), tokenHash)
	return err
}

// ListSessions возвращает сессии пользователя, свежие сверху.
func (s *Store) ListSessions(userID string) ([]model.UserSession, error) {
	rows, err := s.db.Query(`SELECT token_hash, user_id, created_at, last_seen, expires_at, ip, user_agent, kind
		FROM user_sessions WHERE user_id = ? ORDER BY last_seen DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.UserSession{}
	for rows.Next() {
		var sess model.UserSession
		if err := rows.Scan(&sess.TokenHash, &sess.UserID, &sess.CreatedAt, &sess.LastSeen,
			&sess.ExpiresAt, &sess.IP, &sess.UserAgent, &sess.Kind); err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

// DeleteSession гасит одну сессию.
func (s *Store) DeleteSession(tokenHash string) error {
	_, err := s.db.Exec(`DELETE FROM user_sessions WHERE token_hash = ?`, tokenHash)
	return err
}

// DeleteUserSessions гасит все сессии пользователя, кроме указанной.
//
// keep пустой → гасятся все. Используется при смене пароля (§7.2) и при
// сбросе учётных данных: тот, кто знал старый пароль, не должен пережить
// операцию в своей сессии.
func (s *Store) DeleteUserSessions(userID, keep string) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM user_sessions WHERE user_id = ? AND token_hash <> ?`, userID, keep)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// PruneSessions выбрасывает истёкшие строки. Вызывается при входе, а не по
// таймеру: чистка нужна нечасто, а лишняя горутина — это лишний режим отказа.
func (s *Store) PruneSessions(now time.Time) error {
	_, err := s.db.Exec(`DELETE FROM user_sessions WHERE expires_at <= ?`,
		now.UTC().Format(time.RFC3339))
	return err
}

// TenantOfAssetPath возвращает клиента-владельца файла медиатеки по его
// относительному пути (spec_18 §7.4).
//
// Остаётся на *Store и входит в список исключений §6.3: вызывается из гейта
// /media, где тенант ещё не известен — он и выясняется этим запросом.
//
// Сверка по таблице, а не по префиксу пути, выбрана намеренно. Схема
// lib/<tenant>/<id> выглядит опрятнее, но требует переписать assets.path у всех
// строк и подвинуть файлы в томе — необратимая операция над продовыми данными
// ради косметики. Один индексированный SELECT на выдачу файла не виден: выдачи
// редкие и тяжёлые (синхронизация медиа).
func (s *Store) TenantOfAssetPath(path string) (string, error) {
	if path == "" {
		return "", ErrNotFound
	}
	var tenant string
	// Тамбнейл (<id>.thumb.jpg) лежит в отдельной колонке — сверяем обе.
	err := s.db.QueryRow(`SELECT COALESCE(tenant_id,'') FROM assets
		WHERE path = ? OR thumb = ? LIMIT 1`, path, path).Scan(&tenant)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return tenant, nil
}

// --- Журнал (§7.5) ---

// AddEvent дописывает событие. Таблица append-only ПО КОНТРАКТУ: UPDATE и
// DELETE по ней не делает никто и никогда.
func (s *Store) AddEvent(e model.HubEvent) error {
	if e.At == "" {
		e.At = time.Now().UTC().Format(time.RFC3339)
	}
	_, err := s.db.Exec(`INSERT INTO hub_events (at, tenant_id, user_id, kind, target, ip, detail)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		e.At, e.TenantID, e.UserID, e.Kind, e.Target, e.IP, e.Detail)
	return err
}

// Events возвращает ленту клиента, свежие сверху. tenantID пустой → вся лента
// (только для владельца).
func (s *Store) Events(tenantID string, limit int) ([]model.HubEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	q := `SELECT id, at, tenant_id, user_id, kind, target, ip, detail FROM hub_events`
	args := []any{}
	if tenantID != "" {
		q += ` WHERE tenant_id = ?`
		args = append(args, tenantID)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.HubEvent{}
	for rows.Next() {
		var e model.HubEvent
		if err := rows.Scan(&e.ID, &e.At, &e.TenantID, &e.UserID, &e.Kind,
			&e.Target, &e.IP, &e.Detail); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// EnsureOwnerViewUser возвращает служебную учётку режима наблюдения для
// клиента, заводя её при первом обращении (spec_18 §10).
//
// Своя учётка нужна, потому что сессия ссылается на пользователя, а владелец
// пользователем клиента не является и притворяться им не должен. Роль viewer и
// заметный логин: в списке пользователей клиента она видна, и это намеренно —
// клиент вправе знать, что к нему заходили.
//
// Пароль ей не выдаётся: password_hash пуст, а VerifyPassword на пустой строке
// не сходится ни с чем. Войти под ней можно только по билету (§10).
func (s *Store) EnsureOwnerViewUser(tenantID string, now time.Time) (model.User, error) {
	login := "поставщик@" + tenantID
	if u, err := s.UserByLogin(login); err == nil {
		return u, nil
	}
	id, err := NewUserID()
	if err != nil {
		return model.User{}, err
	}
	u := model.User{
		ID: id, TenantID: tenantID, Login: login,
		Role: model.RoleViewer, Status: model.UserActive,
		PasswordHash: "", PwEpoch: 0, MustChange: false,
		Origin: model.OriginSuperadmin, CreatedAt: now.UTC().Format(time.RFC3339),
	}
	if err := s.CreateUser(u); err != nil {
		return model.User{}, err
	}
	return u, nil
}
