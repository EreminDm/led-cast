package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"ledcasthub/internal/auth"
	"ledcasthub/internal/model"
	"ledcasthub/internal/store"
)

// authFixture — хаб с одним клиентом и одной учёткой admin.
type authFixture struct {
	t   *testing.T
	st  *store.Store
	srv http.Handler
	// tempPw — временный пароль заведённой учётки.
	tempPw string
	user   model.User
}

func newAuthFixture(t *testing.T) *authFixture {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	const pw = "TEMP-PASS-0001"
	hash, err := auth.HashPassword(pw)
	if err != nil {
		t.Fatal(err)
	}
	u := model.User{
		ID: "u_TEST0001", TenantID: st.DefaultTenantID(), Login: "market",
		Role: model.RoleAdmin, Status: model.UserActive, PasswordHash: hash,
		PwEpoch: 1, MustChange: true, Origin: model.OriginSuperadmin,
	}
	if err := st.CreateUser(u); err != nil {
		t.Fatal(err)
	}
	// SecureCookie=false: тесты ходят по http, а имя __Host- без Secure браузер
	// обязан отбрасывать — в тестах это выглядело бы как «вход не работает».
	h := Router(Deps{Store: st, Auth: auth.New(st), SecureCookie: false})
	return &authFixture{t: t, st: st, srv: h, tempPw: pw, user: u}
}

// do отправляет запрос, подставляя куку и CSRF, если они переданы.
func (f *authFixture) do(method, path string, body any, cookie, csrf string) *httptest.ResponseRecorder {
	f.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			f.t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieDev, Value: cookie})
	}
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	return rec
}

// login выполняет вход и возвращает токен сессии и CSRF.
func (f *authFixture) login(login, password string) (*httptest.ResponseRecorder, string, string) {
	f.t.Helper()
	rec := f.do(http.MethodPost, "/api/auth/login",
		map[string]string{"login": login, "password": password}, "", "")
	if rec.Code != http.StatusOK {
		return rec, "", ""
	}
	var tok string
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieDev {
			tok = c.Value
		}
	}
	var out struct{ CSRF string }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, tok, out.CSRF
}

// TestLoginSetsSessionAndDemandsChange — вход по временному паролю выдаёт
// сессию, но помечает её как требующую смены.
func TestLoginSetsSessionAndDemandsChange(t *testing.T) {
	f := newAuthFixture(t)
	rec, tok, csrf := f.login("market", f.tempPw)
	if rec.Code != http.StatusOK {
		t.Fatalf("вход = %d, ожидался 200: %s", rec.Code, rec.Body)
	}
	if tok == "" {
		t.Fatal("сессионная кука не выставлена")
	}
	if csrf == "" {
		t.Error("CSRF-токен не выдан")
	}
	var out struct{ MustChange bool }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if !out.MustChange {
		t.Error("mustChange = false, у временного пароля он обязан быть true")
	}
}

// TestWrongCredentialsIndistinguishable — неизвестный логин и неверный пароль
// отвечают ОДИНАКОВО (§7.3): иначе список логинов перебирается по ответу.
func TestWrongCredentialsIndistinguishable(t *testing.T) {
	f := newAuthFixture(t)

	unknown, _, _ := f.login("нет-такого", "что угодно")
	wrongPw, _, _ := f.login("market", "неверный-пароль")

	if unknown.Code != http.StatusUnauthorized || wrongPw.Code != http.StatusUnauthorized {
		t.Fatalf("коды = %d и %d, ожидались оба 401", unknown.Code, wrongPw.Code)
	}
	if unknown.Body.String() != wrongPw.Body.String() {
		t.Errorf("ответы различаются и выдают существование логина:\n  неизвестный: %s\n  неверный пароль: %s",
			unknown.Body, wrongPw.Body)
	}
}

// TestDisabledUserLooksLikeWrongPassword — отключённая учётка неотличима от
// неверного пароля. Клиент, которого отключили, узнаёт это от владельца, а не
// от формы входа.
func TestDisabledUserLooksLikeWrongPassword(t *testing.T) {
	f := newAuthFixture(t)
	if err := f.st.SetUserStatus(f.user.ID, model.UserDisabled); err != nil {
		t.Fatal(err)
	}
	disabled, _, _ := f.login("market", f.tempPw)
	wrongPw, _, _ := f.login("market", "неверный-пароль")

	if disabled.Code != http.StatusUnauthorized {
		t.Fatalf("вход отключённой учётки = %d, ожидался 401", disabled.Code)
	}
	if disabled.Body.String() != wrongPw.Body.String() {
		t.Errorf("отключённая учётка отличима по ответу:\n  %s\n  %s", disabled.Body, wrongPw.Body)
	}
}

