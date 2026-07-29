// Package auth — вход клиентов в хаб (spec_18 §7).
//
// ⚠️ БЛИЗНЕЦ: hub/licensed/internal/auth. Механика входа переиспользуется
// КОПИРОВАНИЕМ, а не общим пакетом — хаб и лицензионный сервис это разные Go-
// модули, разворачиваемые независимо (прецедент spec_17 §9.1). Цена копии —
// расхождение версий, поэтому:
//
//	ПАРАМЕТРЫ Argon2id ОБЯЗАНЫ СОВПАДАТЬ С БЛИЗНЕЦОМ.
//
// Ужесточение стойкости в одном сервисе и забытое в другом разойдётся молча:
// поведение останется прежним, разной станет только защита. Меняешь здесь —
// меняй там же, тем же коммитом (spec_18 §7.1).
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Параметры Argon2id (spec_18 §7.1). Меняя их, помни: старые хэши продолжат
// проверяться своими параметрами — они записаны в самой PHC-строке.
const (
	argonTime    = 3
	argonMemory  = 64 * 1024 // 64 МБ
	argonThreads = 4
	argonKeyLen  = 32
	argonSaltLen = 16
)

// ErrBadHash — PHC-строка не разбирается.
var ErrBadHash = errors.New("некорректный хэш пароля")

// HashPassword возвращает PHC-строку вида
// $argon2id$v=19$m=65536,t=3,p=4$<соль>$<хэш>.
//
// Параметры едут внутри строки, а не берутся из констант при проверке: иначе
// повышение стойкости в будущем разом обнулило бы все ранее выданные пароли.
func HashPassword(pw string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: соль: %w", err)
	}
	sum := argon2.IDKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(sum)), nil
}

// VerifyPassword сверяет пароль с PHC-строкой за постоянное время.
//
// При неразбираемом хэше всё равно считает Argon2 по фиктивным параметрам:
// иначе по времени ответа было бы видно, существует учётка или нет, и список
// логинов перебирался бы секундомером (spec_18 §7.3).
func VerifyPassword(pw, phc string) bool {
	mem, time_, threads, salt, want, err := parsePHC(phc)
	if err != nil {
		// Сжечь сопоставимое время, чтобы не давать таймингового оракула.
		burn := make([]byte, argonSaltLen)
		argon2.IDKey([]byte(pw), burn, argonTime, argonMemory, argonThreads, argonKeyLen)
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, time_, mem, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

func parsePHC(phc string) (mem, time_ uint32, threads uint8, salt, hash []byte, err error) {
	parts := strings.Split(phc, "$")
	// ["", "argon2id", "v=19", "m=..,t=..,p=..", salt, hash]
	if len(parts) != 6 || parts[1] != "argon2id" {
		return 0, 0, 0, nil, nil, ErrBadHash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return 0, 0, 0, nil, nil, ErrBadHash
	}
	var p int
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &mem, &time_, &p); err != nil {
		return 0, 0, 0, nil, nil, ErrBadHash
	}
	threads = uint8(p)
	if salt, err = base64.RawStdEncoding.DecodeString(parts[4]); err != nil {
		return 0, 0, 0, nil, nil, ErrBadHash
	}
	if hash, err = base64.RawStdEncoding.DecodeString(parts[5]); err != nil {
		return 0, 0, 0, nil, nil, ErrBadHash
	}
	if len(salt) == 0 || len(hash) == 0 {
		return 0, 0, 0, nil, nil, ErrBadHash
	}
	return mem, time_, threads, salt, hash, nil
}
