package auth

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ledcastlicensed/internal/model"
	"ledcastlicensed/internal/store"
)

var t0 = time.Date(2026, 7, 21, 12, 0, 0, 0, time.UTC)

const pw = "правильный-конь-батарейка-скоба"

func svc(t *testing.T) (*Service, Reset) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "licensed.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := New(st)
	r, err := s.Initialize(pw, t0)
	if err != nil {
		t.Fatal(err)
	}
	return s, r
}

// code возвращает действующий TOTP на момент now.
func code(t *testing.T, secret string, now time.Time) string {
	t.Helper()
	key, err := b32.DecodeString(normalizeSecret(secret))
	if err != nil {
		t.Fatal(err)
	}
	return totpAt(key, uint64(now.Unix())/uint64(totpStep.Seconds()))
}

// --- Пароль ---

func TestPasswordRoundTrip(t *testing.T) {
	h, err := HashPassword(pw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$") {
		t.Fatalf("не PHC: %q", h)
	}
	if !VerifyPassword(pw, h) {
		t.Fatal("верный пароль отвергнут")
	}
	if VerifyPassword(pw+"x", h) {
		t.Fatal("неверный пароль принят")
	}
	// Соль случайна: два хэша одного пароля не совпадают.
	h2, _ := HashPassword(pw)
	if h == h2 {
		t.Fatal("хэши совпали — соль не используется")
	}
}

func TestVerifyPasswordRejectsGarbageHash(t *testing.T) {
	for name, h := range map[string]string{
		"пусто":          "",
		"мусор":          "не-хэш",
		"чужой алгоритм": "$bcrypt$v=19$m=1,t=1,p=1$c2E$aGFzaA",
		"обрезанный":     "$argon2id$v=19$m=65536,t=3,p=4$c2E",
	} {
		if VerifyPassword(pw, h) {
			t.Errorf("%s: принят", name)
		}
	}
}

// --- TOTP ---

func TestTOTPValidates(t *testing.T) {
	secret, err := NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	now := t0
	c := code(t, secret, now)

	if _, ok := ValidateTOTP(secret, c, now); !ok {
		t.Fatal("свежий код отвергнут")
	}
	// Допуск ±1 шаг: часы телефона и сервера редко сходятся идеально.
	if _, ok := ValidateTOTP(secret, c, now.Add(totpStep)); !ok {
		t.Fatal("код не принят на следующем шаге (допуск ±1)")
	}
	if _, ok := ValidateTOTP(secret, c, now.Add(-totpStep)); !ok {
		t.Fatal("код не принят на предыдущем шаге")
	}
	// А за пределами допуска — нет.
	if _, ok := ValidateTOTP(secret, c, now.Add(3*totpStep)); ok {
		t.Fatal("протухший код принят")
	}
	if _, ok := ValidateTOTP(secret, "000000", now); ok {
		if code(t, secret, now) != "000000" {
			t.Fatal("произвольный код принят")
		}
	}
}

func TestTOTPTolerantInput(t *testing.T) {
	secret, _ := NewTOTPSecret()
	c := code(t, secret, t0)
	// Секрет переписывают руками — регистр, пробелы и padding не должны мешать.
	for name, s := range map[string]string{
		"нижний регистр": strings.ToLower(secret),
		"с пробелами":    FormatSecret(secret),
		"с padding":      secret + "===",
	} {
		if _, ok := ValidateTOTP(s, c, t0); !ok {
			t.Errorf("%s: секрет не принят", name)
		}
	}
	if _, ok := ValidateTOTP(secret, " "+c+" ", t0); !ok {
		t.Error("код с пробелами не принят")
	}
}

func TestProvisioningURI(t *testing.T) {
	secret, _ := NewTOTPSecret()
	uri := TOTPProvisioningURI(secret, "superuser", "ledcast")
	for _, want := range []string{"otpauth://totp/", "secret=", "digits=6", "period=30", "algorithm=SHA1"} {
		if !strings.Contains(uri, want) {
			t.Errorf("в URI нет %q: %s", want, uri)
		}
	}
}

// --- Вход ---

