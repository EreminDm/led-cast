package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
)

// Имена сессионной куки.
//
// Префикс __Host- — самая строгая форма, какая есть в браузерах: требует
// Secure, Path=/ и запрещает Domain, поэтому куку нельзя выставить с
// поддомена и нельзя расширить на соседние хосты. Он стал доступен именно
// благодаря тому, что суперадминка живёт отдельным контуром (§9.3): внутри
// ledcast.kz под префиксом пути это было бы невозможно.
//
// Имён два, и это не удобство. Префикс — ОБЕЩАНИЕ о свойствах куки, и клиент,
// встретивший __Host- без Secure, обязан отбросить её целиком. Значит при
// локальной отладке по http использовать это имя нельзя: получилась бы кука,
// которую браузер молча выбрасывает, и панель просто не пускала бы внутрь.
// Не можем сдержать обещание — не берём имя.
const (
	SessionCookieSecure = "__Host-lcsu" // прод: только по https
	SessionCookieDev    = "lcsu"        // локальная отладка по http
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

// --- Коды восстановления (§9.5, уровень 1) ---

// recoveryAlphabet — тот же Crockford, что и у лицензионных ключей: коды
// печатают на бумаге и вводят руками, спутанные символы недопустимы.
const recoveryAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

const (
	recoveryLen   = 10 // 10 × 5 бит = 50 бит на код
	recoveryCount = 8
)

// NewRecoveryCodes чеканит комплект одноразовых кодов вида XXXXX-XXXXX.
func NewRecoveryCodes(rnd io.Reader) ([]string, error) {
	if rnd == nil {
		rnd = rand.Reader
	}
	out := make([]string, 0, recoveryCount)
	for i := 0; i < recoveryCount; i++ {
		buf := make([]byte, recoveryLen)
		if _, err := io.ReadFull(rnd, buf); err != nil {
			return nil, fmt.Errorf("auth: коды восстановления: %w", err)
		}
		var sb strings.Builder
		for j, b := range buf {
			if j == recoveryLen/2 {
				sb.WriteByte('-')
			}
			sb.WriteByte(recoveryAlphabet[int(b)%32])
		}
		out = append(out, sb.String())
	}
	return out, nil
}

// NormalizeRecoveryCode приводит введённый код к каноническому виду.
func NormalizeRecoveryCode(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '-', ' ', '_':
			continue
		case 'I', 'L':
			c = '1'
		case 'O':
			c = '0'
		}
		sb.WriteByte(c)
	}
	body := sb.String()
	if len(body) != recoveryLen {
		return ""
	}
	return body[:recoveryLen/2] + "-" + body[recoveryLen/2:]
}
