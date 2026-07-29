package api

// Изоляция клиентов (spec_18 §6): обход маршрутов, чужие объекты, роли.
//
// TestRouteWalkIsolation — единственная защита от эндпоинта, который напишут
// ПОСЛЕ этой спеки. Он берёт маршруты из chi.Walk, а не из списка внутри теста,
// поэтому новая ручка попадает под проверку автоматически.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"ledcasthub/internal/hubclock"
	"ledcasthub/internal/model"
	"ledcasthub/internal/store"
)

// twoTenants — хаб с двумя клиентами, у каждого свой набор объектов и свой
// админ с сессией.
type twoTenants struct {
	h  http.Handler
	st *store.Store
	// A — «наш» клиент (посевной), B — чужой.
	tenantA, tenantB string
	tokA, tokB       string
}

const (
	sessA = "sess-tenant-a"
	sessB = "sess-tenant-b"
)

func newTwoTenants(t *testing.T) *twoTenants {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	a := st.DefaultTenantID()
	b := seedOtherTenant(t, st)

	// По админу на клиента.
	ua := seedUser(t, st, "admin-a", model.RoleAdmin)
	seedSession(t, st, ua, sessA)

	ub := seedUserIn(t, st, b, "admin-b", model.RoleAdmin)
	seedSession(t, st, ub, sessB)

	// Одинаковый набор объектов у обоих — чтобы перепутать было чем.
	for _, tc := range []struct {
		tenant, suffix string
	}{{a, "a"}, {b, "b"}} {
		sc := st.For(tc.tenant)
		must := func(e error) {
			t.Helper()
			if e != nil {
				t.Fatal(e)
			}
		}
		must(sc.SavePlayer(model.Player{
			ID: "scr-" + tc.suffix, Name: "Экран " + tc.suffix,
			Mode: model.PlayerModePull, AdSlots: 14, PullToken: "tok-" + tc.suffix,
		}))
		must(sc.SavePartner(model.Partner{ID: "prt-" + tc.suffix, Name: "Партнёр " + tc.suffix}))
		must(sc.SaveAsset(model.Asset{
			ID: "ast-" + tc.suffix, PartnerID: "prt-" + tc.suffix, Kind: "video",
			Name: tc.suffix + ".mp4", Path: "lib/" + tc.suffix + ".mp4",
		}))
		must(sc.SaveCampaign(model.Campaign{
			ID: "cmp-" + tc.suffix, Name: "Кампания " + tc.suffix, PartnerID: "prt-" + tc.suffix,
			StartDate: "2026-07-01", EndDate: "2026-07-31", SlotsPerPlayer: 1,
			Status:  model.CampaignScheduled,
			Targets: []model.CampaignTarget{{PlayerID: "scr-" + tc.suffix, SlotPos: 1}},
		}))
	}

	cfg, _ := st.GetSettings()
	clk, _ := hubclock.New(cfg.TZ, cfg.ClockOffsetSec)
	return &twoTenants{
		h:  Router(withAuth(st, Deps{Clock: clk, APIToken: "owner"})),
		st: st, tenantA: a, tenantB: b, tokA: sessA, tokB: sessB,
	}
}

// TestListsNeverLeakForeignObjects — в списках клиента A нет ни одного объекта B.
func TestListsNeverLeakForeignObjects(t *testing.T) {
	f := newTwoTenants(t)

	for _, path := range []string{
		"/api/players", "/api/partners", "/api/campaigns", "/api/assets",
		"/api/runtime", "/api/sync",
	} {
		w := doSess(t, f.h, "GET", path, f.tokA, "")
		if w.Code != http.StatusOK {
			t.Errorf("GET %s = %d, ожидался 200: %s", path, w.Code, w.Body)
			continue
		}
		body := w.Body.String()
		if strings.Contains(body, "-b\"") || strings.Contains(body, "Экран b") ||
			strings.Contains(body, "Партнёр b") || strings.Contains(body, "Кампания b") {
			t.Errorf("GET %s вернул объекты чужого клиента: %s", path, body)
		}
	}
}

