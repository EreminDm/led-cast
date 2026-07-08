package hubagent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"ledcast/internal/store"
)

// bundleJSON строит валидный бандл (spec_7.2): 8 дней, первый день содержит слот,
// если withItem, ссылающийся на медиа sha-a1 из манифеста.
func bundleJSON(playerID, revision, tz, serverUTC string, withItem bool) []byte {
	media := []map[string]any{}
	var day0items []map[string]any
	if withItem {
		media = append(media, map[string]any{
			"sha256": "sha-a1", "size": 100, "kind": "video", "name": "a.mp4",
			"path": "lib/a.mp4", "durSec": 10, "width": 1920, "height": 1080,
		})
		day0items = []map[string]any{{
			"assetSha": "sha-a1", "durSec": 10, "fit": "cover",
			"creativeId": "cr1", "partnerId": "pepsi", "contractSlotId": "K-1",
		}}
	}
	days := make([]map[string]any, 0, 8)
	for i := 0; i < 8; i++ {
		items := []map[string]any{}
		if i == 0 {
			items = day0items
		}
		days = append(days, map[string]any{
			"date":     fmt.Sprintf("2026-07-%02d", 7+i),
			"playlist": map[string]any{"id": "hub-ad", "loop": true, "items": items},
		})
	}
	b := map[string]any{
		"playerId":    playerID,
		"revision":    revision,
		"generatedAt": serverUTC,
		"serverTime": map[string]any{
			"now": serverUTC, "utc": serverUTC, "unixMs": 0, "tz": tz, "offsetSec": 0, "date": "2026-07-07",
		},
		"horizonDays": 8,
		"days":        days,
		"media":       media,
	}
	raw, _ := json.Marshal(b)
	return raw
}

