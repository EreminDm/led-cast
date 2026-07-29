package distribute

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"ledcasthub/internal/model"
	"ledcasthub/internal/store"
)

// mockPlayer поднимает заглушку плеера с эндпоинтами spec_2/3/4.
func mockPlayer(t *testing.T, counters map[string]*int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("GET /api/zones", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, []map[string]any{{"zoneId": "zone-ad", "kind": "ad"}})
	})
	mux.HandleFunc("POST /api/transfers", func(w http.ResponseWriter, _ *http.Request) {
		*counters["announce"]++
		writeJSON(w, map[string]any{"transferId": "t1", "status": "announced"})
	})
	mux.HandleFunc("PUT /api/transfers/{id}/chunks/{idx}", func(w http.ResponseWriter, r *http.Request) {
		*counters["chunk"]++
		io.Copy(io.Discard, r.Body)
		writeJSON(w, map[string]any{"transferId": "t1"})
	})
	mux.HandleFunc("GET /api/transfers/{id}", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{"transferId": "t1", "status": "ready", "assetId": "pa_1"})
	})
	mux.HandleFunc("PUT /api/playlists/{id}", func(w http.ResponseWriter, r *http.Request) {
		*counters["put"]++
		io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /api/zones/{id}/activate", func(w http.ResponseWriter, _ *http.Request) {
		*counters["activate"]++
		w.WriteHeader(http.StatusOK)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestSyncPlayerAgainstMock(t *testing.T) {
	counters := map[string]*int{"announce": new(int), "chunk": new(int), "put": new(int), "activate": new(int)}
	srv := mockPlayer(t, counters)

	dir := t.TempDir()
	media := filepath.Join(dir, "media")
	if err := os.MkdirAll(filepath.Join(media, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	content := []byte("hello-creative-bytes")
	if err := os.WriteFile(filepath.Join(media, "lib", "x.mp4"), content, 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	must := func(e error) {
		if e != nil {
			t.Fatal(e)
		}
	}
	must(scopedOf(st).SavePlayer(model.Player{ID: "p5", Name: "p5", BaseURL: srv.URL, AdSlots: 14}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "a1", Kind: "video", Name: "x.mp4", Path: "lib/x.mp4", SHA256: "deadbeef", Size: int64(len(content))}))
	must(scopedOf(st).SaveCampaign(model.Campaign{
		ID: "c1", Name: "Pepsi", PartnerID: "pepsi", StartDate: "2026-07-01", EndDate: "2026-07-31",
		SlotsPerPlayer: 1, Status: model.CampaignScheduled,
		Creative: &model.Creative{Kind: model.CreativeStandard, AssetID: "a1", DurSec: 8},
		Targets:  []model.CampaignTarget{{PlayerID: "p5", SlotPos: 1}},
	}))

	dist := New(media, slog.New(slog.NewTextHandler(io.Discard, nil)))
	sr := dist.SyncPlayer(context.Background(), scopedOf(st), "p5", "2026-07-15")
	if sr.Status != model.SyncSynced || sr.Items != 1 {
		t.Fatalf("expected synced/1, got %+v", sr)
	}
	if *counters["announce"] != 1 || *counters["put"] != 1 || *counters["activate"] != 1 {
		t.Fatalf("expected 1 announce/put/activate, got %+v", map[string]int{
			"announce": *counters["announce"], "put": *counters["put"], "activate": *counters["activate"]})
	}
	// Успешная раздача переводит кампанию scheduled → active (spec_6 §4.2/§8).
	if c, err := scopedOf(st).GetCampaign("c1"); err != nil || c.Status != model.CampaignActive {
		t.Fatalf("expected campaign active after sync, got %q err=%v", c.Status, err)
	}
	// Соответствие hub→player сохранено.
	pid, found, _ := scopedOf(st).PlayerAssetID("p5", "a1")
	if !found || pid != "pa_1" {
		t.Fatalf("player asset mapping missing/wrong: %q found=%v", pid, found)
	}

	// Повторный синк переиспользует маппинг — без нового push.
	dist.SyncPlayer(context.Background(), scopedOf(st), "p5", "2026-07-15")
	if *counters["announce"] != 1 {
		t.Fatalf("re-sync should not re-push, announces=%d", *counters["announce"])
	}
}

// TestPushSkipsPullPlayer — pull-плеер исключён из push-раздачи (spec_7.2 §3.1):
// hub на него не ходит, sync_state не пишется; SyncPlayer возвращает skipped.
func TestPushSkipsPullPlayer(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	must := func(e error) {
		if e != nil {
			t.Fatal(e)
		}
	}
	// push-плеер с недостижимым baseURL и pull-плеер без baseURL.
	must(scopedOf(st).SavePlayer(model.Player{ID: "push1", Name: "push1", Mode: model.PlayerModePush, BaseURL: "http://127.0.0.1:1/", AdSlots: 14}))
	must(scopedOf(st).SavePlayer(model.Player{ID: "pull1", Name: "pull1", Mode: model.PlayerModePull, AdSlots: 14}))

	dist := New(dir, slog.New(slog.NewTextHandler(io.Discard, nil)))

	// Прямой синк pull-плеера → skipped, без записи sync_state.
	sr := dist.SyncPlayer(context.Background(), scopedOf(st), "pull1", "2026-07-15")
	if sr.Status != model.SyncSkipped {
		t.Fatalf("pull SyncPlayer: want skipped, got %+v", sr)
	}
	if _, err := scopedOf(st).GetSyncState("pull1"); err == nil {
		t.Fatal("pull player must not have a persisted sync_state")
	}

	// SyncAll не возвращает pull-плеер и не трогает его.
	states := dist.SyncAll(context.Background(), scopedOf(st), "2026-07-15")
	for _, s := range states {
		if s.PlayerID == "pull1" {
			t.Fatalf("SyncAll must skip pull player, got %+v", s)
		}
	}
}