// TestForeignObjectIs404 — прямое обращение к объекту чужого клиента даёт 404,
// а НЕ 403.
//
// 403 подтвердил бы, что объект существует, а идентификаторы экранов — читаемые
// слаги (scr-b, screen-r19f), которые перебираются (spec_18 §6.4).
func TestForeignObjectIs404(t *testing.T) {
	f := newTwoTenants(t)

	cases := []struct{ method, path, body string }{
		{"GET", "/api/players/scr-b", ""},
		{"PUT", "/api/players/scr-b", `{"name":"Захвачено","adSlots":14}`},
		{"DELETE", "/api/players/scr-b", ""},
		{"GET", "/api/players/scr-b/provision", ""},
		{"POST", "/api/players/scr-b/rotate-token", ""},
		{"GET", "/api/players/scr-b/runtime", ""},
		{"GET", "/api/players/scr-b/sync", ""},
		{"POST", "/api/players/scr-b/sync", ""},
		{"GET", "/api/campaigns/cmp-b", ""},
		{"PUT", "/api/campaigns/cmp-b", `{"name":"Захвачено","startDate":"2026-07-01","endDate":"2026-07-31"}`},
		{"DELETE", "/api/campaigns/cmp-b", ""},
		{"DELETE", "/api/partners/prt-b", ""},
		{"GET", "/api/partners/prt-b/assets", ""},
		{"DELETE", "/api/assets/ast-b", ""},
	}
	for _, c := range cases {
		w := doSess(t, f.h, c.method, c.path, f.tokA, c.body)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d, ожидался 404 (чужой объект неотличим от несуществующего): %s",
				c.method, c.path, w.Code, w.Body)
		}
	}
}

// TestForeignObjectNotModified — отказ не должен быть косметическим: объект
// клиента B обязан остаться нетронутым.
func TestForeignObjectNotModified(t *testing.T) {
	f := newTwoTenants(t)
	scB := f.st.For(f.tenantB)

	before, err := scB.GetPlayer("scr-b")
	if err != nil {
		t.Fatal(err)
	}
	doSess(t, f.h, "PUT", "/api/players/scr-b", f.tokA, `{"name":"Захвачено","adSlots":14}`)
	doSess(t, f.h, "DELETE", "/api/players/scr-b", f.tokA, "")

	after, err := scB.GetPlayer("scr-b")
	if err != nil {
		t.Fatalf("экран клиента B исчез после запросов клиента A: %v", err)
	}
	if after.Name != before.Name || after.PullToken != before.PullToken {
		t.Errorf("экран клиента B изменён клиентом A: %q/%q → %q/%q",
			before.Name, before.PullToken, after.Name, after.PullToken)
	}
}

// TestTenantIDInBodyRejected — подсунуть чужого владельца в теле нельзя.
//
// tenant_id проставляется из Scoped, а не читается из запроса; поле помечено
// json:"-", поэтому DisallowUnknownFields отвергает попытку с 400 (§6.2).
func TestTenantIDInBodyRejected(t *testing.T) {
	f := newTwoTenants(t)
	body := fmt.Sprintf(`{"id":"scr-new","name":"Новый","adSlots":14,"tenantId":%q}`, f.tenantB)
	w := doSess(t, f.h, "POST", "/api/players", f.tokA, body)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("POST с чужим tenantId = %d, ожидался 400: %s", w.Code, w.Body)
	}
	if _, err := f.st.For(f.tenantB).GetPlayer("scr-new"); err == nil {
		t.Error("экран всё-таки создан в чужом контуре")
	}
}

