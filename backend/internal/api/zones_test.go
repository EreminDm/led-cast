package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"ledcast/internal/state"
	"ledcast/internal/store"
	"ledcast/internal/ws"
)

// testServer поднимает полный Router поверх временной БД с seed-композицией.
func testServer(t *testing.T) *httptest.Server {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("store open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.Seed(filepath.Join(dir, "media")); err != nil {
		t.Fatalf("seed: %v", err)
	}
	st, err := state.New(db)
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := ws.NewHub(st, logger)
	srv := httptest.NewServer(Router(Deps{
		Version: "test", Store: db, State: st, Hub: hub, MediaDir: filepath.Join(dir, "media"),
	}))
	t.Cleanup(srv.Close)
	return srv
}

func req(t *testing.T, srv *httptest.Server, method, path, body string) (int, []byte) {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = bytes.NewBufferString(body)
	}
	rq, _ := http.NewRequest(method, srv.URL+path, r)
	if body != "" {
		rq.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(rq)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func zonesByID(t *testing.T, srv *httptest.Server) map[string]zoneView {
	t.Helper()
	code, b := req(t, srv, "GET", "/api/zones", "")
	if code != 200 {
		t.Fatalf("GET /api/zones → %d: %s", code, b)
	}
	var zs []zoneView
	if err := json.Unmarshal(b, &zs); err != nil {
		t.Fatalf("decode zones: %v", err)
	}
	m := map[string]zoneView{}
	for _, z := range zs {
		m[z.ZoneID] = z
	}
	return m
}

func TestListZonesSeed(t *testing.T) {
	srv := testServer(t)
	zs := zonesByID(t, srv)
	// seed: zone-ad привязан к pl-ad (готов), zone-info/social — пусто.
	ad, ok := zs["zone-ad"]
	if !ok {
		t.Fatalf("zone-ad not present: %+v", zs)
	}
	if ad.PlaylistID != "pl-ad" || !ad.Active || !ad.Ready {
		t.Fatalf("zone-ad unexpected: %+v", ad)
	}
	if info := zs["zone-info"]; info.Active || info.PlaylistID != "" {
		t.Fatalf("zone-info should be inactive: %+v", info)
	}
}

func TestActivateHappyPath(t *testing.T) {
	srv := testServer(t)
	code, b := req(t, srv, "POST", "/api/zones/zone-info/activate", `{"playlistId":"pl-ad"}`)
	if code != 200 {
		t.Fatalf("activate → %d: %s", code, b)
	}
	if got := zonesByID(t, srv)["zone-info"]; !got.Active || got.PlaylistID != "pl-ad" {
		t.Fatalf("zone-info not activated: %+v", got)
	}
}

func TestActivateMissingZone(t *testing.T) {
	srv := testServer(t)
	code, _ := req(t, srv, "POST", "/api/zones/nope/activate", `{"playlistId":"pl-ad"}`)
	if code != 404 {
		t.Fatalf("expected 404 for missing zone, got %d", code)
	}
}

func TestActivateMissingPlaylist(t *testing.T) {
	srv := testServer(t)
	code, b := req(t, srv, "POST", "/api/zones/zone-info/activate", `{"playlistId":"ghost"}`)
	if code != 404 {
		t.Fatalf("expected 404 for missing playlist, got %d: %s", code, b)
	}
}

func TestActivateGateMissingAssets(t *testing.T) {
	srv := testServer(t)
	// создаём черновик с несуществующим ассетом (allowMissing), затем пробуем активировать
	code, b := req(t, srv, "POST", "/api/playlists?allowMissing=true",
		`{"id":"draft","loop":true,"items":[{"assetId":"ghost-1","durSec":5,"fit":"cover"}]}`)
	if code != 200 {
		t.Fatalf("save draft → %d: %s", code, b)
	}
	code, b = req(t, srv, "POST", "/api/zones/zone-info/activate", `{"playlistId":"draft"}`)
	if code != 409 {
		t.Fatalf("expected 409 gate, got %d: %s", code, b)
	}
	var e struct {
		Code          string   `json:"code"`
		MissingAssets []string `json:"missingAssets"`
	}
	json.Unmarshal(b, &e)
	if e.Code != "MISSING_ASSETS" || len(e.MissingAssets) != 1 || e.MissingAssets[0] != "ghost-1" {
		t.Fatalf("unexpected gate body: %s", b)
	}
	// зона не должна измениться
	if zonesByID(t, srv)["zone-info"].Active {
		t.Fatalf("zone-info changed despite gate rejection")
	}
}

func TestDeactivate(t *testing.T) {
	srv := testServer(t)
	code, b := req(t, srv, "POST", "/api/zones/zone-ad/deactivate", "")
	if code != 200 {
		t.Fatalf("deactivate → %d: %s", code, b)
	}
	if zonesByID(t, srv)["zone-ad"].Active {
		t.Fatalf("zone-ad still active after deactivate")
	}
	// идемпотентно
	code, _ = req(t, srv, "POST", "/api/zones/zone-ad/deactivate", "")
	if code != 200 {
		t.Fatalf("second deactivate → %d", code)
	}
}

func TestLegacyPutGated(t *testing.T) {
	srv := testServer(t)
	req(t, srv, "POST", "/api/playlists?allowMissing=true",
		`{"id":"draft","loop":true,"items":[{"assetId":"ghost-1"}]}`)
	code, b := req(t, srv, "PUT", "/api/zones/zone-info/playlist", `{"playlistId":"draft"}`)
	if code != 409 {
		t.Fatalf("legacy PUT expected 409 gate, got %d: %s", code, b)
	}
}
