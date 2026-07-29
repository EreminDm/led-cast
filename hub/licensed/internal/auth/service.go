package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"ledcastlicensed/internal/model"
	"ledcastlicensed/internal/store"
)

// Сроки сессии (§9.2).
const (
	SessionTTL = 12 * time.Hour // общий срок жизни
	IdleTTL    = 2 * time.Hour  // простой

	// BreakGlassTTL — окно одноразовой ссылки восстановления (§9.5).
	BreakGlassTTL = 15 * time.Minute

	issuer = "ledcast"
	acct   = "superuser"
)

var (
	// ErrDenied — вход не удался. Единая ошибка на все причины: какой именно
	// фактор не сошёлся, знать снаружи незачем.
	ErrDenied = errors.New("вход не выполнен")
	// ErrLimited — слишком много попыток.
	ErrLimited = errors.New("слишком много попыток")
	// ErrNotConfigured — суперадминка ещё не инициализирована.
	ErrNotConfigured = errors.New("суперадминка не инициализирована")
)

// Service — вход, сессии и восстановление.
type Service struct {
	Store   *store.Store
	Limiter *Limiter
}

// New собирает службу.
func New(st *store.Store) *Service {
	return &Service{Store: st, Limiter: NewLimiter()}
}

// Reset — то, что показывается ровно один раз после инициализации или
// восстановления.
type Reset struct {
	TOTPSecret    string
	TOTPUri       string
	RecoveryCodes []string
}

// Initialize задаёт пароль, чеканит TOTP-секрет и комплект кодов.
// Затирает всё прежнее, поэтому вызывающий обязан спросить подтверждение.
func (s *Service) Initialize(password string, now time.Time) (Reset, error) {
	hash, err := HashPassword(password)
	if err != nil {
		return Reset{}, err
	}
	return s.resetCredentials(hash, now, model.EventBreakGlass, "инициализация")
}

// resetCredentials — общий путь для init, кода восстановления и break-glass:
// новый TOTP, новые коды, все сессии погашены.
func (s *Service) resetCredentials(passwordHash string, now time.Time, kind, detail string) (Reset, error) {
	secret, err := NewTOTPSecret()
	if err != nil {
		return Reset{}, err
	}
	if err := s.Store.SetCredentials(passwordHash, secret, now); err != nil {
		return Reset{}, err
	}
	codes, err := NewRecoveryCodes(nil)
	if err != nil {
		return Reset{}, err
	}
	hashes := make([]string, 0, len(codes))
	for _, c := range codes {
		h, err := HashPassword(c)
		if err != nil {
			return Reset{}, err
		}
		hashes = append(hashes, h)
	}
	if err := s.Store.SetRecoveryCodes(hashes); err != nil {
		return Reset{}, err
	}
	// Смена учётных данных обязана выбрасывать всех: если доступ меняют
	// из-за угона, угонщик не должен пережить эту операцию в своей сессии.
	if _, err := s.Store.DeleteAllSessions(); err != nil {
		return Reset{}, err
	}
	_ = s.Store.AddEvent(model.Event{
		At: now.UTC().Format(time.RFC3339), Kind: kind, Actor: "owner", Detail: detail,
	})
	return Reset{
		TOTPSecret:    secret,
		TOTPUri:       TOTPProvisioningURI(secret, acct, issuer),
		RecoveryCodes: codes,
	}, nil
}

// Login — пароль плюс код TOTP.
func (s *Service) Login(ip, password, totpCode string, now time.Time) (string, error) {
	if ok, wait := s.Limiter.Allow(ip, now); !ok {
		return "", fmt.Errorf("%w: подождите %s", ErrLimited, wait.Round(time.Second))
	}

	creds, err := s.Store.Credentials()
	if errors.Is(err, store.ErrNotFound) {
		// Всё равно жжём время: по скорости ответа не должно быть видно,
		// настроена суперадминка или нет.
		VerifyPassword(password, "")
		s.fail(ip, now, "не инициализирована")
		return "", ErrDenied
	}
	if err != nil {
		return "", err
	}

	// Оба фактора проверяются всегда, без раннего выхода: время ответа не
	// должно подсказывать, какой из них не сошёлся.
	pwOK := VerifyPassword(password, creds.PasswordHash)
	step, totpOK := ValidateTOTP(creds.TOTPSecret, totpCode, now)

	if !pwOK || !totpOK {
		s.fail(ip, now, "неверный пароль или код")
		return "", ErrDenied
	}
	// Код одноразовый: тот же шаг второй раз не проходит.
	fresh, err := s.Store.MarkTOTPStep(step)
	if err != nil {
		return "", err
	}
	if !fresh {
		s.fail(ip, now, "повтор кода TOTP")
		return "", ErrDenied
	}

	return s.startSession(ip, now, "вход по паролю и TOTP")
}