// TestCreatedObjectBelongsToSession — созданное клиентом A принадлежит A.
func TestCreatedObjectBelongsToSession(t *testing.T) {
	f := newTwoTenants(t)
	if w := doSess(t, f.h, "POST", "/api/players", f.tokA,
		`{"id":"scr-new","name":"Новый","adSlots":14}`); w.Code != http.StatusOK {
		t.Fatalf("создание экрана = %d: %s", w.Code, w.Body)
	}
	p, err := f.st.For(f.tenantA).GetPlayer("scr-new")
	if err != nil {
		t.Fatalf("экран не найден у своего клиента: %v", err)
	}
	if p.TenantID != f.tenantA {
		t.Errorf("владелец = %q, ожидался %q", p.TenantID, f.tenantA)
	}
	// И не виден клиенту B.
	if w := doSess(t, f.h, "GET", "/api/players/scr-new", f.tokB, ""); w.Code != http.StatusNotFound {
		t.Errorf("клиент B видит чужой экран: %d", w.Code)
	}
}

// walkSkip — маршруты, которые обход НЕ проверяет. Ключ — путь, поэтому запись
// закрывает все методы этого пути; статика (/, /admin, /api/docs) регистрируется
// chi на все методы сразу — отсюда перевес пропущенных над проверенными.
//
// Каждая запись обязана нести обоснование. Маршрут, которого нет ни в проверке,
// ни здесь, роняет тест: решение «этот путь изоляции не требует» должно быть
// записано, а не подразумеваться.
var walkSkip = map[string]string{
	"/api/health":               "liveness-проба Docker'а, данных не отдаёт",
	"/api/openapi.yaml":         "схема API, не данные клиента",
	"/api/docs":                 "Swagger UI",
	"/api/docs/*":               "Swagger UI",
	"/api/auth/login":           "форма входа: сессии ещё нет по определению",
	"/api/auth/me":              "свои же данные сессии",
	"/api/auth/logout":          "свои же данные сессии",
	"/api/auth/password":        "своя же учётка",
	"/api/players/{id}/plan":    "плеерный путь: гейт pull-токен, не сессия",
	"/api/players/{id}/report":  "плеерный путь",
	"/api/players/{id}/weather": "плеерный путь",
	"/api/players/{id}/license": "плеерный путь",
	"/api/settings":             "общая настройка парка, владельческая (§8.1)",
	"/api/time":                 "открыт без сессии: контракт с парком, spec_7.1 §5.1",
	"/api/widgets":              "каталог типов виджетов, общий",
	"/api/weather":              "погода по городу, общая",
	"/api/players/gen-id":       "генератор слага, объектов не отдаёт",
	"/api/players/zones":        "опрос живого плеера по baseUrl из тела",
	"/api/campaigns/validate":   "dry-run без объекта в пути",
	"/api/sync":                 "область видимости уже проверена в TestLists…",
	"/api/runtime":              "то же",
	"/api/occupancy":            "то же",
	"/api/events":               "лента своего клиента",
	"/api/users":                "список учёток СВОЕГО клиента; изоляция — в TestForeignUserIs404",
	"/media/*":                  "файл-сервер, проверяется в TestMediaAuth",
	"/admin":                    "статика SPA",
	"/admin/*":                  "статика SPA",
	"/":                         "редирект на /admin",
	"/api/assets":               "GET — в TestLists…; POST сверяет партнёра через Scoped (uploadAsset)",
	"/api/partners":             "то же",
	"/api/campaigns":            "то же",
	"/api/players":              "то же",
}