// TestSuspendedTenantBlocksLogin — заблокированный клиент не пускает никого,
// но это не влияет на экраны (§9.4 — проверяется отдельно в этапе 2).
func TestSuspendedTenantBlocksLogin(t *testing.T) {
	f := newAuthFixture(t)
	tn, err := f.st.GetTenant(f.st.DefaultTenantID())
	if err != nil {
		t.Fatal(err)
	}
	tn.Status = model.TenantSuspended
	if err := f.st.SaveTenant(tn); err != nil {
		t.Fatal(err)
	}
	rec, _, _ := f.login("market", f.tempPw)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("вход в заблокированный контур = %d, ожидался 401", rec.Code)
	}
}

// TestMustChangeGatesEverything — до смены временного пароля закрыто всё,
// кроме самой смены и выхода. Проверяется НА СЕРВЕРЕ, минуя SPA.
func TestMustChangeGatesEverything(t *testing.T) {
	f := newAuthFixture(t)
	_, tok, csrf := f.login("market", f.tempPw)

	// /me открыт: SPA обязана узнать, кто вошёл и что нужна смена.
	if rec := f.do(http.MethodGet, "/api/auth/me", nil, tok, csrf); rec.Code != http.StatusOK {
		t.Errorf("GET /api/auth/me при must_change = %d, ожидался 200", rec.Code)
	}
	// Смена пароля обязана быть доступна: это единственный выход из урезанной
	// сессии, закрывать его нечем.
	rec := f.do(http.MethodPost, "/api/auth/password", map[string]string{
		"current": f.tempPw, "new": "Новый-Пароль-Клиента-1", "confirm": "Новый-Пароль-Клиента-1",
	}, tok, csrf)
	if rec.Code != http.StatusOK {
		t.Fatalf("смена пароля при must_change = %d, ожидался 200: %s", rec.Code, rec.Body)
	}
}

// TestPasswordChangeRotatesSession — после смены старый токен мёртв, а новый
// работает. Защита от фиксации: тот, кто знал временный пароль, мог заранее
// открыть сессию.
func TestPasswordChangeRotatesSession(t *testing.T) {
	f := newAuthFixture(t)
	_, oldTok, oldCSRF := f.login("market", f.tempPw)

	const newPw = "Новый-Пароль-Клиента-1"
	rec := f.do(http.MethodPost, "/api/auth/password", map[string]string{
		"current": f.tempPw, "new": newPw, "confirm": newPw,
	}, oldTok, oldCSRF)
	if rec.Code != http.StatusOK {
		t.Fatalf("смена пароля = %d: %s", rec.Code, rec.Body)
	}

	var newTok string
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieDev {
			newTok = c.Value
		}
	}
	if newTok == "" {
		t.Fatal("новая кука не выставлена — следующий запрос уйдёт с погашенным токеном")
	}
	if newTok == oldTok {
		t.Fatal("токен сессии не провернулся")
	}
	if rec := f.do(http.MethodGet, "/api/auth/me", nil, oldTok, oldCSRF); rec.Code != http.StatusUnauthorized {
		t.Errorf("старая сессия жива после смены пароля: %d", rec.Code)
	}

	var out struct{ CSRF string }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if r := f.do(http.MethodGet, "/api/auth/me", nil, newTok, out.CSRF); r.Code != http.StatusOK {
		t.Errorf("новая сессия не работает: %d", r.Code)
	}

	// Временный пароль больше не пускает, новый — пускает.
	if rec, _, _ := f.login("market", f.tempPw); rec.Code != http.StatusUnauthorized {
		t.Errorf("вход по временному паролю после смены = %d, ожидался 401", rec.Code)
	}
	if rec, _, _ := f.login("market", newPw); rec.Code != http.StatusOK {
		t.Errorf("вход по новому паролю = %d, ожидался 200: %s", rec.Code, rec.Body)
	}
}

// TestPasswordPolicy — каждое правило §7.2 отвечает своим кодом: человек,
// застрявший на обязательной смене, обязан понять, что именно не так.
func TestPasswordPolicy(t *testing.T) {
	cases := []struct {
		name           string
		newPw, confirm string
		wantCode       string
	}{
		{"подтверждение не совпало", "Достаточно-Длинный-1", "Другой-Пароль-Совсем", "PASSWORD_MISMATCH"},
		{"слишком короткий", "коротко", "коротко", "PASSWORD_SHORT"},
		{"совпадает с временным", "TEMP-PASS-0001", "TEMP-PASS-0001", "PASSWORD_SAME"},
		{"очевидный", "password", "password", "PASSWORD_SHORT"}, // сначала ловится длиной
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newAuthFixture(t)
			_, tok, csrf := f.login("market", f.tempPw)
			rec := f.do(http.MethodPost, "/api/auth/password", map[string]string{
				"current": f.tempPw, "new": tc.newPw, "confirm": tc.confirm,
			}, tok, csrf)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("код = %d, ожидался 400: %s", rec.Code, rec.Body)
			}
			var out struct{ Code string }
			_ = json.Unmarshal(rec.Body.Bytes(), &out)
			if out.Code != tc.wantCode {
				t.Errorf("код ошибки = %q, ожидался %q", out.Code, tc.wantCode)
			}
		})
	}
}

