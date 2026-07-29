package api

// Самообслуживание клиента (spec_18 §9.3).
//
// Каждый тест здесь закрывает одно из правил, без которых заведение учёток
// админом клиента становится путём эскалации.

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"ledcasthub/internal/model"
	"ledcasthub/internal/store"
)

func newUsersServer(t *testing.T) (http.Handler, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	seedAdminSession(t, st)
	seedRoles(t, st)
	return Router(withAuth(st, Deps{})), st
}

// TestCreateUserShowsPasswordOnce — учётка заводится, временный пароль приходит
// в ответе и требует смены при первом входе.
func TestCreateUserShowsPasswordOnce(t *testing.T) {
	h, st := newUsersServer(t)

	w := doSess(t, h, "POST", "/api/users", testSessionTok, `{"login":"новый-оператор","role":"operator"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("создание = %d: %s", w.Code, w.Body)
	}
	var out struct {
		ID, Login, Role, TempPassword string
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.TempPassword == "" {
		t.Fatal("временный пароль не выдан")
	}
	u, err := st.GetUser(out.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !u.MustChange {
		t.Error("must_change=false — первый вход не потребует смены пароля")
	}
	if u.Origin != model.OriginTenant {
		t.Errorf("origin = %q, ожидался tenant — владелец не отличит её от своих", u.Origin)
	}
	// В базе только хэш: пароль нигде не сохранён.
	if u.PasswordHash == out.TempPassword {
		t.Error("пароль лежит в базе открытым текстом")
	}
	// И он действительно работает.
	if rec := doSess(t, h, "POST", "/api/auth/login", "",
		`{"login":"новый-оператор","password":"`+out.TempPassword+`"}`); rec.Code != http.StatusOK {
		t.Errorf("вход по выданному паролю = %d: %s", rec.Code, rec.Body)
	}
}

// TestCannotCreateAdmin — правило 1: admin клиента не заводит второго admin.
//
// Иначе роль самовоспроизводится, и владелец теряет контроль над тем, у кого
// есть доступ к секретам экранов.
func TestCannotCreateAdmin(t *testing.T) {
	h, _ := newUsersServer(t)
	w := doSess(t, h, "POST", "/api/users", testSessionTok, `{"login":"второй-админ","role":"admin"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("создание admin = %d, ожидался 403: %s", w.Code, w.Body)
	}
}

// TestOperatorCannotManageUsers — операторам и наблюдателям раздел недоступен.
func TestOperatorCannotManageUsers(t *testing.T) {
	h, _ := newUsersServer(t)
	for _, tok := range []string{testOperatorTok, testViewerTok} {
		if w := doSess(t, h, "GET", "/api/users", tok, ""); w.Code != http.StatusForbidden {
			t.Errorf("GET /api/users = %d, ожидался 403", w.Code)
		}
		if w := doSess(t, h, "POST", "/api/users", tok, `{"login":"x","role":"viewer"}`); w.Code != http.StatusForbidden {
			t.Errorf("POST /api/users = %d, ожидался 403", w.Code)
		}
	}
}

// TestCannotTouchSelf — правило 4: свою учётку не трогают вовсе.
//
// Включая понижение: администратор, случайно разжаловавший себя в наблюдатели,
// запирает клиента до звонка владельцу.
func TestCannotTouchSelf(t *testing.T) {
	h, st := newUsersServer(t)
	me, err := st.UserByLogin("test-admin")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ path, body string }{
		{"/api/users/" + me.ID + "/reset", ""},
		{"/api/users/" + me.ID + "/status", `{"status":"disabled"}`},
	} {
		if w := doSess(t, h, "POST", c.path, testSessionTok, c.body); w.Code != http.StatusForbidden {
			t.Errorf("POST %s над собой = %d, ожидался 403: %s", c.path, w.Code, w.Body)
		}
	}
}

// TestCannotTouchOwnerCreated — правило 5: учётки, заведённые владельцем, admin
// клиента не трогает.
func TestCannotTouchOwnerCreated(t *testing.T) {
	h, st := newUsersServer(t)
	// seedRoles заводит операторов с origin=superadmin — как будто их выпустил
	// владелец.
	op, err := st.UserByLogin("test-operator")
	if err != nil {
		t.Fatal(err)
	}
	if op.Origin != model.OriginSuperadmin {
		t.Fatalf("подготовка: origin = %q", op.Origin)
	}
	w := doSess(t, h, "POST", "/api/users/"+op.ID+"/reset", testSessionTok, "")
	if w.Code != http.StatusForbidden {
		t.Errorf("сброс владельческой учётки = %d, ожидался 403: %s", w.Code, w.Body)
	}
}