func TestLoginHappyPath(t *testing.T) {
	s, r := svc(t)
	tok, err := s.Login("203.0.113.1", pw, code(t, r.TOTPSecret, t0), t0)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if tok == "" {
		t.Fatal("пустой токен")
	}
	if err := s.Session(tok, t0.Add(time.Minute)); err != nil {
		t.Fatalf("сессия не действует: %v", err)
	}
}

func TestLoginRejects(t *testing.T) {
	s, r := svc(t)
	now := t0

	cases := map[string]struct{ pw, code string }{
		"неверный пароль": {pw + "x", code(t, r.TOTPSecret, now)},
		"неверный TOTP":   {pw, "000001"},
		"оба неверны":     {pw + "x", "000001"},
		"пустой TOTP":     {pw, ""},
		"пустой пароль":   {"", code(t, r.TOTPSecret, now)},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Каждый случай с чистого адреса, чтобы не упереться в лимитер.
			if _, err := s.Login("10.0.0."+name[:1], c.pw, c.code, now); err == nil {
				t.Fatal("вход разрешён")
			}
		})
	}
}

// Подсмотренный код действует до полутора минут. Без этой защиты второй
// фактор на это время превращается в первый.
func TestTOTPCodeCannotBeReused(t *testing.T) {
	s, r := svc(t)
	c := code(t, r.TOTPSecret, t0)

	if _, err := s.Login("203.0.113.2", pw, c, t0); err != nil {
		t.Fatalf("первый вход: %v", err)
	}
	if _, err := s.Login("203.0.113.3", pw, c, t0.Add(5*time.Second)); err == nil {
		t.Fatal("тот же код TOTP принят повторно")
	}
}

func TestLoginBeforeInitialize(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "licensed.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := New(st)
	if _, err := s.Login("203.0.113.4", pw, "123456", t0); err == nil {
		t.Fatal("вход в неинициализированную суперадминку")
	}
}

// --- Лимит попыток ---

func TestRateLimitKicksIn(t *testing.T) {
	s, _ := svc(t)
	const ip = "198.51.100.9"
	now := t0

	// Первые попытки прощаются без задержки.
	for i := 0; i < freeAttempts; i++ {
		if _, err := s.Login(ip, "неверный", "000000", now); err == nil {
			t.Fatal("вход разрешён с неверными данными")
		}
	}
	// Дальше включается задержка.
	_, err := s.Login(ip, "неверный", "000000", now)
	if err == nil {
		t.Fatal("вход разрешён")
	}
	_, err = s.Login(ip, "неверный", "000000", now)
	if !strings.Contains(err.Error(), "подождите") {
		t.Fatalf("лимитер не включился: %v", err)
	}

	// Другой адрес не должен страдать от чужих промахов.
	if _, err := s.Login("198.51.100.10", "неверный", "000000", now); err == nil {
		t.Fatal("вход разрешён")
	} else if strings.Contains(err.Error(), "подождите") {
		t.Fatal("лимит по одному адресу задел другой")
	}
}

func TestBackoffGrowsAndCaps(t *testing.T) {
	prev := time.Duration(0)
	for fails := freeAttempts + 1; fails < freeAttempts+20; fails++ {
		d := backoff(fails)
		if d < prev {
			t.Fatalf("задержка уменьшилась: %v → %v", prev, d)
		}
		if d > maxDelay {
			t.Fatalf("задержка %v превысила потолок %v", d, maxDelay)
		}
		prev = d
	}
	if prev != maxDelay {
		t.Fatalf("потолок не достигнут: %v", prev)
	}
}

func TestSuccessResetsLimiter(t *testing.T) {
	s, r := svc(t)
	const ip = "198.51.100.20"
	for i := 0; i < freeAttempts; i++ {
		s.Login(ip, "неверный", "000000", t0)
	}
	if _, err := s.Login(ip, pw, code(t, r.TOTPSecret, t0), t0); err != nil {
		t.Fatalf("верный вход после промахов: %v", err)
	}
	if ok, _ := s.Limiter.Allow(ip, t0); !ok {
		t.Fatal("счётчик не сброшен после удачного входа")
	}
}

// --- Сессии ---

