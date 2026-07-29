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

// newPlanServer поднимает Router с hubclock и сидит парк для pull-плана (spec_7.2).
func newPlanServer(t *testing.T) (http.Handler, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(scopedOf(st).SavePlayer(model.Player{ID: "p5", Name: "p5", Mode: model.PlayerModePull, AdSlots: 14, PullToken: "tok"}))
	must(scopedOf(st).SavePartner(model.Partner{ID: "pepsi", Name: "Pepsi"}))
	must(scopedOf(st).SavePartner(model.Partner{ID: "fanta", Name: "Fanta"}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "a1", Kind: "video", Name: "a1.mp4", Path: "lib/a1.mp4", SHA256: "sha-a1", Size: 100, DurSec: 8}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "a2", Kind: "video", Name: "a2.mp4", Path: "lib/a2.mp4", SHA256: "sha-a2", Size: 200, DurSec: 6}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "ov", Kind: "alpha_video", Name: "ov.webm", Path: "lib/ov.webm", SHA256: "sha-ov", Size: 50, DurSec: 6}))
	must(scopedOf(st).SaveCampaign(model.Campaign{
		ID: "c1", Name: "Pepsi", PartnerID: "pepsi", ContractSlotID: "K-1",
		StartDate: "2026-07-01", EndDate: "2026-07-31", SlotsPerPlayer: 1, Status: model.CampaignScheduled,
		Creative: &model.Creative{Kind: model.CreativeStandard, AssetID: "a1", DurSec: 8, Fit: "cover"},
		Targets:  []model.CampaignTarget{{PlayerID: "p5", SlotPos: 1}},
	}))
	must(scopedOf(st).SaveCampaign(model.Campaign{
		ID: "c2", Name: "Fanta", PartnerID: "fanta", ContractSlotID: "K-2",
		StartDate: "2026-07-10", EndDate: "2026-07-20", SlotsPerPlayer: 1, Status: model.CampaignScheduled,
		Creative: &model.Creative{Kind: model.CreativeAlphaOverlay, AssetID: "a2", OverlayAssetID: "ov", DurSec: 6, Fit: "cover"},
		Targets:  []model.CampaignTarget{{PlayerID: "p5", SlotPos: 2}},
	}))
	cfg, _ := st.GetSettings()
	clk, err := hubclock.New(cfg.TZ, cfg.ClockOffsetSec)
	if err != nil {
		t.Fatalf("clock: %v", err)
	}
	seedAdminSession(t, st)
	return Router(withAuth(st, Deps{Clock: clk, APIToken: "tok"})), st
}

func TestPlanEndpointBundle(t *testing.T) {
	h, _ := newPlanServer(t)

	// Неизвестный плеер → 404 (проверка id до токена); кривой from → 400 (под токеном).
	if w := do(t, h, "GET", "/api/players/nope/plan", "tok", ""); w.Code != 404 {
		t.Fatalf("unknown player: %d", w.Code)
	}
	if w := do(t, h, "GET", "/api/players/p5/plan?from=15-07-2026", "tok", ""); w.Code != 400 {
		t.Fatalf("bad from: %d", w.Code)
	}

	w := do(t, h, "GET", "/api/players/p5/plan?from=2026-07-15", "tok", "")
	if w.Code != 200 {
		t.Fatalf("plan: %d %s", w.Code, w.Body)
	}
	var b model.PlanBundle
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	if b.PlayerID != "p5" || b.HorizonDays != model.DefaultPlanHorizonDays {
		t.Fatalf("head: player=%s horizon=%d", b.PlayerID, b.HorizonDays)
	}
	if len(b.Days) != model.DefaultPlanHorizonDays || b.Days[0].Date != "2026-07-15" {
		t.Fatalf("days: %d first=%s", len(b.Days), b.Days[0].Date)
	}
	// serverTime и revision присутствуют (7.1 форма + §4.2).
	if b.ServerTime.TZ == "" || b.ServerTime.Now == "" || b.Revision == "" || b.GeneratedAt == "" {
		t.Fatalf("serverTime/revision/generatedAt missing: %+v", b)
	}
	// Медиа по sha, дедуп: a1,a2,ov.
	if len(b.Media) != 3 {
		t.Fatalf("manifest: want 3, got %d", len(b.Media))
	}
	if b.Days[0].Playlist.Items[0].AssetSha != "sha-a1" {
		t.Fatalf("item not addressed by sha: %+v", b.Days[0].Playlist.Items[0])
	}

	// from= переключает окно: со сдвигом за пределы Fanta остаётся только Pepsi.
	w2 := do(t, h, "GET", "/api/players/p5/plan?from=2026-07-25", "tok", "")
	var b2 model.PlanBundle
	json.Unmarshal(w2.Body.Bytes(), &b2)
	if b2.Days[0].Date != "2026-07-25" {
		t.Fatalf("from switch: %s", b2.Days[0].Date)
	}
	for _, it := range b2.Days[0].Playlist.Items {
		if it.AssetSha == "sha-a2" {
			t.Fatal("Fanta should be out of window after 2026-07-20")
		}
	}
}
