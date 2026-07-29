package api

// Общая оснастка входа для тестов пакета (spec_18 §7).
//
// Админский API теперь под сессией, поэтому каждый тест обязан войти. Чтобы не
// переписывать полсотни вызовов, сессия сеется напрямую в базу с ИЗВЕСТНЫМ
// токеном, а do() прикладывает его куку и производный CSRF.
//
// Токен известен только тестам: в проде он 32 байта crypto/rand.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ledcasthub/internal/auth"
	"ledcasthub/internal/model"
	"ledcasthub/internal/store"
)

// testSessionTok — фиксированный токен сессии для тестов.
const testSessionTok = "test-session-token-not-random"

// testCSRF — производный от него CSRF (§7.1: HMAC от токена сессии).
func testCSRF() string { return auth.CSRFToken(testSessionTok) }

// seedUser заводит учётку с заданной ролью и открывает ей сессию с известным
// токеном. Возвращает саму учётку.
func seedUser(t *testing.T, st *store.Store, login, role string) model.User {
	t.Helper()
	return seedUserIn(t, st, st.DefaultTenantID(), login, role)
}

// seedUserIn — учётка в конкретном клиенте (для тестов изоляции).
func seedUserIn(t *testing.T, st *store.Store, tenant, login, role string) model.User {
	t.Helper()
	hash, err := auth.HashPassword("тест-пароль-12345")
	if err != nil {
		t.Fatal(err)
	}
	id, err := store.NewUserID()
	if err != nil {
		t.Fatal(err)
	}
	u := model.User{
		ID: id, TenantID: tenant, Login: login, Role: role,
		Status: model.UserActive, PasswordHash: hash, PwEpoch: 1,
		MustChange: false, Origin: model.OriginSuperadmin,
	}
	if err := st.CreateUser(u); err != nil {
		t.Fatal(err)
	}
	return u
}

// seedSession открывает сессию пользователю с фиксированным токеном.
func seedSession(t *testing.T, st *store.Store, u model.User, tok string) {
	t.Helper()
	now := time.Now()
	if err := st.CreateSession(model.UserSession{
		TokenHash: auth.HashToken(tok),
		UserID:    u.ID,
		CreatedAt: now.UTC().Format(time.RFC3339),
		LastSeen:  now.UTC().Format(time.RFC3339),
		ExpiresAt: now.Add(auth.SessionTTL).UTC().Format(time.RFC3339),
		Kind:      model.SessionUser,
	}); err != nil {
		t.Fatal(err)
	}
}

// seedAdminSession — учётка admin + сессия под testSessionTok.
//
// Роль admin по умолчанию: большинство тестов пакета проверяют не права, а
// поведение ручек, и им нужен доступ ко всему контуру клиента. Права
// проверяются отдельно, в tenancy_test.go.
func seedAdminSession(t *testing.T, st *store.Store) model.User {
	t.Helper()
	u := seedUser(t, st, "test-admin", model.RoleAdmin)
	seedSession(t, st, u, testSessionTok)
	return u
}

// testOperatorTok / testViewerTok — сессии пониженных ролей для проверки прав.
const (
	testOperatorTok = "test-session-operator"
	testViewerTok   = "test-session-viewer"
)

// seedRoles заводит operator и viewer с их сессиями — для тестов §8.
func seedRoles(t *testing.T, st *store.Store) {
	t.Helper()
	seedSession(t, st, seedUser(t, st, "test-operator", model.RoleOperator), testOperatorTok)
	seedSession(t, st, seedUser(t, st, "test-viewer", model.RoleViewer), testViewerTok)
}

// doSess — запрос от имени конкретной сессии (в отличие от do, который всегда
// ходит админом).
func doSess(t *testing.T, h http.Handler, method, path, sessTok, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if sessTok != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieDev, Value: sessTok})
		req.Header.Set("X-CSRF-Token", auth.CSRFToken(sessTok))
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

// withAuth дополняет Deps тем, что нужно для входа в тестах.
func withAuth(st *store.Store, d Deps) Deps {
	d.Store = st
	d.Auth = auth.New(st)
	// SecureCookie=false: тесты ходят по http, а имя __Host- без Secure браузер
	// обязан отбрасывать.
	d.SecureCookie = false
	return d
}

// seedOtherTenant заводит ВТОРОГО клиента — для проверок изоляции.
func seedOtherTenant(t *testing.T, st *store.Store) string {
	t.Helper()
	id, err := store.NewTenantID()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveTenant(model.Tenant{ID: id, Name: "Другой клиент"}); err != nil {
		t.Fatal(err)
	}
	return id
}
