package api

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"ledcasthub/internal/hubclock"
	"ledcasthub/internal/model"
	"ledcasthub/internal/store"
)

// recNotifier — фейковый Notifier: записывает вызовы для проверки триггеров.
type recNotifier struct {
	players []recCall // NudgePlayers
	fleet   []recCall // NudgeTenant: ids = [tenantID]
	single  []recCall // NudgePlayer
}
type recCall struct {
	ids    []string
	reason string
}

func (r *recNotifier) NudgePlayer(id, _ string, reason string) {
	r.single = append(r.single, recCall{[]string{id}, reason})
}
func (r *recNotifier) NudgePlayers(ids []string, reason string) {
	r.players = append(r.players, recCall{ids, reason})
}
func (r *recNotifier) NudgeTenant(tenantID, reason string) {
	r.fleet = append(r.fleet, recCall{[]string{tenantID}, reason})
}
func (r *recNotifier) Close() {}

func newNudgeServer(t *testing.T) (http.Handler, *store.Store, *recNotifier) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	cfg, _ := st.GetSettings()
	clk, _ := hubclock.New(cfg.TZ, cfg.ClockOffsetSec)
	rec := &recNotifier{}
	seedAdminSession(t, st)
	return Router(withAuth(st, Deps{Clock: clk, Notifier: rec, APIToken: "tok"})), st, rec
}

func TestNudgeOnCampaignChangeExcludesPush(t *testing.T) {
	h, st, rec := newNudgeServer(t)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	// Один pull-плеер и один push — кампания таргетит обоих.
	must(scopedOf(st).SavePlayer(model.Player{ID: "p5", Name: "pull5", Mode: model.PlayerModePull, AdSlots: 14}))
	must(scopedOf(st).SavePlayer(model.Player{ID: "pushx", Name: "push-x", Mode: model.PlayerModePush, BaseURL: "http://10.0.0.9:8080", AdSlots: 14}))

	body := `{"name":"Pepsi","startDate":"2026-07-01","endDate":"2026-07-31","status":"scheduled","targets":[{"playerId":"p5"},{"playerId":"pushx"}]}`
	if w := do(t, h, "POST", "/api/campaigns", "tok", body); w.Code != 200 {
		t.Fatalf("campaign create: %d %s", w.Code, w.Body)
	}
	if len(rec.players) != 1 {
		t.Fatalf("want 1 NudgePlayers call, got %d (%+v)", len(rec.players), rec.players)
	}
	call := rec.players[0]
	if call.reason != "campaign_change" {
		t.Fatalf("reason: %q", call.reason)
	}
	if len(call.ids) != 1 || call.ids[0] != "p5" {
		t.Fatalf("nudge must target only pull p5, got %v", call.ids)
	}
}

func TestNudgeFleetOnSettingsChange(t *testing.T) {
	h, _, rec := newNudgeServer(t)
	if w := do(t, h, "PUT", "/api/settings", "tok", `{"tz":"UTC"}`); w.Code != 200 {
		t.Fatalf("put settings: %d %s", w.Code, w.Body)
	}
	// Смена общей настройки будит парки ВСЕХ клиентов, но обходом по тенантам,
	// а не одним «разбудить всё» (spec_18 §6.6.1).
	found := false
	for _, r := range rec.fleet {
		if r.reason == "settings" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected NudgeTenant(settings), got %v", rec.fleet)
	}
}