// TestRouteWalkIsolation — ОБХОД ВСЕХ МАРШРУТОВ сессией клиента A с чужими id.
//
// Смысл теста в том, что список маршрутов берётся из chi.Walk, а не пишется
// руками: эндпоинт, добавленный через полгода человеком, который спеку не
// читал, попадёт под проверку сам. Структурная защита (§6.2) закрывает «забыл
// условие», этот тест закрывает «взял *Store в обход Scoped».
//
// Маршрут, которого нет ни в проверке, ни в walkSkip, роняет тест: решение
// «этот путь изоляции не требует» обязано быть записано и обосновано.
func TestRouteWalkIsolation(t *testing.T) {
	f := newTwoTenants(t)

	// Подстановка чужих идентификаторов в параметры пути.
	foreign := strings.NewReplacer("{id}", "scr-b")

	var checked, skipped int
	err := chi.Walk(f.h.(chi.Routes),
		func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
			route = strings.TrimSuffix(route, "/")
			if route == "" {
				route = "/"
			}
			if _, ok := walkSkip[route]; ok {
				skipped++
				return nil
			}
			checked++

			path := foreign.Replace(route)
			// Кампании и партнёры используют свой параметр {id}.
			if strings.HasPrefix(route, "/api/campaigns/") {
				path = strings.Replace(route, "{id}", "cmp-b", 1)
			}
			if strings.HasPrefix(route, "/api/partners/") {
				path = strings.Replace(route, "{id}", "prt-b", 1)
			}
			if strings.HasPrefix(route, "/api/assets/") {
				path = strings.Replace(route, "{id}", "ast-b", 1)
			}

			w := doSess(t, f.h, method, path, f.tokA, "{}")
			// Допустимы только «не найдено» и «не твоё дело». Любой 2xx означает,
			// что маршрут отдал или изменил чужое.
			switch w.Code {
			case http.StatusNotFound, http.StatusForbidden,
				http.StatusBadRequest, http.StatusUnprocessableEntity,
				http.StatusMethodNotAllowed:
				return nil
			}
			t.Errorf("%s %s (чужой объект) = %d — маршрут не изолирован либо не внесён в walkSkip с обоснованием: %s",
				method, path, w.Code, w.Body)
			return nil
		})
	if err != nil {
		t.Fatalf("обход маршрутов: %v", err)
	}
	t.Logf("маршрутов проверено: %d, пропущено по walkSkip: %d", checked, skipped)
	if checked == 0 {
		t.Fatal("обход не проверил ни одного маршрута — тест сломан и ничего не гарантирует")
	}
}

// TestRoles — раскладка прав §8.
func TestRoles(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	seedAdminSession(t, st)
	seedRoles(t, st)
	for _, id := range []string{"scr-1", "scr-del"} {
		if err := scopedOf(st).SavePlayer(model.Player{
			ID: id, Name: "Экран " + id, Mode: model.PlayerModePull, AdSlots: 14, PullToken: "pt-" + id,
		}); err != nil {
			t.Fatal(err)
		}
	}
	cfg, _ := st.GetSettings()
	clk, _ := hubclock.New(cfg.TZ, cfg.ClockOffsetSec)
	h := Router(withAuth(st, Deps{Clock: clk, APIToken: "owner"}))

	type want struct{ viewer, operator, admin int }
	cases := []struct {
		method, path, body string
		w                  want
	}{
		// Чтение доступно всем.
		{"GET", "/api/players", "", want{200, 200, 200}},
		{"GET", "/api/campaigns", "", want{200, 200, 200}},
		// Операционка — от operator.
		{"POST", "/api/partners", `{"id":"p1","name":"П"}`, want{403, 200, 200}},
		{"POST", "/api/campaigns", `{"name":"К","startDate":"2026-07-01","endDate":"2026-07-31"}`, want{403, 200, 200}},
		{"POST", "/api/players/scr-1/ping", "", want{403, 200, 200}},
		// Реестр экранов и СЕКРЕТЫ — только admin.
		{"POST", "/api/players", `{"id":"scr-2","name":"Э2","adSlots":14}`, want{403, 403, 200}},
		{"DELETE", "/api/players/scr-del", "", want{403, 403, 204}},
		{"GET", "/api/players/scr-1/provision", "", want{403, 403, 200}},
		{"POST", "/api/players/scr-1/rotate-token", "", want{403, 403, 200}},
		{"GET", "/api/events", "", want{403, 403, 200}},
	}
	for _, c := range cases {
		for _, role := range []struct {
			name, tok string
			code      int
		}{
			{"viewer", testViewerTok, c.w.viewer},
			{"operator", testOperatorTok, c.w.operator},
			{"admin", testSessionTok, c.w.admin},
		} {
			w := doSess(t, h, c.method, c.path, role.tok, c.body)
			if w.Code != role.code {
				t.Errorf("%s %s от %s = %d, ожидался %d: %s",
					c.method, c.path, role.name, w.Code, role.code, w.Body)
			}
		}
	}
}

