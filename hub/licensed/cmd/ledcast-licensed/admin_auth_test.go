package main

import (
	"strings"
	"testing"
)

// Регрессия: правило длины считалось в БАЙТАХ и пропускало кириллический
// пароль из семи символов, потому что в UTF-8 он занимает 14 байт. Правило
// продублировано не было — оно просто разошлось между двумя ветками ввода.
func TestValidatePasswordCountsRunesNotBytes(t *testing.T) {
	tooShort := map[string]string{
		"кириллица 7 символов": "коротко",     // 14 байт — байтовая проверка пропускала
		"кириллица 11":         "одиннадцать", // 22 байта
		"латиница 7":           "shortpw",
		"пусто":                "",
		"эмодзи":               "🔑🔑🔑", // 12 байт, 3 символа
	}
	for name, pw := range tooShort {
		if err := validatePassword(pw); err == nil {
			t.Errorf("%s (%q, %d байт, %d символов): принят",
				name, pw, len(pw), len([]rune(pw)))
		}
	}

	longEnough := map[string]string{
		"кириллица 12":  "двенадцатьсс",
		"латиница 12":   "abcdefghijkl",
		"фраза":         "правильный-конь-батарейка",
		"ровно граница": strings.Repeat("я", minPasswordLen),
	}
	for name, pw := range longEnough {
		if err := validatePassword(pw); err != nil {
			t.Errorf("%s (%q, %d символов): отвергнут: %v", name, pw, len([]rune(pw)), err)
		}
	}
}
