package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"ledcasthub/internal/hubclock"
	"ledcasthub/internal/model"
	"ledcasthub/internal/store"
)

func newRuntimeServer(t *testing.T) (http.Handler, *store.Store, *hubclock.Clock) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	cfg, _ := st.GetSettings()
	clk, _ := hubclock.New(cfg.TZ, cfg.ClockOffsetSec)
	// ReportMin=1ns: rate-cap не мешает тестам слать несколько репортов подряд;
	// сам лимитер проверяется отдельно (TestReportRateLimit).
	seedAdminSession(t, st)
	return Router(withAuth(st, Deps{Clock: clk, APIToken: "tok", ReportMin: time.Nanosecond})), st, clk
}

func reportJSON(revision, date string, active bool) string {
	return fmt.Sprintf(`{
		"playerId":"p5","at":"2026-07-07T12:00:00Z","hubNow":"2026-07-07T17:00:00+05:00",
		"agent":{"version":"dev","mode":"pull"},
		"plan":{"appliedRevision":%q,"fetchedAt":"2026-07-07T11:00:00Z","horizonDays":8},
		"playing":{"date":%q,"playlistId":"hub-ad","items":1,"active":%v},
		"media":{"ready":1,"total":1},
		"health":{"online":true,"diskFreeBytes":1288490188,"transfersActive":0}}`, revision, date, active)
}

func TestReportAcceptAndErrors(t *testing.T) {
	h, st, _ := newRuntimeServer(t)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(scopedOf(st).SavePlayer(model.Player{ID: "p5", Name: "pull5", Mode: model.PlayerModePull, AdSlots: 14, PullToken: "tok"}))
	// pushx с оставшимся токеном (был pull → переключён в push): аутентификацию
	// проходит, но серверный guard режима отвечает 409 NOT_PULL.
	must(scopedOf(st).SavePlayer(model.Player{ID: "pushx", Name: "push-x", Mode: model.PlayerModePush, BaseURL: "http://10.0.0.9:8080", AdSlots: 14, PullToken: "tok"}))

	// Неизвестный плеер → 404 (проверка id до токена).
	if w := do(t, h, "POST", "/api/players/nope/report", "tok", reportJSON("r", "2026-07-07", true)); w.Code != 404 {
		t.Fatalf("unknown player: %d", w.Code)
	}
	// push-плеер с валидным токеном → 409 NOT_PULL (серверный guard режима).
	w := do(t, h, "POST", "/api/players/pushx/report", "tok", reportJSON("r", "2026-07-07", true))
	if w.Code != 409 {
		t.Fatalf("push report: want 409, got %d", w.Code)
	}
	var e map[string]any
	json.Unmarshal(w.Body.Bytes(), &e)
	if e["code"] != "NOT_PULL" {
		t.Fatalf("code: %v", e["code"])
	}
	// pull-плеер → 200, рантайм сохранён, экран online.
	if w := do(t, h, "POST", "/api/players/p5/report", "tok", reportJSON("revA", "2026-07-07", true)); w.Code != 200 {
		t.Fatalf("pull report: %d %s", w.Code, w.Body)
	}
	rt, ok, _ := scopedOf(st).GetRuntime("p5")
	if !ok || rt.AppliedRevision != "revA" || rt.PlayingPlaylist != "hub-ad" || !rt.PlayingActive || rt.MediaReady != 1 {
		t.Fatalf("runtime persisted wrong: %+v ok=%v", rt, ok)
	}
	if p, _ := scopedOf(st).GetPlayer("p5"); p.Status != model.PlayerOnline || p.LastSeenAt == nil {
		t.Fatalf("player must be online with lastSeen: status=%s seen=%v", p.Status, p.LastSeenAt)
	}
}

func TestReportRuntimeReadAndFreshness(t *testing.T) {
	h, st, clk := newRuntimeServer(t)
	scopedOf(st).SavePlayer(model.Player{ID: "p5", Name: "p5", Mode: model.PlayerModePull, AdSlots: 14, PullToken: "tok"})

	// Свежий репорт → online в чтении.
	do(t, h, "POST", "/api/players/p5/report", "tok", reportJSON("revA", clk.Today(), true))
	w := do(t, h, "GET", "/api/players/p5/runtime", "", "")
	if w.Code != 200 {
		t.Fatalf("get runtime: %d", w.Code)
	}
	var v map[string]any
	json.Unmarshal(w.Body.Bytes(), &v)
	if v["online"] != true || v["mediaPercent"].(float64) != 100 {
		t.Fatalf("fresh runtime view: %+v", v)
	}

	// Устаревший reported_at → online=false в чтении (без ожидания sweep).
	old := model.PlayerRuntime{PlayerID: "p5", MediaReady: 1, MediaTotal: 2, ReportedAt: time.Now().UTC().Add(-10 * time.Minute)}
	scopedOf(st).UpsertRuntime(old)
	w = do(t, h, "GET", "/api/runtime", "", "")
	var list []map[string]any
	json.Unmarshal(w.Body.Bytes(), &list)
	if len(list) != 1 || list[0]["online"] != false || list[0]["mediaPercent"].(float64) != 50 {
		t.Fatalf("stale runtime view: %+v", list)
	}
}

func TestReportMarksCampaignsActive(t *testing.T) {
	h, st, clk := newRuntimeServer(t)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	today := clk.Today()
	end := time.Now().AddDate(0, 0, 10).Format("2006-01-02")
	must(scopedOf(st).SavePlayer(model.Player{ID: "p5", Name: "p5", Mode: model.PlayerModePull, AdSlots: 14, PullToken: "tok"}))
	must(scopedOf(st).SavePartner(model.Partner{ID: "pepsi", Name: "Pepsi"}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "a1", Kind: "video", Name: "a1", Path: "lib/a1.mp4", SHA256: "sha-a1", Size: 100}))
	must(scopedOf(st).SaveCampaign(model.Campaign{
		ID: "c1", Name: "Pepsi", PartnerID: "pepsi", ContractSlotID: "K-1",
		StartDate: today, EndDate: end, SlotsPerPlayer: 1, Status: model.CampaignScheduled,
		Creative: &model.Creative{Kind: model.CreativeStandard, AssetID: "a1", DurSec: 8, Fit: "cover"},
		Targets:  []model.CampaignTarget{{PlayerID: "p5", SlotPos: 1}},
	}))

	rev := currentRev(t, st, clk, "p5")

	// Репорт с чужой ревизией → кампания остаётся scheduled.
	do(t, h, "POST", "/api/players/p5/report", "tok", reportJSON("stale-rev", today, true))
	if c, _ := scopedOf(st).GetCampaign("c1"); c.Status != model.CampaignScheduled {
		t.Fatalf("mismatched revision must not activate: %s", c.Status)
	}
	// Репорт с актуальной ревизией + active → кампания active.
	do(t, h, "POST", "/api/players/p5/report", "tok", reportJSON(rev, today, true))
	if c, _ := scopedOf(st).GetCampaign("c1"); c.Status != model.CampaignActive {
		t.Fatalf("matching revision + active must activate campaign, got %s", c.Status)
	}
}

func currentRev(t *testing.T, st *store.Store, clk *hubclock.Clock, playerID string) string {
	t.Helper()
	cfg, _ := st.GetSettings()
	b, err := scopedOf(st).CompileBundle(playerID, clk.Today(), cfg.PlanHorizonDays, cfg.PublicBaseURL)
	if err != nil {
		t.Fatal(err)
	}
	return b.Revision
}