// LoginWithRecovery — пароль плюс одноразовый код восстановления (§9.5,
// уровень 1: телефон потерян, пароль известен).
//
// Успех немедленно проворачивает TOTP-секрет и весь комплект кодов. Так не
// возникает промежуточного состояния «вошёл, но второй фактор ещё не
// настроен», в котором можно застрять надолго.
func (s *Service) LoginWithRecovery(ip, password, code string, now time.Time) (string, Reset, error) {
	if ok, wait := s.Limiter.Allow(ip, now); !ok {
		return "", Reset{}, fmt.Errorf("%w: подождите %s", ErrLimited, wait.Round(time.Second))
	}
	creds, err := s.Store.Credentials()
	if errors.Is(err, store.ErrNotFound) {
		VerifyPassword(password, "")
		s.fail(ip, now, "не инициализирована")
		return "", Reset{}, ErrDenied
	}
	if err != nil {
		return "", Reset{}, err
	}
	if !VerifyPassword(password, creds.PasswordHash) {
		s.fail(ip, now, "неверный пароль при восстановлении")
		return "", Reset{}, ErrDenied
	}

	norm := NormalizeRecoveryCode(code)
	if norm == "" {
		s.fail(ip, now, "код восстановления не разобран")
		return "", Reset{}, ErrDenied
	}
	hashes, err := s.Store.UnusedRecoveryCodes()
	if err != nil {
		return "", Reset{}, err
	}
	matched := ""
	for _, h := range hashes {
		if VerifyPassword(norm, h) {
			matched = h
			break
		}
	}
	if matched == "" {
		s.fail(ip, now, "неверный код восстановления")
		return "", Reset{}, ErrDenied
	}
	used, err := s.Store.UseRecoveryCode(matched, now)
	if err != nil {
		return "", Reset{}, err
	}
	if !used {
		s.fail(ip, now, "код восстановления уже был использован")
		return "", Reset{}, ErrDenied
	}
	_ = s.Store.AddEvent(model.Event{At: now.UTC().Format(time.RFC3339),
		Kind: model.EventRecoveryCodeUsed, Actor: "owner"})

	// Пароль остаётся прежним — его владелец знает; меняем второй фактор.
	reset, err := s.resetCredentials(creds.PasswordHash, now,
		model.EventRecoveryCodeUsed, "TOTP и коды перевыпущены")
	if err != nil {
		return "", Reset{}, err
	}
	tok, err := s.startSession(ip, now, "вход по коду восстановления")
	return tok, reset, err
}

// ConsumeBreakGlass применяет одноразовую ссылку (§9.5, уровень 2): задаёт
// новый пароль, проворачивает TOTP и коды, гасит все сессии.
func (s *Service) ConsumeBreakGlass(token, newPassword string, ip string, now time.Time) (string, Reset, error) {
	ok, err := s.Store.UseBreakGlass(HashToken(token), now)
	if err != nil {
		return "", Reset{}, err
	}
	if !ok {
		s.fail(ip, now, "недействительная ссылка break-glass")
		return "", Reset{}, ErrDenied
	}
	hash, err := HashPassword(newPassword)
	if err != nil {
		return "", Reset{}, err
	}
	reset, err := s.resetCredentials(hash, now, model.EventBreakGlass, "доступ восстановлен через SSH")
	if err != nil {
		return "", Reset{}, err
	}
	tok, err := s.startSession(ip, now, "вход после break-glass")
	return tok, reset, err
}