func TestSessionLifecycle(t *testing.T) {
	s, r := svc(t)
	tok, err := s.Login("203.0.113.5", pw, code(t, r.TOTPSecret, t0), t0)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("живая", func(t *testing.T) {
		if err := s.Session(tok, t0.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("чужой токен", func(t *testing.T) {
		if err := s.Session("подделка", t0.Add(time.Minute)); err == nil {
			t.Fatal("принят чужой токен")
		}
	})
	t.Run("простой", func(t *testing.T) {
		// Последнее касание было на t0+1ч (подтест «живая»).
		if err := s.Session(tok, t0.Add(time.Hour).Add(IdleTTL+time.Minute)); err == nil {
			t.Fatal("сессия пережила простой")
		}
	})
	t.Run("выход", func(t *testing.T) {
		tok2, _ := s.Login("203.0.113.6", pw, code(t, r.TOTPSecret, t0.Add(2*totpStep)), t0.Add(2*totpStep))
		if err := s.Logout(tok2); err != nil {
			t.Fatal(err)
		}
		if err := s.Session(tok2, t0.Add(2*totpStep)); err == nil {
			t.Fatal("сессия жива после выхода")
		}
	})
}

func TestSessionExpiresByTTL(t *testing.T) {
	s, r := svc(t)
	tok, _ := s.Login("203.0.113.7", pw, code(t, r.TOTPSecret, t0), t0)
	if err := s.Session(tok, t0.Add(SessionTTL+time.Minute)); err == nil {
		t.Fatal("сессия пережила общий срок")
	}
}

// --- Восстановление (§9.5) ---

func TestRecoveryCodeWorksOnceAndRotates(t *testing.T) {
	s, r := svc(t)
	if len(r.RecoveryCodes) != recoveryCount {
		t.Fatalf("кодов %d, ждали %d", len(r.RecoveryCodes), recoveryCount)
	}
	first := r.RecoveryCodes[0]

	tok, reset, err := s.LoginWithRecovery("203.0.113.8", pw, first, t0)
	if err != nil {
		t.Fatalf("восстановление: %v", err)
	}
	if tok == "" {
		t.Fatal("нет сессии после восстановления")
	}
	// Второй фактор обязан провернуться: старый секрет больше не действует.
	if reset.TOTPSecret == r.TOTPSecret {
		t.Fatal("TOTP-секрет не сменился — остался бы на потерянном телефоне")
	}
	if len(reset.RecoveryCodes) != recoveryCount {
		t.Fatal("не выпущен новый комплект кодов")
	}

	// Тот же код второй раз не работает.
	if _, _, err := s.LoginWithRecovery("203.0.113.9", pw, first, t0); err == nil {
		t.Fatal("код восстановления сработал повторно")
	}
	// Старые коды тоже погашены — комплект заменён целиком.
	if _, _, err := s.LoginWithRecovery("203.0.113.11", pw, r.RecoveryCodes[1], t0); err == nil {
		t.Fatal("код из старого комплекта ещё работает")
	}
	// Новым кодом — можно.
	if _, _, err := s.LoginWithRecovery("203.0.113.12", pw, reset.RecoveryCodes[0], t0); err != nil {
		t.Fatalf("новый код не работает: %v", err)
	}
}

func TestRecoveryNeedsPassword(t *testing.T) {
	s, r := svc(t)
	if _, _, err := s.LoginWithRecovery("203.0.113.13", "не тот пароль", r.RecoveryCodes[0], t0); err == nil {
		t.Fatal("восстановление прошло без пароля")
	}
	// Код при этом не должен сгореть.
	if _, _, err := s.LoginWithRecovery("203.0.113.14", pw, r.RecoveryCodes[0], t0); err != nil {
		t.Fatalf("код сгорел от неверного пароля: %v", err)
	}
}

func TestRecoveryCodeNormalization(t *testing.T) {
	s, r := svc(t)
	c := r.RecoveryCodes[0]
	sloppy := strings.ToLower(strings.ReplaceAll(c, "-", " "))
	if _, _, err := s.LoginWithRecovery("203.0.113.15", pw, sloppy, t0); err != nil {
		t.Fatalf("код, переписанный с бумаги, не принят: %v", err)
	}
}

func TestBreakGlass(t *testing.T) {
	s, r := svc(t)
	// Сессия, которая существовала до восстановления.
	old, err := s.Login("203.0.113.16", pw, code(t, r.TOTPSecret, t0), t0)
	if err != nil {
		t.Fatal(err)
	}

	tok, exp, err := s.IssueBreakGlass(t0)
	if err != nil {
		t.Fatal(err)
	}
	if !exp.Equal(t0.Add(BreakGlassTTL)) {
		t.Fatalf("срок ссылки %v", exp)
	}

	const newPw = "новый-пароль-после-восстановления"
	sess, reset, err := s.ConsumeBreakGlass(tok, newPw, "203.0.113.17", t0.Add(time.Minute))
	if err != nil {
		t.Fatalf("ConsumeBreakGlass: %v", err)
	}
	if sess == "" || reset.TOTPSecret == "" || len(reset.RecoveryCodes) == 0 {
		t.Fatalf("неполный результат: %+v", reset)
	}

	// Прежние сессии обязаны быть погашены: если доступ восстанавливают
	// из-за угона, угонщика надо выбросить.
	if err := s.Session(old, t0.Add(2*time.Minute)); err == nil {
		t.Fatal("старая сессия пережила break-glass")
	}

	// Новый пароль работает, старый — нет.
	later := t0.Add(5 * totpStep)
	if _, err := s.Login("203.0.113.18", newPw, code(t, reset.TOTPSecret, later), later); err != nil {
		t.Fatalf("новый пароль не работает: %v", err)
	}
	if _, err := s.Login("203.0.113.19", pw, code(t, reset.TOTPSecret, later.Add(totpStep)), later.Add(totpStep)); err == nil {
		t.Fatal("старый пароль ещё работает")
	}
}

func TestBreakGlassLinkIsOneShotAndExpires(t *testing.T) {
	t.Run("одноразовая", func(t *testing.T) {
		s, _ := svc(t)
		tok, _, _ := s.IssueBreakGlass(t0)
		if _, _, err := s.ConsumeBreakGlass(tok, "первый-пароль", "ip", t0); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.ConsumeBreakGlass(tok, "второй-пароль", "ip", t0); err == nil {
			t.Fatal("ссылка сработала повторно")
		}
	})
	t.Run("просроченная", func(t *testing.T) {
		s, _ := svc(t)
		tok, _, _ := s.IssueBreakGlass(t0)
		if _, _, err := s.ConsumeBreakGlass(tok, "пароль", "ip", t0.Add(BreakGlassTTL+time.Minute)); err == nil {
			t.Fatal("просроченная ссылка сработала")
		}
	})
	t.Run("выдуманная", func(t *testing.T) {
		s, _ := svc(t)
		if _, _, err := s.ConsumeBreakGlass("выдуманный-токен", "пароль", "ip", t0); err == nil {
			t.Fatal("выдуманная ссылка сработала")
		}
	})
}

// --- CSRF ---

func TestCSRF(t *testing.T) {
	tok, _ := NewSessionToken()
	other, _ := NewSessionToken()

	c := CSRFToken(tok)
	if c == "" || len(c) != 32 {
		t.Fatalf("токен CSRF = %q", c)
	}
	if !CheckCSRF(tok, c) {
		t.Fatal("свой токен отвергнут")
	}
	if CheckCSRF(other, c) {
		t.Fatal("токен от чужой сессии принят")
	}
	if CheckCSRF(tok, "") || CheckCSRF(tok, c[:16]) {
		t.Fatal("принят пустой/обрезанный токен")
	}
}

func TestEventsRecorded(t *testing.T) {
	s, r := svc(t)
	s.Login("203.0.113.30", "неверный", "000000", t0)
	s.Login("203.0.113.30", pw, code(t, r.TOTPSecret, t0), t0)

	events, err := s.Store.Events("", 50)
	if err != nil {
		t.Fatal(err)
	}
	var ok, fail bool
	for _, e := range events {
		switch e.Kind {
		case model.EventLoginOK:
			ok = true
			if e.Actor != "203.0.113.30" {
				t.Errorf("в журнале нет адреса: %+v", e)
			}
		case model.EventLoginFail:
			fail = true
		}
	}
	if !ok || !fail {
		t.Fatalf("в журнале нет входов: ok=%v fail=%v", ok, fail)
	}
}
