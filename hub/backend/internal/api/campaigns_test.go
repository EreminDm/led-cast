package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"ledcasthub/internal/auth"
	"ledcasthub/internal/store"
)

func newTestHandler(t *testing.T, token string) http.Handler {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	seedAdminSession(t, st)
	return Router(withAuth(st, Deps{APIToken: token}))
}

func do(t *testing.T, h http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	// Админский API под сессией (spec_18 §7): прикладываем куку и CSRF.
	// Параметр token остался для владельческих ручек (PUT /settings, §8.1).
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieDev, Value: testSessionTok})
	req.Header.Set("X-CSRF-Token", testCSRF())
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestSlotConflictGateHTTP(t *testing.T) {
	h := newTestHandler(t, "")
	if rr := do(t, h, "POST", "/api/players", "", `{"id":"p5","name":"p5","adSlots":14}`); rr.Code != 200 {
		t.Fatalf("register player: %d %s", rr.Code, rr.Body)
	}
	// Pepsi scheduled auto → 200, назначается #1.
	rr := do(t, h, "POST", "/api/campaigns", "", `{"name":"Pepsi","startDate":"2026-07-01","endDate":"2026-07-31","status":"scheduled","targets":[{"playerId":"p5"}]}`)
	if rr.Code != 200 {
		t.Fatalf("pepsi create: %d %s", rr.Code, rr.Body)
	}
	// Fanta явно требует #1 в пересекающиеся даты → 409 SLOT_CONFLICT.
	rr = do(t, h, "POST", "/api/campaigns", "", `{"name":"Fanta","startDate":"2026-07-10","endDate":"2026-07-20","status":"scheduled","targets":[{"playerId":"p5","slotPos":1}]}`)
	if rr.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d %s", rr.Code, rr.Body)
	}
	var body map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != "SLOT_CONFLICT" {
		t.Fatalf("expected SLOT_CONFLICT, got %v", body["code"])
	}
}

func TestAutoAssignCoexistHTTP(t *testing.T) {
	h := newTestHandler(t, "")
	do(t, h, "POST", "/api/players", "", `{"id":"p5","name":"p5","adSlots":14}`)
	do(t, h, "POST", "/api/campaigns", "", `{"name":"Pepsi","startDate":"2026-07-01","endDate":"2026-07-31","status":"scheduled","targets":[{"playerId":"p5"}]}`)
	// Fanta авто (без явной позиции) на том же плеере → #2, обе живут.
	rr := do(t, h, "POST", "/api/campaigns", "", `{"name":"Fanta","startDate":"2026-07-10","endDate":"2026-07-20","status":"scheduled","targets":[{"playerId":"p5"}]}`)
	if rr.Code != 200 {
		t.Fatalf("fanta auto should coexist: %d %s", rr.Code, rr.Body)
	}
	var c map[string]any
	json.Unmarshal(rr.Body.Bytes(), &c)
	targets := c["targets"].([]any)
	pos := targets[0].(map[string]any)["slotPos"].(float64)
	if pos != 2 {
		t.Fatalf("fanta should auto-assign #2, got #%v", pos)
	}
}

// TestSessionRequired — админский API закрыт без сессии, ЦЕЛИКОМ.
//
// Пришло на смену TestTokenAuth, который проверял снятый requireToken. Тот
// пропускал все GET явным списком, поэтому весь парк, кампании и партнёры
// читались анонимно даже при заданном токене (spec_18 §2.1). Теперь чтения
// закрыты наравне с записями.
func TestSessionRequired(t *testing.T) {
	h := newTestHandler(t, "secret")

	for _, path := range []string{"/api/players", "/api/campaigns", "/api/partners", "/api/runtime"} {
		if rr := doSess(t, h, "GET", path, "", ""); rr.Code != 401 {
			t.Errorf("GET %s без сессии = %d, ожидался 401", path, rr.Code)
		}
	}
	if rr := doSess(t, h, "POST", "/api/players", "", `{"id":"p1","name":"p1"}`); rr.Code != 401 {
		t.Errorf("POST без сессии = %d, ожидался 401", rr.Code)
	}
	// С сессией admin — работает.
	if rr := do(t, h, "GET", "/api/players", "", ""); rr.Code != 200 {
		t.Errorf("GET с сессией = %d, ожидался 200", rr.Code)
	}
	if rr := do(t, h, "POST", "/api/players", "", `{"id":"p1","name":"p1"}`); rr.Code != 200 {
		t.Errorf("POST с сессией admin = %d, ожидался 200: %s", rr.Code, rr.Body)
	}
}
