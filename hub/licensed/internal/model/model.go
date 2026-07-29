// Package model — типы предметной области лицензионного сервиса (spec_17).
package model

// Статусы лицензии — решение владельца, меняются руками из суперадминки.
const (
	StatusActive    = "active"
	StatusSuspended = "suspended"
	StatusRevoked   = "revoked"
)

// Состояния лицензии — наблюдение детектора конфликтов (§6), меняются сами.
//
// Держать их отдельно от статуса обязательно: отозванная лицензия не
// «конфликтует», а конфликтующая не «отозвана». Слив их в одно поле мы бы
// потеряли различие между «я так решил» и «так вышло».
const (
	StateOK       = "ok"
	StateSuspect  = "suspect"  // появился второй инстанс, но конфликт не доказан
	StateConflict = "conflict" // доказан: оба отозвались после появления второго
)

// Режимы принуждения (§8).
const (
	EnforceFreeze   = "freeze"
	EnforceBlackout = "blackout"
)

// Виды событий журнала (§11.1).
const (
	EventIssued            = "issued"
	EventClientCreated     = "client_created"
	EventBound             = "bound"          // ключ замкнулся на player_id
	EventRebound           = "rebound"        // перепривязка руками
	EventBoundMismatch     = "bound_mismatch" // предъявлен чужим экраном
	EventActivated         = "activated"      // первая выданная аренда
	EventConflictOpen      = "conflict_open"
	EventConflictCleared   = "conflict_cleared"
	EventConflictResolved  = "conflict_resolved_manually"
	EventRevoked           = "revoked"
	EventSuspended         = "suspended"
	EventResumed           = "resumed"
	EventExtended          = "extended"
	EventEnforcementChange = "enforcement_changed"
	EventLoginOK           = "login_ok"
	EventLoginFail         = "login_fail"
	EventRecoveryCodeUsed  = "recovery_code_used"
	EventBreakGlass        = "break_glass"
)

// Client — кому продано (§9.1). Не удаляется: за клиентом висит история.
type Client struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Contact string `json:"contact"`
	Note    string `json:"note"`
	// TenantUID — идентификатор контура в хабе (t_…, spec_18 §4.1). Пусто
	// только до первого открытия базы новым бинарём: EnsureTenantUIDs
	// проставляет его всем существующим клиентам.
	TenantUID string `json:"tenantUid"`
	CreatedAt string `json:"createdAt"`
	Archived  bool   `json:"archived"`
}

// License — лицензия на один экран.
type License struct {
	Key         string `json:"key"`
	ClientID    int64  `json:"clientId"`
	Status      string `json:"status"`
	State       string `json:"state"`
	Enforcement string `json:"enforcement"`
	Label       string `json:"label"`
	IssuedAt    string `json:"issuedAt"`
	// ExpiresAt пусто = бессрочная. Оба типа поддержаны намеренно: решение
	// «подписка или навсегда» принимается в момент выпуска ключа, а не в
	// момент проектирования схемы.
	ExpiresAt string `json:"expiresAt,omitempty"`
	// BoundPlayer пусто = ключ ещё не активирован, ждёт TOFU (§2.1).
	BoundPlayer      string `json:"boundPlayer,omitempty"`
	BoundAt          string `json:"boundAt,omitempty"`
	SuspectSince     string `json:"suspectSince,omitempty"`
	SuspectIncumbent string `json:"suspectIncumbent,omitempty"`
	Note             string `json:"note"`
}

// Instance — процесс плеера, предъявлявший ключ.
type Instance struct {
	LicenseKey   string `json:"licenseKey"`
	InstanceID   string `json:"instanceId"`
	PlayerID     string `json:"playerId"`
	HubID        string `json:"hubId"`
	AgentVersion string `json:"agentVersion"`
	LastIP       string `json:"lastIp"`
	FirstSeen    string `json:"firstSeen"`
	LastSeen     string `json:"lastSeen"`
}

// Credentials — учётные данные владельца суперадминки (§9.2).
// Живут в базе, а не в env: иначе break-glass не смог бы сменить пароль
// (см. миграцию 0002_auth.sql).
type Credentials struct {
	PasswordHash string // PHC-строка Argon2id
	TOTPSecret   string // base32
	LastTOTPStep uint64 // против переигрывания подсмотренного кода
	UpdatedAt    string
}

// Session — сессия суперадминки. TokenHash — хэш, сам токен только у браузера.
type Session struct {
	TokenHash string
	CreatedAt string
	LastSeen  string
	ExpiresAt string
	IP        string
}

// Event — запись журнала. Только добавляется.
type Event struct {
	ID         int64  `json:"id"`
	At         string `json:"at"`
	LicenseKey string `json:"licenseKey,omitempty"`
	Kind       string `json:"kind"`
	InstanceID string `json:"instanceId,omitempty"`
	Actor      string `json:"actor,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

// --- Доступ клиентов в хаб (spec_18) ---

// Роли клиента в хабе (spec_18 §4.3). Дублируются здесь намеренно: суперадминка
// и хаб — разные Go-модули, зависимости между ними нет.
const (
	RoleAdmin    = "admin"
	RoleOperator = "operator"
	RoleViewer   = "viewer"
)

// Статусы учётной записи.
const (
	AccountActive   = "active"
	AccountDisabled = "disabled"
)

// Виды событий доступа (spec_18 §11.4).
const (
	EventHubUserCreated     = "hub_user_created"
	EventHubUserReset       = "hub_user_reset"
	EventHubUserDisabled    = "hub_user_disabled"
	EventHubUserRoleChanged = "hub_user_role_changed"
	EventTenantDeleteAsked  = "tenant_delete_requested"
	EventTenantDeleted      = "tenant_deleted"
	EventOwnerViewOpened    = "owner_view_opened"
)

// HubAccount — учётная запись входа клиента в хаб.
//
// Здесь только ЖИЗНЕННЫЙ ЦИКЛ. Постоянного пароля суперадминка не знает: его
// задаёт клиент в хабе, и хэш живёт там (spec_18 §5.2). TempHash — хэш
// временного пароля, который применится в хабе при росте PwEpoch.
type HubAccount struct {
	ID        string `json:"id"`
	ClientID  int64  `json:"clientId"`
	Login     string `json:"login"`
	Role      string `json:"role"`
	Status    string `json:"status"`
	PwEpoch   int64  `json:"pwEpoch"`
	TempHash  string `json:"tempHash"`
	Note      string `json:"note"`
	CreatedAt string `json:"createdAt"`
	Rev       int64  `json:"rev"`
}

// HubLocalAccount — учётка, заведённая админом клиента в самом хабе (§9.3).
// Суперадминка её не чеканила, но обязана видеть: иначе у владельца слепое
// пятно на часть людей с доступом к контуру.
type HubLocalAccount struct {
	HubID       string `json:"hubId"`
	ID          string `json:"id"`
	ClientID    int64  `json:"clientId"`
	Login       string `json:"login"`
	Role        string `json:"role"`
	Status      string `json:"status"`
	MustChange  bool   `json:"mustChange"`
	LastLoginAt string `json:"lastLoginAt"`
	SeenAt      string `json:"seenAt"`
}

// ValidRole сообщает, известна ли роль.
func ValidRole(r string) bool {
	return r == RoleAdmin || r == RoleOperator || r == RoleViewer
}