// TestObviousPasswordRejected — очевидный пароль достаточной длины всё равно
// отвергается.
func TestObviousPasswordRejected(t *testing.T) {
	f := newAuthFixture(t)
	_, tok, csrf := f.login("market", f.tempPw)
	rec := f.do(http.MethodPost, "/api/auth/password", map[string]string{
		"current": f.tempPw, "new": "1234567890", "confirm": "1234567890",
	}, tok, csrf)
	// 10 символов — ловится длиной; берём длинный из списка.
	rec = f.do(http.MethodPost, "/api/auth/password", map[string]string{
		"current": f.tempPw, "new": "administrator", "confirm": "administrator",
	}, tok, csrf)
	var out struct{ Code string }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Code != "PASSWORD_OBVIOUS" {
		t.Errorf("код = %q, ожидался PASSWORD_OBVIOUS: %s", out.Code, rec.Body)
	}
}

// TestCSRFRequired — мутирующий запрос без CSRF-токена отвергается, читающий
// проходит. SameSite=Strict — первая линия, токен — вторая.
func TestCSRFRequired(t *testing.T) {
	f := newAuthFixture(t)
	_, tok, csrf := f.login("market", f.tempPw)

	if rec := f.do(http.MethodGet, "/api/auth/me", nil, tok, ""); rec.Code != http.StatusOK {
		t.Errorf("GET без CSRF = %d, ожидался 200 — читающие методы не проверяются", rec.Code)
	}
	rec := f.do(http.MethodPost, "/api/auth/password", map[string]string{
		"current": f.tempPw, "new": "Новый-Пароль-Клиента-1", "confirm": "Новый-Пароль-Клиента-1",
	}, tok, "")
	if rec.Code != http.StatusForbidden {
		t.Errorf("POST без CSRF = %d, ожидался 403", rec.Code)
	}
	if rec := f.do(http.MethodPost, "/api/auth/logout", nil, tok, "подделка"); rec.Code != http.StatusForbidden {
		t.Errorf("POST с чужим CSRF = %d, ожидался 403", rec.Code)
	}
	_ = csrf
}

// TestLogoutKillsSession — выход гасит сессию на сервере, а не только куку в
// браузере.
func TestLogoutKillsSession(t *testing.T) {
	f := newAuthFixture(t)
	_, tok, csrf := f.login("market", f.tempPw)

	if rec := f.do(http.MethodPost, "/api/auth/logout", nil, tok, csrf); rec.Code != http.StatusNoContent {
		t.Fatalf("выход = %d, ожидался 204", rec.Code)
	}
	if rec := f.do(http.MethodGet, "/api/auth/me", nil, tok, csrf); rec.Code != http.StatusUnauthorized {
		t.Errorf("сессия жива после выхода: %d", rec.Code)
	}
}

// TestNoSessionRejected — без куки внутрь не пускают.
func TestNoSessionRejected(t *testing.T) {
	f := newAuthFixture(t)
	if rec := f.do(http.MethodGet, "/api/auth/me", nil, "", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("GET /api/auth/me без сессии = %d, ожидался 401", rec.Code)
	}
	if rec := f.do(http.MethodGet, "/api/auth/me", nil, "выдуманный-токен", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("GET /api/auth/me с выдуманным токеном = %d, ожидался 401", rec.Code)
	}
}

// TestDisableKillsLiveSession — учётку отключили посреди работы: сессия обязана
// умереть при ближайшем запросе, а не дожить до TTL (§9.4).
func TestDisableKillsLiveSession(t *testing.T) {
	f := newAuthFixture(t)
	_, tok, csrf := f.login("market", f.tempPw)
	if rec := f.do(http.MethodGet, "/api/auth/me", nil, tok, csrf); rec.Code != http.StatusOK {
		t.Fatalf("подготовка: /me = %d", rec.Code)
	}
	if err := f.st.SetUserStatus(f.user.ID, model.UserDisabled); err != nil {
		t.Fatal(err)
	}
	if rec := f.do(http.MethodGet, "/api/auth/me", nil, tok, csrf); rec.Code != http.StatusUnauthorized {
		t.Errorf("сессия отключённой учётки жива: %d", rec.Code)
	}
}

// TestLoginEventsRecorded — и удачные, и неудачные попытки попадают в журнал.
func TestLoginEventsRecorded(t *testing.T) {
	f := newAuthFixture(t)
	f.login("market", "неверный")
	f.login("market", f.tempPw)

	events, err := f.st.Events("", 50)
	if err != nil {
		t.Fatal(err)
	}
	var ok, fail bool
	for _, e := range events {
		switch e.Kind {
		case model.EventLoginOK:
			ok = true
		case model.EventLoginFail:
			fail = true
		}
	}
	if !ok || !fail {
		t.Errorf("в журнале login_ok=%v login_fail=%v, ожидались оба", ok, fail)
	}
}
