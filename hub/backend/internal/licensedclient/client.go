// Package licensedclient — HTTP-клиент хаба к лицензионному сервису
// (spec_17 §11.2).
//
// Хаб НЕ импортирует код сервиса и не знает про его базу: общается только по
// машинному пути /v1, предъявляя общий секрет. Пустой BaseURL = лицензирование
// выключено, и тогда весь парк работает как раньше — это важно для дев-среды и
// для парка, развёрнутого до spec_17.
//
// Про UI суперадминки хаб не знает вовсе: через него туда пути нет (§9.3).
package licensedclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Вердикты лицензионного сервиса. Зеркалят conflict.Verdict* — дублируются
// намеренно: хаб не тянет зависимость на модуль сервиса.
const (
	VerdictOK            = "ok"
	VerdictConflict      = "conflict"
	VerdictRevoked       = "revoked"
	VerdictSuspended     = "suspended"
	VerdictExpired       = "expired"
	VerdictUnknownKey    = "unknown_key"
	VerdictBoundMismatch = "bound_mismatch"
)

// Heartbeat — то, что плеер прислал хабу, плюс проставленное хабом.
type Heartbeat struct {
	LicenseKey   string `json:"licenseKey"`
	PlayerID     string `json:"playerId"`
	InstanceID   string `json:"instanceId"`
	Nonce        string `json:"nonce"`
	AgentVersion string `json:"agentVersion"`
	PlayerNow    string `json:"playerNow"`
	HubID        string `json:"hubId"`
	IP           string `json:"ip"`
}

// Response — ответ сервиса. Аренда приходит СЫРЫМИ байтами и такой же уезжает
// плееру: подпись считается по конкретному представлению, и пересборка JSON
// где-нибудь по пути её сломает (spec_17 §7.3).
type Response struct {
	Verdict     string          `json:"verdict"`
	Lease       json.RawMessage `json:"lease,omitempty"`
	LeaseSig    string          `json:"leaseSig,omitempty"`
	RenewAfter  string          `json:"renewAfter,omitempty"`
	Enforcement string          `json:"enforcement,omitempty"`
	Reason      string          `json:"reason,omitempty"`
	Message     string          `json:"message,omitempty"`
}

// Client — тонкий клиент к лицензионному сервису.
type Client struct {
	BaseURL string // напр. http://licensed:9091; пусто = лицензирование выключено
	Token   string // общий секрет hub → сервис (LICENSED_HUB_TOKEN)
	HubID   string // чей это хаб — задел под несколько хабов
	HTTP    *http.Client
}

// New создаёт клиент; baseURL пуст → Enabled()=false.
func New(baseURL, token, hubID string) *Client {
	return &Client{
		BaseURL: baseURL, Token: token, HubID: hubID,
		// Таймаут короткий: плеер ждёт ответа, а лицензионный сервис стоит в
		// той же compose-сети. Если он задумался — лучше быстро вернуть ошибку
		// и оставить прежний вердикт, чем держать плеер.
		HTTP: &http.Client{Timeout: 8 * time.Second},
	}
}

// Enabled сообщает, сконфигурировано ли лицензирование.
func (c *Client) Enabled() bool { return c != nil && c.BaseURL != "" }

