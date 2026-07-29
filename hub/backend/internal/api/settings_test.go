package api

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"ledcasthub/internal/hubclock"
	"ledcasthub/internal/store"
)

// newTimeServer — как newTestHandler (campaigns_test), но с hubclock в Deps.
func newTimeServer(t *testing.T) http.Handler {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	s, _ := st.GetSettings()
	clk, err := hubclock.New(s.TZ, s.ClockOffsetSec)
	if err != nil {
		t.Fatalf("clock: %v", err)
	}
	seedAdminSession(t, st)
	return Router(withAuth(st, Deps{Clock: clk, APIToken: "tok"}))
}

func TestTimeEndpoint(t *testing.T) {
	h := newTimeServer(t)
	w := do(t, h, "GET", "/api/time", "", "")
	if w.Code != 200 {
		t.Fatalf("GET /api/time: %d", w.Code)
	}
	var body map[string]any
	json.Unmarshal(w.Body.Bytes(), &body)
	for _, k := range []string{"now", "utc", "unixMs", "tz", "offsetSec", "date"} {
		if _, ok := body[k]; !ok {
			t.Fatalf("time response missing %q: %v", k, body)
		}
	}
	if body["tz"] != "Asia/Almaty" {
		t.Fatalf("default tz: %v", body["tz"])
	}
}

func TestSettingsPutFlow(t *testing.T) {
	h := newTimeServer(t)

	// Настройки парка клиенту не принадлежат (spec_18 §8.1): даже admin
	// клиента их не меняет — только владелец, своим токеном.
	if w := do(t, h, "PUT", "/api/settings", "", `{"tz":"UTC"}`); w.Code != 403 {
		t.Fatalf("PUT без токена владельца: %d", w.Code)
	}

	// Валидный PUT меняет tz+offset, /api/time отражает.
	if w := do(t, h, "PUT", "/api/settings", "tok", `{"tz":"Europe/Amsterdam","clockOffsetSec":3600}`); w.Code != 200 {
		t.Fatalf("PUT valid: %d (%s)", w.Code, w.Body.String())
	}
	w := do(t, h, "GET", "/api/time", "", "")
	var body map[string]any
	json.Unmarshal(w.Body.Bytes(), &body)
	if body["tz"] != "Europe/Amsterdam" || body["offsetSec"].(float64) != 3600 {
		t.Fatalf("time after PUT: %v", body)
	}

	// Невалидная TZ — 422 BAD_TIMEZONE, настройки не меняются.
	w = do(t, h, "PUT", "/api/settings", "tok", `{"tz":"Mars/Olympus"}`)
	if w.Code != 422 {
		t.Fatalf("PUT bad tz: %d", w.Code)
	}
	var errBody map[string]any
	json.Unmarshal(w.Body.Bytes(), &errBody)
	if errBody["code"] != "BAD_TIMEZONE" {
		t.Fatalf("bad tz code: %v", errBody)
	}
	w = do(t, h, "GET", "/api/settings", "", "")
	json.Unmarshal(w.Body.Bytes(), &body)
	if body["tz"] != "Europe/Amsterdam" {
		t.Fatalf("settings mutated after bad tz: %v", body)
	}
}