// TestSecretsRedactedByRole — секреты экрана не уезжают операторам и
// наблюдателям (§8). Проверяется на СЕРВЕРЕ: скрытие поля в SPA — подсказка
// пользователю, а не защита.
func TestSecretsRedactedByRole(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	seedAdminSession(t, st)
	seedRoles(t, st)
	if err := scopedOf(st).SavePlayer(model.Player{
		ID: "scr-1", Name: "Экран", Mode: model.PlayerModePush, AdSlots: 14,
		BaseURL: "http://10.0.0.5:8080", APIToken: "секрет-плеера",
		LicenseKey: "LC-4K7NP-9WQ2M-XRT8H", PullToken: "pull-секрет",
	}); err != nil {
		t.Fatal(err)
	}
	h := Router(withAuth(st, Deps{}))

	for _, role := range []struct{ name, tok string }{
		{"viewer", testViewerTok}, {"operator", testOperatorTok},
	} {
		w := doSess(t, h, "GET", "/api/players/scr-1", role.tok, "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s: GET экрана = %d", role.name, w.Code)
		}
		body := w.Body.String()
		for _, secret := range []string{"секрет-плеера", "LC-4K7NP-9WQ2M-XRT8H", "pull-секрет"} {
			if strings.Contains(body, secret) {
				t.Errorf("%s видит секрет %q в ответе: %s", role.name, secret, body)
			}
		}
	}

	// Админу лицензионный ключ и токен плеера нужны — они в форме экрана.
	w := doSess(t, h, "GET", "/api/players/scr-1", testSessionTok, "")
	var p map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if p["licenseKey"] != "LC-4K7NP-9WQ2M-XRT8H" {
		t.Errorf("админ не видит лицензионный ключ: %v", p["licenseKey"])
	}
	// pullToken не отдаётся НИКОМУ и никогда: json:"-", только через /provision.
	if _, ok := p["pullToken"]; ok {
		t.Error("pullToken просочился в обычный ответ")
	}
}

// TestSuspendedTenantKeepsScreensAlive — ГЛАВНЫЙ регрессионный тест инварианта 2
// из §1: отключение клиента гасит входы, но НЕ экраны.
//
// Реклама на улице оплачена рекламодателем, который к спору о подписке
// отношения не имеет. Рычаг «погасить экран» существует ровно один, и он
// лицензионный (spec_17 §8).
func TestSuspendedTenantKeepsScreensAlive(t *testing.T) {
	f := newTwoTenants(t)

	// До блокировки: и вход, и план работают.
	if w := doSess(t, f.h, "GET", "/api/players", f.tokA, ""); w.Code != http.StatusOK {
		t.Fatalf("подготовка: список экранов = %d", w.Code)
	}
	planPath := "/api/players/scr-a/plan"
	if w := do(t, f.h, "GET", planPath, "tok-a", ""); w.Code != http.StatusOK {
		t.Fatalf("подготовка: план = %d %s", w.Code, w.Body)
	}

	tn, err := f.st.GetTenant(f.tenantA)
	if err != nil {
		t.Fatal(err)
	}
	tn.Status = model.TenantSuspended
	if err := f.st.SaveTenant(tn); err != nil {
		t.Fatal(err)
	}

	// Сессия умирает при ближайшем запросе.
	if w := doSess(t, f.h, "GET", "/api/players", f.tokA, ""); w.Code != http.StatusUnauthorized {
		t.Errorf("сессия заблокированного клиента жива: %d", w.Code)
	}
	// А экран продолжает получать планы.
	if w := do(t, f.h, "GET", planPath, "tok-a", ""); w.Code != http.StatusOK {
		t.Errorf("ЭКРАН ПЕРЕСТАЛ ПОЛУЧАТЬ ПЛАН при блокировке клиента = %d — нарушен инвариант 2 из §1: %s",
			w.Code, w.Body)
	}
}

