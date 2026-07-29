package auth

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// Требования к новому паролю (spec_18 §7.2).
//
// Правило про состав здесь ровно одно — длина. Требования вида
// «цифра + спецсимвол» дают Password1! и ничего больше: они увеличивают
// раздражение, а не энтропию. Длина же увеличивает именно энтропию.
const MinPasswordLen = 12

// Ошибки смены пароля. Разные намеренно: человек, которому не дали сменить
// пароль, обязан понять почему, иначе он застрянет на экране, мимо которого
// пройти нельзя (must_change).
var (
	ErrPasswordShort    = errors.New("пароль короче 12 символов")
	ErrPasswordMismatch = errors.New("пароль и подтверждение не совпадают")
	ErrPasswordSame     = errors.New("новый пароль совпадает с текущим")
	ErrPasswordObvious  = errors.New("пароль слишком очевиден")
)

// obvious — короткий список того, что перебирают первым.
//
// Полноценный словарь сюда не тянем: это мегабайты данных ради защиты от
// атаки, которую уже ограничивает backoff (limiter.go). Список закрывает
// ровно тот случай, когда человек, вынужденный придумать пароль прямо сейчас,
// пишет первое, что приходит в голову.
var obvious = []string{
	"password", "passw0rd", "qwerty", "qwertyui", "123456", "1234567890",
	"ledcast", "ledcastled", "admin", "administrator", "letmein", "welcome",
	"iloveyou", "monkey", "dragon", "master", "sunshine", "princess",
	"йцукен", "пароль", "куукен",
}

// ValidatePassword проверяет новый пароль по правилам §7.2.
//
// login и current передаются, чтобы отсечь два самых частых промаха: пароль,
// равный логину, и «смена» временного пароля на него же.
func ValidatePassword(newPw, confirm, currentPw, login string) error {
	if newPw != confirm {
		return ErrPasswordMismatch
	}
	if utf8.RuneCountInString(newPw) < MinPasswordLen {
		return ErrPasswordShort
	}
	// Совпадение с текущим превратило бы обязательную смену временного пароля
	// в его подтверждение — то есть отменило бы смысл must_change целиком.
	if currentPw != "" && newPw == currentPw {
		return ErrPasswordSame
	}
	low := strings.ToLower(strings.TrimSpace(newPw))
	if login != "" && low == strings.ToLower(login) {
		return ErrPasswordObvious
	}
	for _, bad := range obvious {
		if low == bad {
			return ErrPasswordObvious
		}
	}
	return nil
}
