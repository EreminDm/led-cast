// Package licensekey — формат лицензионного ключа (spec_17 §5).
//
// Канонический вид: LC-XXXXX-XXXXX-XXXXX — 15 символов Crockford Base32, из
// них 14 случайные (70 бит энтропии) и 15-й контрольный.
//
// Алфавит Crockford (без I, L, O, U) выбран не из эстетики: ключ диктуют по
// телефону и переписывают с наклейки, поэтому символы, которые путаются на слух
// и в рукописи, исключены, а те, что всё равно напишут неправильно (I/l → 1,
// O → 0), при разборе приводятся к правильным.
//
// Ключ — идентификатор, а не секрет (spec_17 §5): он лежит открытым текстом в
// hub.env на устройстве клиента. Контрольный символ ловит опечатку до обращения
// к базе, но защиту даёт не он, а привязка к player_id (§2.1) и детектор
// конфликтов (§6).
package licensekey

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"strings"
)

// alphabet — Crockford Base32: 0-9 и A-Z без I, L, O, U (ровно 32 символа).
const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

const (
	prefix     = "LC"
	payloadLen = 14 // случайная часть: 14 × 5 бит = 70 бит
	checkLen   = 1
	bodyLen    = payloadLen + checkLen // 15
	groupLen   = 5
)

// ErrBadKey — ключ не разобран: длина, алфавит или контрольный символ.
var ErrBadKey = errors.New("некорректный лицензионный ключ")

// value возвращает индекс символа в алфавите или -1.
func value(c byte) int { return strings.IndexByte(alphabet, c) }

// checksum — позиционно-взвешенная сумма по модулю 32.
//
// Вес (i+1) ловит перестановку соседних символов: без веса перестановка не
// меняет сумму вовсе. Для соседей вес отличается на 1, поэтому сумма сдвигается
// на (v[i] − v[i+1]) ≠ 0 — **все** такие перестановки отсекаются.
//
// Цена: 32 — степень двойки, и при чётном весе одиночная подмена с Δ = 16 даёт
// сдвиг 0. Замерено тестом: проскакивает ~4% одиночных подмен. Получить оба
// свойства разом линейной суммой по модулю 32 нельзя (для полного покрытия
// подмен нужны нечётные веса, но тогда их разности чётные и ломаются
// перестановки). Это осознанный размен, а не недосмотр.
//
// Пропущенные 4% упираются в обычное «ключ не найден» из базы — контрольный
// символ здесь удобство ввода, а не средство защиты (§5).
func checksum(payload string) byte {
	sum := 0
	for i := 0; i < len(payload); i++ {
		sum += (i + 1) * value(payload[i])
	}
	return alphabet[sum%32]
}

// New чеканит новый ключ в каноническом виде. rnd = nil → crypto/rand.
func New(rnd io.Reader) (string, error) {
	if rnd == nil {
		rnd = rand.Reader
	}
	buf := make([]byte, payloadLen)
	if _, err := io.ReadFull(rnd, buf); err != nil {
		return "", fmt.Errorf("licensekey: источник случайности: %w", err)
	}
	// Модуль 32 от равномерного байта смещения не даёт: 256 = 8 × 32.
	payload := make([]byte, payloadLen)
	for i, b := range buf {
		payload[i] = alphabet[int(b)%32]
	}
	body := string(payload) + string(checksum(string(payload)))
	return format(body), nil
}

// format раскладывает 15-символьное тело в LC-XXXXX-XXXXX-XXXXX.
func format(body string) string {
	var sb strings.Builder
	sb.WriteString(prefix)
	for i := 0; i < bodyLen; i += groupLen {
		sb.WriteByte('-')
		sb.WriteString(body[i : i+groupLen])
	}
	return sb.String()
}

// Normalize приводит пользовательский ввод к каноническому виду и проверяет
// контрольный символ. Принимает ключ с префиксом и без, в любом регистре, с
// любыми разделителями и с типовыми опечатками (I/l → 1, O → 0).
func Normalize(s string) (string, error) {
	// 1. Убрать разделители и привести регистр. Порядок важен: префикс снимаем
	//    ДО подстановки похожих символов, иначе 'L' из "LC" превратится в '1'.
	var raw strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '-' || c == ' ' || c == '\t' || c == '_':
			continue
		case c >= 'a' && c <= 'z':
			raw.WriteByte(c - 'a' + 'A')
		default:
			raw.WriteByte(c)
		}
	}
	body := raw.String()

	// 2. Снять префикс, если он есть.
	if len(body) == len(prefix)+bodyLen && strings.HasPrefix(body, prefix) {
		body = body[len(prefix):]
	}
	if len(body) != bodyLen {
		return "", fmt.Errorf("%w: ожидалось %d символов, получено %d", ErrBadKey, bodyLen, len(body))
	}

	// 3. Подстановка похожих символов и проверка алфавита.
	out := []byte(body)
	for i, c := range out {
		switch c {
		case 'I':
			out[i] = '1'
		case 'O':
			out[i] = '0'
		}
		// 'L' исключён из алфавита Crockford и по спецификации читается как 1.
		if out[i] == 'L' {
			out[i] = '1'
		}
		if value(out[i]) < 0 {
			return "", fmt.Errorf("%w: недопустимый символ %q", ErrBadKey, string(c))
		}
	}
	body = string(out)

	// 4. Контрольный символ.
	if body[payloadLen] != checksum(body[:payloadLen]) {
		return "", fmt.Errorf("%w: не сходится контрольный символ (опечатка?)", ErrBadKey)
	}
	return format(body), nil
}

// IsValid — Normalize без результата, для условий.
func IsValid(s string) bool { _, err := Normalize(s); return err == nil }

// Tail возвращает последнюю группу ключа для показа там, где полный ключ не
// нужен: логи, уведомление на экране (spec_17 §8.2), карточки UI.
func Tail(key string) string {
	n, err := Normalize(key)
	if err != nil || len(n) < groupLen {
		return "?????"
	}
	return n[len(n)-groupLen:]
}