// Heartbeat ретранслирует хартбит плеера и возвращает вердикт с арендой.
func (c *Client) Heartbeat(ctx context.Context, hb Heartbeat) (Response, error) {
	if !c.Enabled() {
		return Response{}, fmt.Errorf("licensed: сервис не сконфигурирован (LICENSED_URL)")
	}
	hb.HubID = c.HubID
	body, err := json.Marshal(hb)
	if err != nil {
		return Response{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/heartbeat",
		bytes.NewReader(body))
	if err != nil {
		return Response{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Response{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Response{}, fmt.Errorf("licensed: сервис вернул статус %d", resp.StatusCode)
	}
	var out Response
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return Response{}, err
	}
	return out, nil
}

// Blocking сообщает, запрещает ли вердикт применять новые планы.
//
// Пустой вердикт — «неизвестно», и это НЕ блокировка: так выглядит экран, с
// которого ещё не приходило ни одного хартбита, и парк, поднятый до
// лицензирования. Считать неизвестность блокировкой значило бы погасить
// обновления всем сразу при первом же включении фичи.
func Blocking(verdict string) bool {
	switch verdict {
	case VerdictConflict, VerdictRevoked, VerdictSuspended, VerdictExpired,
		VerdictUnknownKey, VerdictBoundMismatch:
		return true
	default:
		return false
	}
}

// HumanReason — короткое объяснение для админки хаба и логов.
func HumanReason(verdict string) string {
	switch verdict {
	case VerdictConflict:
		return "в сети есть второй экран с этой лицензией"
	case VerdictRevoked:
		return "лицензия отозвана"
	case VerdictSuspended:
		return "лицензия приостановлена"
	case VerdictExpired:
		return "срок лицензии истёк"
	case VerdictUnknownKey:
		return "ключ не зарегистрирован"
	case VerdictBoundMismatch:
		return "лицензия принадлежит другому экрану"
	case VerdictOK:
		return "действует"
	default:
		return "нет данных"
	}
}

// --- Синхронизация учёток и состояния клиентов (spec_18 §5.3) ---

// LocalAccount — учётка, заведённая админом клиента в самом хабе (§9.3).
// Уезжает в суперадминку росписью: владелец обязан видеть всех, у кого есть
// доступ к контуру, включая тех, кого он не заводил.
type LocalAccount struct {
	ID          string `json:"id"`
	TenantUID   string `json:"tenantUid"`
	Login       string `json:"login"`
	Role        string `json:"role"`
	Status      string `json:"status"`
	MustChange  bool   `json:"mustChange"`
	LastLoginAt string `json:"lastLoginAt"`
}

// SyncRequest — что хаб приносит с собой.
type SyncRequest struct {
	HubID string `json:"hubId"`
	// Since — последняя применённая ревизия. Счётчик, а не время: часы могут
	// прыгнуть назад, и тогда изменения потерялись бы навсегда.
	Since   int64          `json:"since"`
	Local   []LocalAccount `json:"local"`
	Deleted []string       `json:"deleted"` // контуры, удаление которых уже выполнено (§9.6)
}

// TenantState — состояние клиента с точки зрения суперадминки.
type TenantState struct {
	UID    string `json:"uid"`
	Name   string `json:"name"`
	Status string `json:"status"` // active | suspended | deleted
	// ScreenQuota — число активных лицензий клиента (§9.5).
	ScreenQuota int `json:"screenQuota"`
}

// AccountState — учётка из суперадминки.
type AccountState struct {
	ID        string `json:"id"`
	TenantUID string `json:"tenantUid"`
	Login     string `json:"login"`
	Role      string `json:"role"`
	Status    string `json:"status"`
	PwEpoch   int64  `json:"pwEpoch"`
	// TempHash применяется, ТОЛЬКО когда PwEpoch вырос (§5.2). Иначе временный
	// пароль переприменялся бы и молча возвращал старый секрет в строй.
	TempHash string `json:"tempHash"`
	Rev      int64  `json:"rev"`
}

// SyncResponse — что суперадминка отдала в ответ.
type SyncResponse struct {
	Rev      int64          `json:"rev"`
	Tenants  []TenantState  `json:"tenants"`
	Accounts []AccountState `json:"accounts"`
}

// SyncAccounts обменивается состоянием с суперадминкой.
func (c *Client) SyncAccounts(ctx context.Context, req SyncRequest) (SyncResponse, error) {
	if !c.Enabled() {
		return SyncResponse{}, fmt.Errorf("licensed: сервис не сконфигурирован (LICENSED_URL)")
	}
	req.HubID = c.HubID
	body, err := json.Marshal(req)
	if err != nil {
		return SyncResponse{}, err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/accounts/sync",
		bytes.NewReader(body))
	if err != nil {
		return SyncResponse{}, err
	}
	r.Header.Set("Content-Type", "application/json")
	if c.Token != "" {
		r.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(r)
	if err != nil {
		return SyncResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return SyncResponse{}, fmt.Errorf("licensed: синхронизация вернула статус %d", resp.StatusCode)
	}
	var out SyncResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return SyncResponse{}, err
	}
	return out, nil
}

// RedeemOwnerView гасит билет на просмотр контура и возвращает клиента
// (spec_18 §10). Направление то же: хаб спрашивает, сервис отвечает.
func (c *Client) RedeemOwnerView(ctx context.Context, token string) (string, error) {
	if !c.Enabled() {
		return "", fmt.Errorf("licensed: сервис не сконфигурирован (LICENSED_URL)")
	}
	body, err := json.Marshal(map[string]string{"token": token})
	if err != nil {
		return "", err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.BaseURL+"/v1/owner-view/redeem", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	r.Header.Set("Content-Type", "application/json")
	if c.Token != "" {
		r.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(r)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("licensed: билет отклонён (статус %d)", resp.StatusCode)
	}
	var out struct {
		TenantUID string `json:"tenantUid"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	return out.TenantUID, nil
}
