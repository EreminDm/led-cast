package api

// Самообслуживание клиента (spec_18 §9.3): admin тенанта заводит операторов и
// наблюдателей в своём контуре, сбрасывает им пароли и отключает.
//
// Правила, без которых это становится путём эскалации, — все здесь и все
// проверяются на сервере:
//
//  1. не выше своей роли: второго admin завести нельзя;
//  2. только в своём тенанте: поля выбора клиента нет, он берётся из сессии;
//  3. тот же поток пароля: временный показывается один раз, must_change=1;
//  4. ни повысить, ни понизить себя — включая понижение;
//  5. учётки владельца admin клиента не трогает;
//  6. всё в журнал.

import (
	"crypto/rand"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"ledcasthub/internal/auth"
	"ledcasthub/internal/model"
	"ledcasthub/internal/store"
)

// tempAlphabet — Crockford без I, L, O, U: временный пароль диктуют по телефону
// и переписывают с бумажки.
const tempAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// newTempPassword чеканит временный пароль: 16 символов = 80 бит.
func newTempPassword() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	var sb strings.Builder
	for i, b := range buf {
		if i > 0 && i%4 == 0 {
			sb.WriteByte('-')
		}
		sb.WriteByte(tempAlphabet[int(b)%32])
	}
	return sb.String(), nil
}

// listUsers — GET /api/users: учётки своего клиента.
func (s *server) listUsers(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	users, err := sc.ListUsers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list users failed")
		return
	}
	writeJSON(w, http.StatusOK, users)
}

type createUserRequest struct {
	Login string `json:"login"`
	Role  string `json:"role"`
}

// createUser — POST /api/users: завести оператора или наблюдателя.
//
// Временный пароль возвращается ОДИН РАЗ и нигде не сохраняется: в базе только
// Argon2id-хэш. Закрыл окно — остался только сброс (§9.1).
func (s *server) createUser(w http.ResponseWriter, r *http.Request) {
	id, ok := identityFrom(r)
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "UNAUTHORIZED", "нужен вход", nil)
		return
	}
	var req createUserRequest
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid body", nil)
		return
	}
	req.Login = strings.TrimSpace(strings.ToLower(req.Login))
	if req.Login == "" {
		writeAPIError(w, http.StatusUnprocessableEntity, "BAD_LOGIN", "логин обязателен", nil)
		return
	}
	if !model.ValidRole(req.Role) {
		writeAPIError(w, http.StatusUnprocessableEntity, "BAD_ROLE",
			"роль: admin, operator или viewer", nil)
		return
	}
	// Правило 1: не выше своей роли. Иначе admin самовоспроизводится, и владелец
	// теряет контроль над тем, у кого есть доступ к секретам экранов.
	if !model.RoleAtLeast(id.User.Role, req.Role) || req.Role == model.RoleAdmin {
		writeAPIError(w, http.StatusForbidden, "ROLE_TOO_HIGH",
			"администратора клиента заводит только владелец", nil)
		return
	}

	pw, err := newTempPassword()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "temp password failed")
		return
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "hash failed")
		return
	}
	uid, err := store.NewUserID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "id failed")
		return
	}
	// Правило 2: тенант из СЕССИИ, а не из тела. Поля выбора клиента в форме нет.
	err = s.d.Store.CreateUser(model.User{
		ID: uid, TenantID: id.User.TenantID, Login: req.Login, Role: req.Role,
		Status: model.UserActive, PasswordHash: hash, PwEpoch: 1,
		MustChange: true, Origin: model.OriginTenant,
	})
	if errors.Is(err, store.ErrLoginTaken) {
		// Логин уникален глобально по хабу (§4.2), поэтому занят он может быть и
		// чужим клиентом. Сообщение одинаковое: чей именно — не наше дело.
		writeAPIError(w, http.StatusConflict, "LOGIN_TAKEN", "логин уже занят", nil)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "create user failed")
		return
	}
	s.tenantEvent(r, model.EventUserCreated, req.Login, "роль "+req.Role)
	writeJSON(w, http.StatusOK, map[string]any{
		"id":    uid,
		"login": req.Login,
		"role":  req.Role,
		// Показывается один раз. Клиент обязан передать его сотруднику сейчас.
		"tempPassword": pw,
	})
}

// targetUser находит учётку своего клиента и проверяет, что её вообще можно
// трогать. Второе значение false означает, что ответ уже написан.
func (s *server) targetUser(w http.ResponseWriter, r *http.Request) (auth.Identity, model.User, bool) {
	id, ok := identityFrom(r)
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "UNAUTHORIZED", "нужен вход", nil)
		return id, model.User{}, false
	}
	u, err := s.d.Store.GetUser(chi.URLParam(r, "id"))
	// Чужой клиент неотличим от несуществующего (§6.4).
	if err != nil || u.TenantID != id.User.TenantID {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "учётка не найдена", nil)
		return id, model.User{}, false
	}
	// Правило 4: себя не трогаем вовсе. Администратор, случайно разжаловавший
	// себя, запирает клиента до звонка владельцу.
	if u.ID == id.User.ID {
		writeAPIError(w, http.StatusForbidden, "SELF",
			"свою учётку менять нельзя — обратитесь к поставщику", nil)
		return id, model.User{}, false
	}
	// Правило 5: учётки, заведённые владельцем, и равные по роли — не наши.
	if u.Origin == model.OriginSuperadmin || u.Role == model.RoleAdmin {
		writeAPIError(w, http.StatusForbidden, "ROLE_TOO_HIGH",
			"эту учётку меняет только владелец", nil)
		return id, model.User{}, false
	}
	return id, u, true
}

// resetUserPassword — POST /api/users/{id}/reset: новый временный пароль.
func (s *server) resetUserPassword(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	pw, err := newTempPassword()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "temp password failed")
		return
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "hash failed")
		return
	}
	// ResetUserPassword двигает эпоху и гасит все сессии этого пользователя:
	// если доступ меняют из-за угона, угонщик не должен пережить операцию.
	if err := s.d.Store.ResetUserPassword(u.ID, hash); err != nil {
		writeError(w, http.StatusInternalServerError, "reset failed")
		return
	}
	s.tenantEvent(r, model.EventPasswordReset, u.Login, "сброс админом клиента")
	writeJSON(w, http.StatusOK, map[string]any{"login": u.Login, "tempPassword": pw})
}

type userStatusRequest struct {
	Status string `json:"status"`
}

// setUserStatus — POST /api/users/{id}/status: включить или отключить учётку.
func (s *server) setUserStatus(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	var req userStatusRequest
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid body", nil)
		return
	}
	if req.Status != model.UserActive && req.Status != model.UserDisabled {
		writeAPIError(w, http.StatusUnprocessableEntity, "BAD_STATUS",
			"статус: active или disabled", nil)
		return
	}
	if err := s.d.Store.SetUserStatus(u.ID, req.Status); err != nil {
		writeError(w, http.StatusInternalServerError, "set status failed")
		return
	}
	kind := model.EventUserDisabled
	if req.Status == model.UserActive {
		kind = model.EventUserEnabled
	}
	s.tenantEvent(r, kind, u.Login, "")
	w.WriteHeader(http.StatusNoContent)
}