// TestResetKillsSessions — сброс пароля выбрасывает пользователя отовсюду.
func TestResetKillsSessions(t *testing.T) {
	h, st := newUsersServer(t)

	// Заводим оператора от имени клиента и открываем ему сессию.
	w := doSess(t, h, "POST", "/api/users", testSessionTok, `{"login":"ops2","role":"operator"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("создание = %d: %s", w.Code, w.Body)
	}
	var out struct{ ID string }
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	u, err := st.GetUser(out.ID)
	if err != nil {
		t.Fatal(err)
	}
	const tok = "sess-ops2"
	seedSession(t, st, u, tok)
	if rec := doSess(t, h, "GET", "/api/auth/me", tok, ""); rec.Code != http.StatusOK {
		t.Fatalf("подготовка: сессия не работает: %d", rec.Code)
	}

	if rec := doSess(t, h, "POST", "/api/users/"+u.ID+"/reset", testSessionTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("сброс = %d: %s", rec.Code, rec.Body)
	}
	if rec := doSess(t, h, "GET", "/api/auth/me", tok, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("сессия пережила сброс пароля: %d — угонщик остался бы внутри", rec.Code)
	}
}

// TestDisableBlocksLogin — отключённая учётка не пускает.
func TestDisableBlocksLogin(t *testing.T) {
	h, st := newUsersServer(t)
	w := doSess(t, h, "POST", "/api/users", testSessionTok, `{"login":"ops3","role":"operator"}`)
	var out struct{ ID, TempPassword string }
	_ = json.Unmarshal(w.Body.Bytes(), &out)

	if rec := doSess(t, h, "POST", "/api/users/"+out.ID+"/status", testSessionTok,
		`{"status":"disabled"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("отключение = %d: %s", rec.Code, rec.Body)
	}
	if rec := doSess(t, h, "POST", "/api/auth/login", "",
		`{"login":"ops3","password":"`+out.TempPassword+`"}`); rec.Code != http.StatusUnauthorized {
		t.Errorf("вход отключённой учётки = %d, ожидался 401", rec.Code)
	}
	u, err := st.GetUser(out.ID)
	if err != nil {
		t.Fatal(err)
	}
	if u.Status != model.UserDisabled {
		t.Errorf("статус = %q", u.Status)
	}
}

// TestForeignUserIs404 — учётка чужого клиента неотличима от несуществующей.
func TestForeignUserIs404(t *testing.T) {
	f := newTwoTenants(t)
	ub, err := f.st.UserByLogin("admin-b")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ path, body string }{
		{"/api/users/" + ub.ID + "/reset", ""},
		{"/api/users/" + ub.ID + "/status", `{"status":"disabled"}`},
	} {
		if w := doSess(t, f.h, "POST", c.path, f.tokA, c.body); w.Code != http.StatusNotFound {
			t.Errorf("POST %s к учётке чужого клиента = %d, ожидался 404: %s", c.path, w.Code, w.Body)
		}
	}
	// И список клиента A её не содержит.
	w := doSess(t, f.h, "GET", "/api/users", f.tokA, "")
	if w.Code != http.StatusOK {
		t.Fatalf("список учёток = %d", w.Code)
	}
	if body := w.Body.String(); strings.Contains(body, "admin-b") {
		t.Errorf("список учёток клиента A содержит чужую: %s", body)
	}
}

// TestLoginTakenGlobally — логин уникален по всему хабу, но чей он — не сообщаем.
func TestLoginTakenGlobally(t *testing.T) {
	f := newTwoTenants(t)
	w := doSess(t, f.h, "POST", "/api/users", f.tokA, `{"login":"admin-b","role":"operator"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("занятый логин = %d, ожидался 409: %s", w.Code, w.Body)
	}
	if body := w.Body.String(); strings.Contains(body, "Другой клиент") || strings.Contains(body, f.tenantB) {
		t.Errorf("ответ выдаёт, какому клиенту принадлежит логин: %s", body)
	}
}