// IssueBreakGlass чеканит одноразовую ссылку. Вызывается только из CLI,
// изнутри контейнера — в сети этого пути нет.
func (s *Service) IssueBreakGlass(now time.Time) (string, time.Time, error) {
	tok, err := NewSessionToken()
	if err != nil {
		return "", time.Time{}, err
	}
	exp := now.Add(BreakGlassTTL)
	if err := s.Store.CreateBreakGlass(HashToken(tok), now, exp); err != nil {
		return "", time.Time{}, err
	}
	return tok, exp, nil
}

// Session проверяет токен из куки и продлевает простой.
func (s *Service) Session(token string, now time.Time) error {
	if token == "" {
		return ErrDenied
	}
	h := HashToken(token)
	if _, err := s.Store.Session(h, now, IdleTTL); err != nil {
		return ErrDenied
	}
	return s.Store.TouchSession(h, now)
}

// Logout гасит одну сессию.
func (s *Service) Logout(token string) error {
	if token == "" {
		return nil
	}
	return s.Store.DeleteSession(HashToken(token))
}

func (s *Service) startSession(ip string, now time.Time, detail string) (string, error) {
	_ = s.Store.PruneSessions(now)
	tok, err := NewSessionToken()
	if err != nil {
		return "", err
	}
	if err := s.Store.CreateSession(HashToken(tok), now, now.Add(SessionTTL), ip); err != nil {
		return "", err
	}
	s.Limiter.Success(ip)
	_ = s.Store.AddEvent(model.Event{At: now.UTC().Format(time.RFC3339),
		Kind: model.EventLoginOK, Actor: ip, Detail: detail})
	return tok, nil
}

func (s *Service) fail(ip string, now time.Time, detail string) {
	s.Limiter.Fail(ip, now)
	_ = s.Store.AddEvent(model.Event{At: now.UTC().Format(time.RFC3339),
		Kind: model.EventLoginFail, Actor: ip, Detail: detail})
}

// --- CSRF ---

// CSRFToken выводится из токена сессии, поэтому не требует хранения.
//
// Это безопасно ровно потому, что сам токен сессии недоступен странице:
// кука HttpOnly и SameSite=Strict. Не зная токена, чужой сайт не может
// посчитать это значение, а значит и подделать запрос.
func CSRFToken(sessionToken string) string {
	m := hmac.New(sha256.New, []byte(sessionToken))
	m.Write([]byte("ledcast-csrf-v1"))
	return hex.EncodeToString(m.Sum(nil))[:32]
}

// CheckCSRF сверяет присланное значение за постоянное время.
func CheckCSRF(sessionToken, got string) bool {
	want := CSRFToken(sessionToken)
	return hmac.Equal([]byte(want), []byte(got))
}

// ErrTOTPReused — код аутентификатора уже был использован.
//
// Отдельная ошибка, а не ErrDenied, и это важно. Вход гасит использованный шаг
// (MarkTOTPStep) — защита от переигрывания подсмотренного кода. Значит
// подтверждение действия ТЕМ ЖЕ кодом в том же 30-секундном окне будет
// отвергнуто, и без отдельного сообщения это выглядит как «система сломалась»,
// а не как защита (spec_18 §9.2).
var ErrTOTPReused = errors.New("код уже использован")

// ConfirmOwner проверяет пароль владельца и код аутентификатора для ОДНОГО
// действия (spec_18 §9.2).
//
// Подтверждение действует на одно действие, не на сессию и не на окно времени:
// «подтвердил на 10 минут» — ровно та дыра, ради закрытия которой оно и
// вводится. Поэтому здесь нет ни кэша, ни отметки в сессии.
func (s *Service) ConfirmOwner(password, totpCode string, now time.Time) error {
	creds, err := s.Store.Credentials()
	if err != nil {
		return ErrDenied
	}
	// Оба фактора считаются всегда, без раннего выхода: время ответа не должно
	// подсказывать, какой из них не сошёлся.
	pwOK := VerifyPassword(password, creds.PasswordHash)
	step, totpOK := ValidateTOTP(creds.TOTPSecret, totpCode, now)
	if !pwOK || !totpOK {
		return ErrDenied
	}
	fresh, err := s.Store.MarkTOTPStep(step)
	if err != nil {
		return err
	}
	if !fresh {
		return ErrTOTPReused
	}
	return nil
}
