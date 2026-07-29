package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
)

// Имена сессионной куки (spec_18 §7.1).
//
// Префикс __Host- — самая строгая форма, какая есть в браузерах: требует
// Secure, Path=/ и запрещает Domain, поэтому куку нельзя выставить с поддомена
// и нельзя расширить на соседние хосты.
//
// Имя отличается от суперадминочного (__Host-lcsu) намеренно: контуры не
// должны делить куки даже теоретически.
//
// Имён два, и это не удобство. Префикс — ОБЕЩАНИЕ о свойствах куки, и клиент,
// встретивший __Host- без Secure, обязан отбросить её целиком. Значит при
// локальной отладке по http использовать это имя нельзя: получилась бы кука,
// которую браузер молча выбрасывает, и админка просто не пускала бы внутрь.
// Не можем сдержать обещание — не берём имя.
const (
	SessionCookieSecure = "__Host-lchub" // прод: только по https
	SessionCookieDev    = "lchub"        // локальная отладка по http
)

// SessionCookieName выбирает имя под режим.
func SessionCookieName(secure bool) string {
	if secure {
		return SessionCookieSecure
	}
	return SessionCookieDev
}

// NewSessionToken возвращает случайный токен сессии (32 байта).
func NewSessionToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("auth: токен сессии: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// HashToken — то, что кладётся в базу вместо самого токена.
//
// SHA-256 без соли и без Argon2 здесь достаточен и уместен: токен — 256 бит
// чистой случайности, перебирать нечего. Argon2 защищает пароли, у которых
// энтропии мало; тратить его на высокоэнтропийный секрет — только замедлять
// каждый запрос.
func HashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

// --- CSRF ---

// CSRFToken выводится из токена сессии, поэтому не требует хранения.
//
// Это безопасно ровно потому, что сам токен сессии недоступен странице: кука
// HttpOnly и SameSite=Strict. Не зная токена, чужой сайт не может посчитать
// это значение, а значит и подделать запрос.
func CSRFToken(sessionToken string) string {
	m := hmac.New(sha256.New, []byte(sessionToken))
	m.Write([]byte("ledcast-hub-csrf-v1"))
	return hex.EncodeToString(m.Sum(nil))[:32]
}

// CheckCSRF сверяет присланное значение за постоянное время.
func CheckCSRF(sessionToken, got string) bool {
	want := CSRFToken(sessionToken)
	return hmac.Equal([]byte(want), []byte(got))
}
