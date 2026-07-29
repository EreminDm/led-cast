package auth

import (
	"errors"
	"fmt"
	"time"

	"ledcasthub/internal/model"
	"ledcasthub/internal/store"
)

// Сроки сессии (spec_18 §7.1).
//
// Простой длиннее, чем 2 ч у суперадминки, намеренно: оператор кампаний сидит в
// админке рабочий день, и выкидывать его после обеда — способ научить его
// держать вкладку открытой на общем компьютере.
const (
	SessionTTL = 12 * time.Hour
	IdleTTL    = 4 * time.Hour
)

var (
	// ErrDenied — вход не удался. Единая ошибка на все причины: какой именно
	// фактор не сошёлся — неверный логин, неверный пароль, отключённая учётка
	// или отключённый клиент — знать снаружи незачем (§7.3).
	ErrDenied = errors.New("вход не выполнен")
	// ErrLimited — слишком много попыток.
	ErrLimited = errors.New("слишком много попыток")
)

// Service — вход, сессии и смена пароля клиентских учёток.
type Service struct {
	Store   *store.Store
	Limiter *Limiter
}

// New собирает службу.
func New(st *store.Store) *Service {
	return &Service{Store: st, Limiter: NewLimiter()}
}

// Identity — кто пришёл. Кладётся в контекст запроса middleware'ом.
type Identity struct {
	User    model.User
	Tenant  model.Tenant
	Session model.UserSession
	// Scoped — область видимости этого клиента (spec_18 §6.2). Хендлеры берут
	// хранилище только отсюда: другого способа добраться до тенантных данных у
	// них нет, поэтому «забыл ограничить выборку» не компилируется.
	Scoped *store.Scoped
}

// Login проверяет логин с паролем и открывает сессию.
//
// Возвращает сам токен (его кладут в куку) и учётку — вызывающему нужно знать
// про MustChange, чтобы решить, урезана сессия или нет.
func (s *Service) Login(login, password, ip, ua string, now time.Time) (string, model.User, error) {
	if ok, wait := s.Limiter.Allow(ip, now); !ok {
		return "", model.User{}, fmt.Errorf("%w: подождите %s", ErrLimited, wait.Round(time.Second))
	}

	u, err := s.Store.UserByLogin(login)
	if errors.Is(err, store.ErrNotFound) {
		// Всё равно жжём время: по скорости ответа не должно быть видно,
		// существует такой логин или нет, иначе список логинов перебирается
		// секундомером (§7.3).
		VerifyPassword(password, "")
		s.fail("", "", ip, now, "неизвестный логин")
		return "", model.User{}, ErrDenied
	}
	if err != nil {
		return "", model.User{}, err
	}

	// Пароль проверяется ВСЕГДА, даже если учётка отключена или клиент
	// заблокирован: иначе по времени ответа видно, что логин существует, а
	// заодно — что клиента отключили за неуплату (§7.3).
	pwOK := VerifyPassword(password, u.PasswordHash)

	blocked := u.Status != model.UserActive
	tenant, terr := s.Store.GetTenant(u.TenantID)
	if terr != nil || tenant.Status != model.TenantActive {
		blocked = true
	}

	if !pwOK || blocked {
		detail := "неверный пароль"
		if pwOK && blocked {
			// В журнал причина пишется точно — наружу по-прежнему нет.
			detail = "учётка или клиент отключены"
		}
		s.fail(u.ID, u.TenantID, ip, now, detail)
		return "", model.User{}, ErrDenied
	}

	tok, err := s.startSession(u, ip, ua, now, model.SessionUser)
	if err != nil {
		return "", model.User{}, err
	}
	return tok, u, nil
}

// Resolve разрешает токен из куки в личность и продлевает простой.
func (s *Service) Resolve(token string, now time.Time) (Identity, error) {
	if token == "" {
		return Identity{}, ErrDenied
	}
	h := HashToken(token)
	sess, err := s.Store.Session(h, now, IdleTTL)
	if err != nil {
		return Identity{}, ErrDenied
	}
	u, err := s.Store.GetUser(sess.UserID)
	if err != nil {
		return Identity{}, ErrDenied
	}
	// Учётку могли отключить, а клиента — заблокировать уже после входа.
	// Сессия обязана умереть при ближайшем запросе, а не дожить до TTL (§9.4).
	if u.Status != model.UserActive {
		_ = s.Store.DeleteSession(h)
		return Identity{}, ErrDenied
	}
	tenant, err := s.Store.GetTenant(u.TenantID)
	if err != nil || tenant.Status != model.TenantActive {
		_ = s.Store.DeleteSession(h)
		return Identity{}, ErrDenied
	}
	if err := s.Store.TouchSession(h, now); err != nil {
		return Identity{}, err
	}
	return Identity{
		User: u, Tenant: tenant, Session: sess,
		Scoped: s.Store.For(u.TenantID),
	}, nil
}