func TestSubjectSafeIDValidation(t *testing.T) {
	h, _, _ := newNudgeServer(t)
	// pull + невалидный id → 422 BAD_PLAYER_ID.
	w := do(t, h, "POST", "/api/players", "tok", `{"id":"bad.id","name":"Bad","mode":"pull"}`)
	if w.Code != 422 {
		t.Fatalf("pull bad id: want 422, got %d %s", w.Code, w.Body)
	}
	var e map[string]any
	json.Unmarshal(w.Body.Bytes(), &e)
	if e["code"] != "BAD_PLAYER_ID" {
		t.Fatalf("code: %v", e["code"])
	}
	// pull + валидный id → 200.
	if w := do(t, h, "POST", "/api/players", "tok", `{"id":"good-1","name":"Good","mode":"pull"}`); w.Code != 200 {
		t.Fatalf("pull good id: %d %s", w.Code, w.Body)
	}
	// push + «небезопасный» id разрешён (ограничение мягче).
	if w := do(t, h, "POST", "/api/players", "tok", `{"id":"leg.acy","name":"Legacy","mode":"push"}`); w.Code != 200 {
		t.Fatalf("push dotted id should pass: %d %s", w.Code, w.Body)
	}
}

func TestGenPlayerID(t *testing.T) {
	h, st, _ := newNudgeServer(t)
	get := func(from string) string {
		w := do(t, h, "GET", "/api/players/gen-id?from="+from, "", "")
		if w.Code != 200 {
			t.Fatalf("gen-id: %d %s", w.Code, w.Body)
		}
		var b map[string]string
		json.Unmarshal(w.Body.Bytes(), &b)
		return b["id"]
	}
	// Транслитерация + slug (кириллица, спецсимволы).
	if id := get("%D0%AD%D0%BA%D1%80%D0%B0%D0%BD%20%E2%84%965%20%28%D0%90%D0%B1%D0%B0%D1%8F%29"); id != "ekran-5-abaya" {
		t.Fatalf("slug: got %q want ekran-5-abaya", id)
	}
	// Уникальность: занятый slug получает суффикс.
	if err := scopedOf(st).SavePlayer(model.Player{ID: "scr", Name: "scr", AdSlots: 14}); err != nil {
		t.Fatal(err)
	}
	if id := get("scr"); id != "scr-2" {
		t.Fatalf("uniqueness: got %q want scr-2", id)
	}
	// Пустое имя → фолбэк screen-*.
	if id := get(""); len(id) < 7 || id[:7] != "screen-" {
		t.Fatalf("empty name fallback: %q", id)
	}
}

func TestPlanNudgeSourceRevisionMatchesBundle(t *testing.T) {
	st := openTempViaAPI(t)
	if err := scopedOf(st).SavePlayer(model.Player{ID: "p5", Name: "p5", Mode: model.PlayerModePull, AdSlots: 14}); err != nil {
		t.Fatal(err)
	}
	if err := scopedOf(st).SavePlayer(model.Player{ID: "pushx", Name: "pushx", Mode: model.PlayerModePush, AdSlots: 14}); err != nil {
		t.Fatal(err)
	}
	cfg, _ := st.GetSettings()
	clk, _ := hubclock.New(cfg.TZ, cfg.ClockOffsetSec)
	src := NewPlanNudgeSource(st, clk)

	rev, ok := src.PullPlayerRevision("p5")
	if !ok {
		t.Fatal("pull player revision must resolve")
	}
	// Тот же CompileBundle, что и эндпоинт /plan → та же revision (критерий 4).
	b, err := scopedOf(st).CompileBundle("p5", clk.Today(), cfg.PlanHorizonDays, cfg.PublicBaseURL)
	if err != nil {
		t.Fatal(err)
	}
	if rev != b.Revision {
		t.Fatalf("nudge revision %q != bundle revision %q", rev, b.Revision)
	}
	// push и несуществующий плеер → ok=false.
	if _, ok := src.PullPlayerRevision("pushx"); ok {
		t.Fatal("push player must not resolve as pull")
	}
	if _, ok := src.PullPlayerRevision("nope"); ok {
		t.Fatal("unknown player must not resolve")
	}
	// Парк клиента содержит только pull.
	ids := src.PullPlayerIDsFor(st.DefaultTenantID())
	if len(ids) != 1 || ids[0] != "p5" {
		t.Fatalf("PullPlayerIDsFor: %v", ids)
	}
}

// openTempViaAPI открывает store для тестов пакета api (в store openTemp недоступен).
func openTempViaAPI(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}
