package licensekey

import (
	"bytes"
	"strings"
	"testing"
)

func TestNewIsNormalizable(t *testing.T) {
	for i := 0; i < 200; i++ {
		k, err := New(nil)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if len(k) != len(prefix)+3+bodyLen { // LC + три дефиса + 15
			t.Fatalf("длина %q = %d", k, len(k))
		}
		if !strings.HasPrefix(k, "LC-") {
			t.Fatalf("нет префикса: %q", k)
		}
		got, err := Normalize(k)
		if err != nil {
			t.Fatalf("Normalize(%q): %v", k, err)
		}
		if got != k {
			t.Fatalf("не канонично: New=%q Normalize=%q", k, got)
		}
	}
}

func TestNormalizeAcceptsSloppyInput(t *testing.T) {
	// Один и тот же ключ, записанный так, как его реально перепишут с наклейки.
	const canonical = "LC-4K7NP-9WQ2M-XRT8H"
	body := strings.ReplaceAll(strings.TrimPrefix(canonical, "LC-"), "-", "")
	fixed := body[:payloadLen] + string(checksum(body[:payloadLen]))
	canon := format(fixed)

	raw := strings.TrimPrefix(canon, "LC-")
	flat := strings.ReplaceAll(raw, "-", "")

	cases := map[string]string{
		"канонический":   canon,
		"без префикса":   flat,
		"нижний регистр": strings.ToLower(canon),
		"с пробелами":    strings.ReplaceAll(canon, "-", " "),
		"без разделений": "LC" + flat,
		"подчёркивания":  strings.ReplaceAll(canon, "-", "_"),
	}
	for name, in := range cases {
		got, err := Normalize(in)
		if err != nil {
			t.Errorf("%s: Normalize(%q): %v", name, in, err)
			continue
		}
		if got != canon {
			t.Errorf("%s: получили %q, ждали %q", name, got, canon)
		}
	}
}

func TestNormalizeMapsConfusables(t *testing.T) {
	// Ключ, тело которого содержит 1 и 0 — их и перепишут как I/l и O.
	payload := "10101010101010"[:payloadLen]
	canon := format(payload + string(checksum(payload)))

	for _, sub := range []struct{ name, from, to string }{
		{"I вместо 1", "1", "I"},
		{"l вместо 1", "1", "l"},
		{"O вместо 0", "0", "O"},
	} {
		in := strings.ReplaceAll(canon, sub.from, sub.to)
		got, err := Normalize(in)
		if err != nil {
			t.Errorf("%s: Normalize(%q): %v", sub.name, in, err)
			continue
		}
		if got != canon {
			t.Errorf("%s: получили %q, ждали %q", sub.name, got, canon)
		}
	}
}

func TestChecksumCatchesSingleCharErrors(t *testing.T) {
	k, _ := New(nil)
	body := strings.ReplaceAll(strings.TrimPrefix(k, "LC-"), "-", "")

	missed := 0
	total := 0
	for i := 0; i < payloadLen; i++ {
		for _, c := range []byte(alphabet) {
			if c == body[i] {
				continue
			}
			total++
			broken := []byte(body)
			broken[i] = c
			if _, err := Normalize(format(string(broken))); err == nil {
				missed++
			}
		}
	}
	// Одиночная подмена сдвигает сумму на (i+1)·Δ mod 32. При чётном весе и
	// Δ = 16 сдвиг равен нулю — такие подмены проскакивают. Это известный
	// размен в пользу полного покрытия перестановок (см. checksum).
	// Порог фиксируем, чтобы заметить регресс, если формулу тронут.
	if total == 0 {
		t.Fatal("нет случаев")
	}
	rate := float64(missed) / float64(total)
	t.Logf("пропущено одиночных подмен: %d из %d (%.1f%%)", missed, total, rate*100)
	if rate > 0.10 {
		t.Fatalf("контрольный символ ловит слишком мало: пропуск %.1f%%", rate*100)
	}
}

func TestChecksumCatchesAdjacentTranspositions(t *testing.T) {
	k, _ := New(nil)
	body := strings.ReplaceAll(strings.TrimPrefix(k, "LC-"), "-", "")

	checked, missed := 0, 0
	for i := 0; i+1 < payloadLen; i++ {
		if body[i] == body[i+1] {
			continue // перестановка одинаковых — не опечатка
		}
		checked++
		swapped := []byte(body)
		swapped[i], swapped[i+1] = swapped[i+1], swapped[i]
		if _, err := Normalize(format(string(swapped))); err == nil {
			missed++
		}
	}
	if checked == 0 {
		t.Skip("в этом ключе нет различающихся соседей")
	}
	t.Logf("пропущено перестановок: %d из %d", missed, checked)
	if missed*2 > checked {
		t.Fatalf("перестановки почти не ловятся: %d из %d", missed, checked)
	}
}

func TestNormalizeRejects(t *testing.T) {
	valid, _ := New(nil)
	cases := map[string]string{
		"пусто":                "",
		"короткий":             "LC-4K7NP",
		"длинный":              valid + "X",
		"буква U вне алфавита": "LC-UUUUU-UUUUU-UUUUU",
		"мусор":                "не ключ вовсе",
	}
	for name, in := range cases {
		if _, err := Normalize(in); err == nil {
			t.Errorf("%s: %q принят, а не должен", name, in)
		}
	}
}

func TestNewIsUnique(t *testing.T) {
	seen := make(map[string]bool, 2000)
	for i := 0; i < 2000; i++ {
		k, err := New(nil)
		if err != nil {
			t.Fatal(err)
		}
		if seen[k] {
			t.Fatalf("повтор ключа на итерации %d: %s", i, k)
		}
		seen[k] = true
	}
}

func TestNewUsesProvidedRandomness(t *testing.T) {
	// Детерминированный источник → детерминированный ключ (нужно для тестов
	// вышестоящих слоёв).
	a, err := New(bytes.NewReader(bytes.Repeat([]byte{0}, payloadLen)))
	if err != nil {
		t.Fatal(err)
	}
	b, err := New(bytes.NewReader(bytes.Repeat([]byte{0}, payloadLen)))
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatalf("не детерминирован: %q vs %q", a, b)
	}
	if _, err := New(bytes.NewReader([]byte{1, 2, 3})); err == nil {
		t.Fatal("короткий источник должен давать ошибку")
	}
}

func TestTail(t *testing.T) {
	k, _ := New(nil)
	if got := Tail(k); got != k[len(k)-groupLen:] {
		t.Fatalf("Tail(%q) = %q", k, got)
	}
	if got := Tail("мусор"); got != "?????" {
		t.Fatalf("Tail(мусор) = %q", got)
	}
}
