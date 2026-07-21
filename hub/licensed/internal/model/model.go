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
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Contact   string `json:"contact"`
	Note      string `json:"note"`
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
