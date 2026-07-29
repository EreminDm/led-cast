package model

// Многоклиентность хаба (spec_18): тенанты, учётные записи, роли, журнал.

// Статусы тенанта (spec_18 §9.4, §9.6).
//
// TenantDeleted — надгробие, а не удалённая строка: события продолжают
// ссылаться на что-то осмысленное, а tenant_id никогда не переиспользуется.
const (
	TenantActive    = "active"
	TenantSuspended = "suspended"
	TenantDeleted   = "deleted"
)

// Роли (spec_18 §4.3). Разделительная линия между admin и operator проведена
// по СЕКРЕТАМ, а не по «важности»: provision и rotate-token отдают pull-токен
// экрана и лицензионный ключ — рядовому оператору кампаний они не нужны.
const (
	RoleAdmin    = "admin"
	RoleOperator = "operator"
	RoleViewer   = "viewer"
)

// Статусы учётной записи.
const (
	UserActive   = "active"
	UserDisabled = "disabled"
)

// Кто завёл учётку (spec_18 §9.3). Учётки origin=tenant суперадминка не
// чеканила, но обязана видеть — они доезжают до неё росписью при синхронизации.
const (
	OriginSuperadmin = "superadmin"
	OriginTenant     = "tenant"
)

// Виды сессий (spec_18 §10). SessionOwnerView — режим наблюдения владельца:
// строго read-only и с заметной плашкой в интерфейсе.
const (
	SessionUser      = "user"
	SessionOwnerView = "owner_view"
)

// ScreenQuotaUnknown — квота ещё не получена от лицензионного сервиса
// (spec_18 §9.5). Отличать её от нуля обязательно: холодный старт при
// недоступном сервисе не имеет права запрещать клиенту заводить экраны.
const ScreenQuotaUnknown = -1

// Виды событий журнала (spec_18 §7.5).
//
// EventProvisionViewed и EventTokenRotated обязательны: это выдача секретов, и
// знать, кто и когда их смотрел, важнее, чем всё остальное в этом списке.
const (
	EventLoginOK         = "login_ok"
	EventLoginFail       = "login_fail"
	EventLogout          = "logout"
	EventPasswordChanged = "password_changed"
	EventPasswordReset   = "password_reset" // выдан новый временный пароль
	EventUserCreated     = "user_created"
	EventUserEnabled     = "user_enabled"
	EventUserDisabled    = "user_disabled"
	EventTOTPEnabled     = "totp_enabled"
	EventTOTPDisabled    = "totp_disabled"
	EventTOTPReset       = "totp_reset"
	EventSessionsRevoked = "sessions_revoked"
	EventPlayerSaved     = "player_saved"
	EventPlayerDeleted   = "player_deleted"
	EventProvisionViewed = "provision_viewed"
	EventTokenRotated    = "token_rotated"
	EventCampaignSaved   = "campaign_saved"
	EventCampaignDeleted = "campaign_deleted"
	EventAssetDeleted    = "asset_deleted"
	EventSyncTriggered   = "sync_triggered"
	EventTenantSuspended = "tenant_suspended"
	EventTenantDeleted   = "tenant_deleted"
	EventOwnerViewOpened = "owner_view_opened"
)

// Tenant — клиент. Одна сущность на хаб и суперадминку (spec_18 §2.2).
type Tenant struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
	// ScreenQuota — число активных лицензий клиента; ScreenQuotaUnknown, пока
	// хаб ни разу не достучался до лицензионного сервиса.
	ScreenQuota int    `json:"screenQuota"`
	Rev         int64  `json:"rev"`
	CreatedAt   string `json:"createdAt"`
}

// User — учётная запись входа в хаб.
//
// PasswordHash и TOTPSecret наружу не отдаются никогда: json-тег "-" стоит
// затем, чтобы случайная сериализация структуры целиком не вынесла секреты в
// ответ API.
type User struct {
	ID           string `json:"id"`
	TenantID     string `json:"tenantId"`
	Login        string `json:"login"`
	Role         string `json:"role"`
	Status       string `json:"status"`
	PasswordHash string `json:"-"`
	PwEpoch      int64  `json:"-"`
	MustChange   bool   `json:"mustChange"`
	Origin       string `json:"origin"`
	TOTPSecret   string `json:"-"`
	TOTPLastStep uint64 `json:"-"`
	// TOTPEnabled — производное от TOTPSecret: наружу уезжает факт, но не секрет.
	TOTPEnabled bool   `json:"totpEnabled"`
	Rev         int64  `json:"-"`
	CreatedAt   string `json:"createdAt"`
	LastLoginAt string `json:"lastLoginAt"`
}

// UserSession — сессия. TokenHash — хэш; сам токен есть только у браузера.
type UserSession struct {
	TokenHash string `json:"tokenHash"`
	UserID    string `json:"userId"`
	CreatedAt string `json:"createdAt"`
	LastSeen  string `json:"lastSeen"`
	ExpiresAt string `json:"expiresAt"`
	IP        string `json:"ip"`
	UserAgent string `json:"userAgent"`
	Kind      string `json:"kind"`
}

// HubEvent — запись журнала. Только добавляется (spec_18 §7.5).
type HubEvent struct {
	ID       int64  `json:"id"`
	At       string `json:"at"`
	TenantID string `json:"tenantId,omitempty"`
	UserID   string `json:"userId,omitempty"`
	Kind     string `json:"kind"`
	Target   string `json:"target,omitempty"`
	IP       string `json:"ip,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

// ValidRole сообщает, известна ли роль.
func ValidRole(r string) bool {
	return r == RoleAdmin || r == RoleOperator || r == RoleViewer
}

// RoleAtLeast — сравнение ролей по старшинству: admin > operator > viewer.
//
// Нужно для §9.3, правило 1: admin тенанта заводит только тех, кто НЕ выше его
// самого, иначе роль admin самовоспроизводится и владелец теряет контроль над
// тем, у кого есть доступ к секретам экранов.
func RoleAtLeast(have, want string) bool { return roleRank(have) >= roleRank(want) }

func roleRank(r string) int {
	switch r {
	case RoleAdmin:
		return 3
	case RoleOperator:
		return 2
	case RoleViewer:
		return 1
	}
	return 0
}