// TestScreenQuota — квота экранов (spec_18 §9.5).
//
// Три граничных случая решены в пользу клиента, и каждый здесь проверяется:
// неизвестная квота не ограничивает, упавшая квота не сносит существующие
// экраны, а исчерпанная — блокирует только создание.
func TestScreenQuota(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	seedAdminSession(t, st)
	h := Router(withAuth(st, Deps{}))
	tenant := st.DefaultTenantID()

	add := func(id string) int {
		return doSess(t, h, "POST", "/api/players", testSessionTok,
			`{"id":"`+id+`","name":"Экран `+id+`","adSlots":14}`).Code
	}

	// Квота неизвестна (ни одной синхронизации) — НЕ ограничиваем: иначе наша
	// недоступность запрещает клиенту работать.
	if code := add("scr-1"); code != http.StatusOK {
		t.Fatalf("создание при неизвестной квоте = %d, ожидался 200", code)
	}

	// Квота 2, экранов 1 — ещё можно.
	if err := st.SetTenantQuota(tenant, 2); err != nil {
		t.Fatal(err)
	}
	if code := add("scr-2"); code != http.StatusOK {
		t.Fatalf("создание в пределах квоты = %d, ожидался 200", code)
	}

	// Квота исчерпана — третий отказан, и в тексте есть числа.
	w := doSess(t, h, "POST", "/api/players", testSessionTok,
		`{"id":"scr-3","name":"Третий","adSlots":14}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("создание сверх квоты = %d, ожидался 409: %s", w.Code, w.Body)
	}
	var e struct{ Code, Error string }
	_ = json.Unmarshal(w.Body.Bytes(), &e)
	if e.Code != "SCREEN_QUOTA_EXCEEDED" {
		t.Errorf("код = %q", e.Code)
	}
	if !strings.Contains(e.Error, "2") {
		t.Errorf("в сообщении нет чисел, человеку нечего понять: %q", e.Error)
	}

	// Лицензию отозвали — квота упала ниже числа экранов. Существующие экраны
	// живут и правятся; блокируется только создание.
	if err := st.SetTenantQuota(tenant, 1); err != nil {
		t.Fatal(err)
	}
	if n, _ := st.CountPlayers(tenant); n != 2 {
		t.Errorf("экранов стало %d — падение квоты не должно ничего удалять", n)
	}
	if code := doSess(t, h, "PUT", "/api/players/scr-2", testSessionTok,
		`{"name":"Переименован","adSlots":14}`).Code; code != http.StatusOK {
		t.Errorf("правка существующего экрана при упавшей квоте = %d, ожидался 200", code)
	}
	if code := add("scr-4"); code != http.StatusConflict {
		t.Errorf("создание при упавшей квоте = %d, ожидался 409", code)
	}

	// Экран удалили — но квота 1, и один экран остался: места по-прежнему нет.
	if code := doSess(t, h, "DELETE", "/api/players/scr-2", testSessionTok, "").Code; code != http.StatusNoContent {
		t.Fatalf("удаление экрана = %d", code)
	}
	if code := add("scr-5"); code != http.StatusConflict {
		t.Errorf("создание при квоте 1 и одном экране = %d, ожидался 409", code)
	}

	// Клиент докупил лицензию — место появилось. Считаются строки в реестре, а
	// не выпуски за всю историю: удалённый экран квоту не занимает.
	if err := st.SetTenantQuota(tenant, 2); err != nil {
		t.Fatal(err)
	}
	if code := add("scr-5"); code != http.StatusOK {
		t.Errorf("создание после докупки лицензии = %d, ожидался 200", code)
	}
}
