package api

// Синхронизация учёток и состояния клиентов с хабом (spec_18 §5.3).
//
// НАПРАВЛЕНИЕ: хаб опрашивает, сервис отвечает. Входящего пути в контур
// суперадминки не появляется — §4 spec_17 остаётся в силе целиком. Любая схема,
// где сервис сам стучится в хаб, открывала бы такой путь.
//
// Побочные следствия, ради которых выбрана именно эта форма:
//   - суперадминке не нужно знать адреса хабов (задел на несколько хабов);
//   - хаб деградирует в кэш: сервис лежит — люди входят по последнему
//     известному состоянию;
//   - роспись local в запросе закрывает слепое пятно владельца на учётки,
//     заведённые админом клиента прямо в хабе (§9.3).

import (
	"encoding/json"
	"net/http"
	"time"

	"ledcastlicensed/internal/model"
)

type accountsSyncRequest struct {
	HubID string `json:"hubId"`
	Since int64  `json:"since"`
	// Local — роспись учёток, заведённых в самом хабе. Суперадминка их не
	// чеканила, но обязана видеть.
	Local []localAccount `json:"local"`
	// Deleted — контуры, удаление которых хаб уже выполнил (§9.6).
	Deleted []string `json:"deleted"`
}

type localAccount struct {
	ID          string `json:"id"`
	TenantUID   string `json:"tenantUid"`
	Login       string `json:"login"`
	Role        string `json:"role"`
	Status      string `json:"status"`
	MustChange  bool   `json:"mustChange"`
	LastLoginAt string `json:"lastLoginAt"`
}

type accountsSyncResponse struct {
	Rev      int64        `json:"rev"`
	Tenants  []tenantDTO  `json:"tenants"`
	Accounts []accountDTO `json:"accounts"`
}

type tenantDTO struct {
	UID    string `json:"uid"`
	Name   string `json:"name"`
	Status string `json:"status"` // active | suspended | deleted
	// ScreenQuota — число активных лицензий клиента (§9.5).
	ScreenQuota int `json:"screenQuota"`
}

type accountDTO struct {
	ID        string `json:"id"`
	TenantUID string `json:"tenantUid"`
	Login     string `json:"login"`
	Role      string `json:"role"`
	Status    string `json:"status"`
	PwEpoch   int64  `json:"pwEpoch"`
	// TempHash применяется в хабе, только когда PwEpoch вырос (§5.2). Сам
	// временный пароль здесь не передаётся и нигде не хранится.
	TempHash string `json:"tempHash"`
	Rev      int64  `json:"rev"`
}

// accountsSync — POST /v1/accounts/sync под LICENSED_HUB_TOKEN.
func (s *server) accountsSync(w http.ResponseWriter, r *http.Request) {
	var req accountsSyncRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "BAD_REQUEST"})
		return
	}
	now := time.Now().UTC()

	states, err := s.Store.TenantStates()
	if err != nil {
		s.Log.Error("accounts sync: состояние клиентов", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "INTERNAL"})
		return
	}
	// Карта uid → client_id: она нужна и для росписи, и для ответа.
	byUID := make(map[string]int64, len(states))
	tenants := make([]tenantDTO, 0, len(states))
	for _, t := range states {
		byUID[t.UID] = t.ClientID
		tenants = append(tenants, tenantDTO{
			UID: t.UID, Name: t.Name, Status: t.Status, ScreenQuota: t.ScreenQuota,
		})
	}

	// Хаб подтвердил удаление контуров — фиксируем, чтобы владелец увидел
	// «выполнено», а не гадал (§9.6).
	for _, uid := range req.Deleted {
		if err := s.Store.ConfirmTenantDeleted(uid, now); err != nil {
			s.Log.Error("accounts sync: подтверждение удаления", "err", err, "tenant", uid)
			continue
		}
		_ = s.Store.AddEvent(model.Event{At: now.Format(time.RFC3339),
			Kind: model.EventTenantDeleted, Actor: req.HubID, Detail: uid})
	}

	// Роспись учёток, заведённых в хабе. Клиента определяем по uid: хаб не
	// знает внутренних id суперадминки и знать не должен.
	if req.HubID != "" {
		local := make([]model.HubLocalAccount, 0, len(req.Local))
		for _, a := range req.Local {
			cid, ok := byUID[a.TenantUID]
			if !ok {
				continue // клиент неизвестен — молча пропускаем, это не ошибка хаба
			}
			local = append(local, model.HubLocalAccount{
				HubID: req.HubID, ID: a.ID, ClientID: cid, Login: a.Login,
				Role: a.Role, Status: a.Status, MustChange: a.MustChange,
				LastLoginAt: a.LastLoginAt,
			})
		}
		if err := s.Store.SyncLocalAccounts(req.HubID, local, now); err != nil {
			s.Log.Error("accounts sync: роспись хаба", "err", err, "hub", req.HubID)
		}
	}

	// Дельта учёток. Отдаём всё, что изменилось после присланного rev.
	accs, err := s.Store.AccountsSince(req.Since)
	if err != nil {
		s.Log.Error("accounts sync: дельта учёток", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "INTERNAL"})
		return
	}
	uidOf := make(map[int64]string, len(states))
	for _, t := range states {
		uidOf[t.ClientID] = t.UID
	}
	out := make([]accountDTO, 0, len(accs))
	for _, a := range accs {
		uid := uidOf[a.ClientID]
		if uid == "" {
			continue
		}
		out = append(out, accountDTO{
			ID: a.ID, TenantUID: uid, Login: a.Login, Role: a.Role,
			Status: a.Status, PwEpoch: a.PwEpoch, TempHash: a.TempHash, Rev: a.Rev,
		})
	}

	rev, err := s.Store.CurrentRev()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "INTERNAL"})
		return
	}
	writeJSON(w, http.StatusOK, accountsSyncResponse{Rev: rev, Tenants: tenants, Accounts: out})
}