// Logout гасит одну сессию.
func (s *Service) Logout(token string) error {
	if token == "" {
		return nil
	}
	return s.Store.DeleteSession(HashToken(token))
}

// ChangePassword меняет пароль и ПРОВОРАЧИВАЕТ сессию (spec_18 §7.2).
//
// Возвращает новый токен: старый гасится вместе со всеми прочими сессиями
// пользователя. Проворот нужен против фиксации сессии — тот, кто знал временный
// пароль, мог заранее открыть сессию и пережить бы смену без него.
func (s *Service) ChangePassword(u model.User, current, newPw, confirm, oldToken, ip, ua string, now time.Time) (string, error) {
	if !VerifyPassword(current, u.PasswordHash) {
		return "", ErrDenied
	}
	if err := ValidatePassword(newPw, confirm, current, u.Login); err != nil {
		return "", err
	}
	hash, err := HashPassword(newPw)
	if err != nil {
		return "", err
	}
	if err := s.Store.SetUserPassword(u.ID, hash); err != nil {
		return "", err
	}
	// Гасим ВСЕ сессии, включая текущую: новую выдаём ниже. Порядок именно
	// такой — сначала снести всё, потом открыть одну, иначе свежая сессия
	// попала бы под собственную же зачистку.
	if _, err := s.Store.DeleteUserSessions(u.ID, ""); err != nil {
		return "", err
	}
	_ = s.Store.DeleteSession(HashToken(oldToken))

	u.PasswordHash = hash
	u.MustChange = false
	tok, err := s.startSession(u, ip, ua, now, model.SessionUser)
	if err != nil {
		return "", err
	}
	_ = s.Store.AddEvent(model.HubEvent{
		At: now.UTC().Format(time.RFC3339), TenantID: u.TenantID, UserID: u.ID,
		Kind: model.EventPasswordChanged, IP: ip,
	})
	return tok, nil
}

func (s *Service) startSession(u model.User, ip, ua string, now time.Time, kind string) (string, error) {
	_ = s.Store.PruneSessions(now)
	tok, err := NewSessionToken()
	if err != nil {
		return "", err
	}
	if err := s.Store.CreateSession(model.UserSession{
		TokenHash: HashToken(tok),
		UserID:    u.ID,
		CreatedAt: now.UTC().Format(time.RFC3339),
		LastSeen:  now.UTC().Format(time.RFC3339),
		ExpiresAt: now.Add(SessionTTL).UTC().Format(time.RFC3339),
		IP:        ip,
		UserAgent: ua,
		Kind:      kind,
	}); err != nil {
		return "", err
	}
	s.Limiter.Success(ip)
	_ = s.Store.TouchUserLogin(u.ID, now)
	_ = s.Store.AddEvent(model.HubEvent{
		At: now.UTC().Format(time.RFC3339), TenantID: u.TenantID, UserID: u.ID,
		Kind: model.EventLoginOK, IP: ip, Detail: ua,
	})
	return tok, nil
}

// fail пишет неудачную попытку в журнал и двигает счётчик лимитера.
func (s *Service) fail(userID, tenantID, ip string, now time.Time, detail string) {
	s.Limiter.Fail(ip, now)
	_ = s.Store.AddEvent(model.HubEvent{
		At: now.UTC().Format(time.RFC3339), TenantID: tenantID, UserID: userID,
		Kind: model.EventLoginFail, IP: ip, Detail: detail,
	})
}

// StartOwnerView открывает сессию режима наблюдения владельца (spec_18 §10).
//
// Учётки под ней нет: владелец не является пользователем клиента и не должен им
// притворяться. Поэтому заводится служебная запись с ролью viewer, помеченная
// origin=superadmin, — она видна в списке пользователей клиента, и это
// намеренно: клиент вправе знать, что к нему заходили.
func (s *Service) StartOwnerView(tenantID, ip, ua string, ttl time.Duration, now time.Time) (string, error) {
	u, err := s.Store.EnsureOwnerViewUser(tenantID, now)
	if err != nil {
		return "", err
	}
	tok, err := NewSessionToken()
	if err != nil {
		return "", err
	}
	if err := s.Store.CreateSession(model.UserSession{
		TokenHash: HashToken(tok),
		UserID:    u.ID,
		CreatedAt: now.UTC().Format(time.RFC3339),
		LastSeen:  now.UTC().Format(time.RFC3339),
		ExpiresAt: now.Add(ttl).UTC().Format(time.RFC3339),
		IP:        ip,
		UserAgent: ua,
		Kind:      model.SessionOwnerView,
	}); err != nil {
		return "", err
	}
	// Событие в журнал КЛИЕНТА: он вправе знать, что к нему заходили.
	_ = s.Store.AddEvent(model.HubEvent{
		At: now.UTC().Format(time.RFC3339), TenantID: tenantID, UserID: u.ID,
		Kind: model.EventOwnerViewOpened, IP: ip, Detail: "просмотр поставщиком",
	})
	return tok, nil
}