// fakeHub отдаёт текущий бандл на /plan и serverTime на /api/time.
func fakeHub(t *testing.T, bundle *[]byte, serverUTC, tz string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/time", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"utc": serverUTC, "tz": tz, "offsetSec": 0})
	})
	mux.HandleFunc("/api/players/", func(w http.ResponseWriter, _ *http.Request) {
		w.Write(*bundle)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "player.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func newAgent(t *testing.T, st *store.Store, hubURL string) *Agent {
	return New(Config{HubURL: hubURL, PlayerID: "p5"}, st, nil,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestFetchApplyIdempotentAndPersist(t *testing.T) {
	st := newStore(t)
	serverUTC := time.Now().UTC().Format(time.RFC3339)
	bundle := bundleJSON("p5", "revA", "Asia/Almaty", serverUTC, true)
	srv := fakeHub(t, &bundle, serverUTC, "Asia/Almaty")
	a := newAgent(t, st, srv.URL)

	var applied []string
	a.OnPlan(func(p Plan) { applied = append(applied, p.Revision) })

	ctx := context.Background()
	// Первый fetch: применяется, OnPlan вызван, план в БД.
	if err := a.fetchOnce(ctx); err != nil {
		t.Fatalf("fetch A: %v", err)
	}
	if len(applied) != 1 || applied[0] != "revA" {
		t.Fatalf("OnPlan after A: %v", applied)
	}
	if cur, ok := a.CurrentPlan(); !ok || cur.Revision != "revA" {
		t.Fatalf("current after A: %+v ok=%v", cur.Revision, ok)
	}
	if row, ok, _ := st.GetHubPlan(); !ok || row.Revision != "revA" {
		t.Fatalf("persisted after A: %+v ok=%v", row.Revision, ok)
	}

	// Тот же revision → идемпотентно, OnPlan не вызывается повторно.
	if err := a.fetchOnce(ctx); err != nil {
		t.Fatalf("fetch A again: %v", err)
	}
	if len(applied) != 1 {
		t.Fatalf("idempotency broken: %v", applied)
	}

	// Новый revision → применяется.
	bundle = bundleJSON("p5", "revB", "Asia/Almaty", serverUTC, true)
	if err := a.fetchOnce(ctx); err != nil {
		t.Fatalf("fetch B: %v", err)
	}
	if len(applied) != 2 || applied[1] != "revB" {
		t.Fatalf("OnPlan after B: %v", applied)
	}
	if row, _, _ := st.GetHubPlan(); row.Revision != "revB" {
		t.Fatalf("persisted after B: %s", row.Revision)
	}
}

func TestBadBundleRejectedKeepsCurrent(t *testing.T) {
	st := newStore(t)
	serverUTC := time.Now().UTC().Format(time.RFC3339)
	good := bundleJSON("p5", "revA", "UTC", serverUTC, true)
	bundle := good
	srv := fakeHub(t, &bundle, serverUTC, "UTC")
	a := newAgent(t, st, srv.URL)
	ctx := context.Background()

	if err := a.fetchOnce(ctx); err != nil {
		t.Fatalf("fetch good: %v", err)
	}

	// Битый бандл: слот ссылается на sha, которого нет в манифесте.
	bad := map[string]any{
		"playerId": "p5", "revision": "revBAD", "horizonDays": 8,
		"serverTime": map[string]any{"utc": serverUTC, "tz": "UTC"},
		"media":      []map[string]any{},
		"days":       []map[string]any{},
	}
	for i := 0; i < 8; i++ {
		items := []map[string]any{}
		if i == 0 {
			items = []map[string]any{{"assetSha": "sha-missing", "durSec": 10}}
		}
		bad["days"] = append(bad["days"].([]map[string]any), map[string]any{
			"date": fmt.Sprintf("2026-07-%02d", 7+i), "playlist": map[string]any{"id": "hub-ad", "loop": true, "items": items},
		})
	}
	bundle, _ = json.Marshal(bad)

	if err := a.fetchOnce(ctx); err == nil {
		t.Fatal("expected error on bad bundle")
	}
	// Текущий план и БД не тронуты.
	if cur, _ := a.CurrentPlan(); cur.Revision != "revA" {
		t.Fatalf("current changed after bad bundle: %s", cur.Revision)
	}
	if row, _, _ := st.GetHubPlan(); row.Revision != "revA" {
		t.Fatalf("persisted changed after bad bundle: %s", row.Revision)
	}
}

func TestPlayerIDMismatchRejected(t *testing.T) {
	st := newStore(t)
	serverUTC := time.Now().UTC().Format(time.RFC3339)
	bundle := bundleJSON("other", "revX", "UTC", serverUTC, true)
	srv := fakeHub(t, &bundle, serverUTC, "UTC")
	a := newAgent(t, st, srv.URL)
	if err := a.fetchOnce(context.Background()); err == nil {
		t.Fatal("expected playerId mismatch error")
	}
}

func TestBootstrapEmitsStoredPlan(t *testing.T) {
	st := newStore(t)
	serverUTC := time.Now().UTC().Format(time.RFC3339)
	bundle := bundleJSON("p5", "revA", "Asia/Almaty", serverUTC, true)
	srv := fakeHub(t, &bundle, serverUTC, "Asia/Almaty")

	// Первый агент забирает и персистит план.
	a1 := newAgent(t, st, srv.URL)
	if err := a1.fetchOnce(context.Background()); err != nil {
		t.Fatalf("fetch: %v", err)
	}

	// Новый агент на той же БД: bootstrap эмитит план из БД без сети.
	a2 := newAgent(t, st, srv.URL)
	var applied []string
	a2.OnPlan(func(p Plan) { applied = append(applied, p.Revision) })
	a2.bootstrap()
	if len(applied) != 1 || applied[0] != "revA" {
		t.Fatalf("bootstrap emit: %v", applied)
	}
	if cur, ok := a2.CurrentPlan(); !ok || cur.Revision != "revA" {
		t.Fatalf("current after bootstrap: %+v ok=%v", cur.Revision, ok)
	}
}

func TestBootstrapNoPlanNoEmit(t *testing.T) {
	st := newStore(t)
	a := newAgent(t, st, "http://unused")
	called := false
	a.OnPlan(func(Plan) { called = true })
	a.bootstrap() // плана нет — не паникуем, хук не зовём
	if called {
		t.Fatal("OnPlan must not fire without stored plan")
	}
}

func TestOffsetTracksHubTime(t *testing.T) {
	st := newStore(t)
	// Время hub на час впереди локального.
	serverUTC := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	bundle := bundleJSON("p5", "revA", "Asia/Almaty", serverUTC, true)
	srv := fakeHub(t, &bundle, serverUTC, "Asia/Almaty")
	a := newAgent(t, st, srv.URL)
	if err := a.fetchOnce(context.Background()); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	// HubNow ≈ локальное + 1ч (в пределах пары секунд).
	diff := a.HubNow().Sub(time.Now())
	if diff < 59*time.Minute || diff > 61*time.Minute {
		t.Fatalf("offset not tracking hub time: diff=%v", diff)
	}
	// HubToday считается в TZ парка (Asia/Almaty = UTC+5..6).
	if a.HubToday() == "" {
		t.Fatal("HubToday empty")
	}
}
