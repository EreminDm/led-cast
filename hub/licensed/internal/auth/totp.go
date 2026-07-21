package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// TOTP по RFC 6238: HMAC-SHA1, шаг 30 с, 6 цифр, допуск ±1 шаг.
//
// Реализовано вручную на stdlib осознанно: это ~60 строк, а четвёртая прямая
// зависимость в репозитории, где их сейчас три, стоит дороже. SHA-1 здесь не
// слабое место — RFC 6238 использует его в HMAC, где коллизионная стойкость
// не требуется, и все существующие аутентификаторы ждут именно этого.

const (
	totpStep    = 30 * time.Second
	totpDigits  = 6
	totpSkew    = 1  // ±1 шаг: часы телефона и сервера редко сходятся идеально
	totpSecretN = 20 // 160 бит, как рекомендует RFC 4226
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret генерирует секрет в base32 — в таком виде его принимают
// Google Authenticator, Aegis, 1Password и прочие.
func NewTOTPSecret() (string, error) {
	buf := make([]byte, totpSecretN)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("auth: секрет TOTP: %w", err)
	}
	return b32.EncodeToString(buf), nil
}

// normalizeSecret терпит регистр, пробелы и padding — секрет переписывают
// руками, и спотыкаться об это нельзя.
func normalizeSecret(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, " ", "")
	return strings.TrimRight(s, "=")
}

// totpAt считает код для конкретного шага.
func totpAt(secret []byte, step uint64) string {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], step)
	m := hmac.New(sha1.New, secret)
	m.Write(buf[:])
	sum := m.Sum(nil)

	off := sum[len(sum)-1] & 0x0f
	v := (uint32(sum[off])&0x7f)<<24 |
		uint32(sum[off+1])<<16 |
		uint32(sum[off+2])<<8 |
		uint32(sum[off+3])
	return fmt.Sprintf("%0*d", totpDigits, v%1_000_000)
}

// ValidateTOTP проверяет код и возвращает номер совпавшего шага.
//
// Шаг возвращается не для красоты: его надо запомнить и отвергать повторное
// использование того же кода (§9.2). Иначе подсмотренный код остаётся годным
// до полутора минут, и второй фактор на это время превращается в первый.
func ValidateTOTP(secret, code string, now time.Time) (uint64, bool) {
	key, err := b32.DecodeString(normalizeSecret(secret))
	if err != nil || len(key) == 0 {
		return 0, false
	}
	code = strings.TrimSpace(code)
	if len(code) != totpDigits {
		return 0, false
	}
	cur := uint64(now.Unix()) / uint64(totpStep.Seconds())
	for d := -totpSkew; d <= totpSkew; d++ {
		step := cur + uint64(d)
		if subtle.ConstantTimeCompare([]byte(totpAt(key, step)), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// CurrentTOTP считает код, действующий в момент now.
//
// Нужен там, где код требуется предъявить, а не проверить: тесты сквозного
// сценария входа и диагностика «телефон показывает не то — расходятся часы или
// секрет?».
func CurrentTOTP(secret string, now time.Time) (string, error) {
	key, err := b32.DecodeString(normalizeSecret(secret))
	if err != nil {
		return "", fmt.Errorf("auth: секрет не base32: %w", err)
	}
	if len(key) == 0 {
		return "", fmt.Errorf("auth: пустой секрет")
	}
	return totpAt(key, uint64(now.Unix())/uint64(totpStep.Seconds())), nil
}

// TOTPProvisioningURI — строка otpauth://, которую понимают все
// аутентификаторы. Содержит секрет, поэтому наружу её отдавать нельзя.
func TOTPProvisioningURI(secret, account, issuer string) string {
	v := url.Values{}
	v.Set("secret", normalizeSecret(secret))
	v.Set("issuer", issuer)
	v.Set("algorithm", "SHA1")
	v.Set("digits", fmt.Sprint(totpDigits))
	v.Set("period", fmt.Sprint(int(totpStep.Seconds())))
	return fmt.Sprintf("otpauth://totp/%s:%s?%s",
		url.PathEscape(issuer), url.PathEscape(account), v.Encode())
}

// FormatSecret разбивает секрет на группы по 4 — его вводят руками с экрана.
func FormatSecret(secret string) string {
	s := normalizeSecret(secret)
	var sb strings.Builder
	for i, r := range s {
		if i > 0 && i%4 == 0 {
			sb.WriteByte(' ')
		}
		sb.WriteRune(r)
	}
	return sb.String()
}
