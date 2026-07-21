package store

import (
	"database/sql"
	"errors"
	"time"

	"ledcastlicensed/internal/model"
)

// Хранилище учётных данных, сессий, кодов восстановления и одноразовых
// ссылок break-glass (spec_17 §9.2, §9.5).

// --- Учётные данные ---

// Credentials возвращает учётные данные владельца.
// ErrNotFound — суперадминка ещё не инициализирована.
func (s *Store) Credentials() (model.Credentials, error) {
	var c model.Credentials
	err := s.db.QueryRow(`SELECT password_hash, totp_secret, last_totp_step, updated_at
		FROM credentials WHERE id = 1`).
		Scan(&c.PasswordHash, &c.TOTPSecret, &c.LastTOTPStep, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// HasCredentials — настроен ли вход.
func (s *Store) HasCredentials() (bool, error) {
	_, err := s.Credentials()
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// SetCredentials записывает пароль и TOTP-секрет, сбрасывая счётчик шага.
func (s *Store) SetCredentials(passwordHash, totpSecret string, now time.Time) error {
	_, err := s.db.Exec(`INSERT INTO credentials (id, password_hash, totp_secret, last_totp_step, updated_at)
		VALUES (1, ?, ?, 0, ?)
		ON CONFLICT(id) DO UPDATE SET
			password_hash = excluded.password_hash,
			totp_secret = excluded.totp_secret,
			last_totp_step = 0,
			updated_at = excluded.updated_at`,
		passwordHash, totpSecret, ts(now))
	return err
}

// MarkTOTPStep запоминает использованный шаг TOTP.
//
// Условие step > last_totp_step в самом UPDATE, а не в коде: так проверка и
// запись атомарны, и два одновременных входа с одним кодом не могут оба
// пройти.
func (s *Store) MarkTOTPStep(step uint64) (bool, error) {
	res, err := s.db.Exec(`UPDATE credentials SET last_totp_step = ?
		WHERE id = 1 AND last_totp_step < ?`, step, step)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// --- Сессии ---

// CreateSession сохраняет ХЭШ токена; сам токен на сервере не оседает.
func (s *Store) CreateSession(tokenHash string, now, expires time.Time, ip string) error {
	_, err := s.db.Exec(`INSERT INTO sessions (token_hash, created_at, last_seen, expires_at, ip)
		VALUES (?, ?, ?, ?, ?)`, tokenHash, ts(now), ts(now), ts(expires), ip)
	return err
}

// Session возвращает живую сессию: не истёкшую по сроку и не протухшую по
// простою. Иначе ErrNotFound.
func (s *Store) Session(tokenHash string, now time.Time, idle time.Duration) (model.Session, error) {
	var sess model.Session
	err := s.db.QueryRow(`SELECT token_hash, created_at, last_seen, expires_at, ip
		FROM sessions WHERE token_hash = ?`, tokenHash).
		Scan(&sess.TokenHash, &sess.CreatedAt, &sess.LastSeen, &sess.ExpiresAt, &sess.IP)
	if errors.Is(err, sql.ErrNoRows) {
		return sess, ErrNotFound
	}
	if err != nil {
		return sess, err
	}
	exp, err := time.Parse(time.RFC3339, sess.ExpiresAt)
	if err != nil || !now.Before(exp) {
		_ = s.DeleteSession(tokenHash)
		return sess, ErrNotFound
	}
	seen, err := time.Parse(time.RFC3339, sess.LastSeen)
	if err != nil || now.Sub(seen) > idle {
		_ = s.DeleteSession(tokenHash)
		return sess, ErrNotFound
	}
	return sess, nil
}

// TouchSession продлевает простой.
func (s *Store) TouchSession(tokenHash string, now time.Time) error {
	_, err := s.db.Exec(`UPDATE sessions SET last_seen = ? WHERE token_hash = ?`, ts(now), tokenHash)
	return err
}

// DeleteSession — выход.
func (s *Store) DeleteSession(tokenHash string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

// DeleteAllSessions гасит все сессии. Вызывается при смене пароля и при
// break-glass: если доступ потерян из-за угона, угонщика надо выбросить.
func (s *Store) DeleteAllSessions() (int64, error) {
	res, err := s.db.Exec(`DELETE FROM sessions`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// PruneSessions чистит истёкшие.
func (s *Store) PruneSessions(now time.Time) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE expires_at < ?`, ts(now))
	return err
}

// --- Коды восстановления ---

// SetRecoveryCodes заменяет комплект целиком.
func (s *Store) SetRecoveryCodes(hashes []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM recovery_codes`); err != nil {
		return err
	}
	for _, h := range hashes {
		if _, err := tx.Exec(`INSERT INTO recovery_codes (code_hash) VALUES (?)`, h); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UnusedRecoveryCodes возвращает хэши неиспользованных кодов.
//
// Введённый код приходится сверять со всеми по очереди: хэш соли не знает, а
// искать по нему в базе нельзя. Их восемь и операция редкая — цена приемлема.
func (s *Store) UnusedRecoveryCodes() ([]string, error) {
	rows, err := s.db.Query(`SELECT code_hash FROM recovery_codes WHERE used_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// UseRecoveryCode гасит код. false — код уже был использован (гонка).
func (s *Store) UseRecoveryCode(hash string, now time.Time) (bool, error) {
	res, err := s.db.Exec(`UPDATE recovery_codes SET used_at = ?
		WHERE code_hash = ? AND used_at IS NULL`, ts(now), hash)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// CountUnusedRecoveryCodes — сколько кодов осталось.
func (s *Store) CountUnusedRecoveryCodes() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM recovery_codes WHERE used_at IS NULL`).Scan(&n)
	return n, err
}

// --- Break-glass (§9.5, уровень 2) ---

// CreateBreakGlass сохраняет хэш одноразовой ссылки.
func (s *Store) CreateBreakGlass(tokenHash string, now, expires time.Time) error {
	_, err := s.db.Exec(`INSERT INTO break_glass (token_hash, created_at, expires_at)
		VALUES (?, ?, ?)`, tokenHash, ts(now), ts(expires))
	return err
}

// UseBreakGlass гасит ссылку. false — не найдена, просрочена или уже
// использована. Гашение и проверка в одном UPDATE, чтобы ссылку нельзя было
// применить дважды параллельными запросами.
func (s *Store) UseBreakGlass(tokenHash string, now time.Time) (bool, error) {
	res, err := s.db.Exec(`UPDATE break_glass SET used_at = ?
		WHERE token_hash = ? AND used_at IS NULL AND expires_at > ?`,
		ts(now), tokenHash, ts(now))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
