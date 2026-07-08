package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ledcasthub/internal/hubclock"
	"ledcasthub/internal/model"
	"ledcasthub/internal/store"
)

// newSecServer поднимает Router с переданными Deps (Store/Clock подставляются).
func newSecServer(t *testing.T, d Deps) (http.Handler, *store.Store, *hubclock.Clock) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	cfg, _ := st.GetSettings()
	clk, _ := hubclock.New(cfg.TZ, cfg.ClockOffsetSec)
	d.Store = st
	d.Clock = clk
	return Router(d), st, clk
}

func mustSave(t *testing.T, st *store.Store, p model.Player) {
	t.Helper()
	if err := st.SavePlayer(p); err != nil {
		t.Fatal(err)
	}
}

// TestPlayerAuthGate — per-player токен на /plan и /report (spec_7.9 §3.2):
// нет токена → 401, чужой → 403, свой → 2xx.
func TestPlayerAuthGate(t *testing.T) {
	h, st, _ := newSecServer(t, Deps{APIToken: "admin", ReportMin: time.Nanosecond})
	mustSave(t, st, model.Player{ID: "p5", Name: "p5", Mode: model.PlayerModePull, AdSlots: 14, PullToken: "secret5"})

	rep := reportJSON("revA", "2026-07-07", true)
	cases := []struct {
		name, method, path, token string
		want                      int
	}{
		{"plan no token → 401", "GET", "/api/players/p5/plan", "", 401},
		{"plan wrong token → 403", "GET", "/api/players/p5/plan", "nope", 403},
		{"plan own token → 200", "GET", "/api/players/p5/plan", "secret5", 200},
		{"report no token → 401", "POST", "/api/players/p5/report", "", 401},
		{"report wrong token → 403", "POST", "/api/players/p5/report", "nope", 403},
		{"report own token → 200", "POST", "/api/players/p5/report", "secret5", 200},
	}
	for _, c := range cases {
		body := ""
		if c.method == "POST" {
			body = rep
		}
		if w := do(t, h, c.method, c.path, c.token, body); w.Code != c.want {
			t.Errorf("%s: want %d, got %d (%s)", c.name, c.want, w.Code, w.Body)
		}
	}
	// Админский токен не открывает плеерные эндпоинты: у плеера прав на /api нет,
	// а у админа нет прав играть плеером (токены разъединены).
	if w := do(t, h, "GET", "/api/players/p5/plan", "admin", ""); w.Code != 403 {
		t.Errorf("admin token on /plan: want 403, got %d", w.Code)
	}
}

// TestRotateTokenInvalidatesOld — ротация выдаёт новый токен, старый мёртв (§3.1).
func TestRotateTokenInvalidatesOld(t *testing.T) {
	h, st, _ := newSecServer(t, Deps{APIToken: "admin"})
	mustSave(t, st, model.Player{ID: "p5", Name: "p5", Mode: model.PlayerModePull, AdSlots: 14, PullToken: "old"})

	// Старый токен работает.
	if w := do(t, h, "GET", "/api/players/p5/plan", "old", ""); w.Code != 200 {
		t.Fatalf("old token before rotate: %d", w.Code)
	}
	// Ротация (под админ-токеном) → новый токен в бандле.
	w := do(t, h, "POST", "/api/players/p5/rotate-token", "admin", "")
	if w.Code != 200 {
		t.Fatalf("rotate: %d %s", w.Code, w.Body)
	}
	var b provisionBundle
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	if b.PullToken == "" || b.PullToken == "old" {
		t.Fatalf("rotate must issue a fresh token, got %q", b.PullToken)
	}
	// Старый токен мёртв, новый живой.
	if w := do(t, h, "GET", "/api/players/p5/plan", "old", ""); w.Code != 403 {
		t.Errorf("old token after rotate: want 403, got %d", w.Code)
	}
	if w := do(t, h, "GET", "/api/players/p5/plan", b.PullToken, ""); w.Code != 200 {
		t.Errorf("new token after rotate: want 200, got %d", w.Code)
	}
	// Ротация без админ-токена → 401 (requireAdmin, секреты под токеном на любой метод).
	if w := do(t, h, "POST", "/api/players/p5/rotate-token", "", ""); w.Code != 401 {
		t.Errorf("rotate without admin token: want 401, got %d", w.Code)
	}
}

// TestProvisionBundle — /provision отдаёт конфиг-бандл с секретами под админ-токеном (§4.1).
func TestProvisionBundle(t *testing.T) {
	credsDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(credsDir, "p5.creds"), []byte("-----NATS USER JWT-----\nxxx\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h, st, _ := newSecServer(t, Deps{
		APIToken:      "admin",
		NATSPublicURL: "tls://nats.example.com:4222",
		NATSCredsDir:  credsDir,
	})
	mustSave(t, st, model.Player{ID: "p5", Name: "p5", Mode: model.PlayerModePull, AdSlots: 14, PullToken: "secret5"})
	mustSave(t, st, model.Player{ID: "push1", Name: "push1", Mode: model.PlayerModePush, AdSlots: 14})
	// publicBaseUrl из настроек попадает в бандл как hubUrl.
	if err := st.SetSettings(model.Settings{TZ: model.DefaultTZ, PublicBaseURL: "https://hub.example.com", PlanHorizonDays: 8}); err != nil {
		t.Fatal(err)
	}

	// Без админ-токена → 401 даже на GET (requireAdmin).
	if w := do(t, h, "GET", "/api/players/p5/provision", "", ""); w.Code != 401 {
		t.Fatalf("provision without admin token: want 401, got %d", w.Code)
	}
	w := do(t, h, "GET", "/api/players/p5/provision", "admin", "")
	if w.Code != 200 {
		t.Fatalf("provision: %d %s", w.Code, w.Body)
	}
	var b provisionBundle
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	if b.HubURL != "https://hub.example.com" || b.PullToken != "secret5" ||
		b.NATSURL != "tls://nats.example.com:4222" || b.Subject != "ledcast.pl.p5" || b.NATSCreds == "" {
		t.Fatalf("provision bundle incomplete: %+v", b)
	}
	// push-плеер → 409 NOT_PULL (провижн только для pull).
	if w := do(t, h, "GET", "/api/players/push1/provision", "admin", ""); w.Code != 409 {
		t.Errorf("provision push: want 409, got %d", w.Code)
	}
}

// TestMediaAuth — /media гейт (spec_7.9 §3.3): media-token или pull-токен парка;
// анонимный → 401. Без --media-token открыт.
func TestMediaAuth(t *testing.T) {
	mediaDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(mediaDir, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mediaDir, "lib", "a1.mp4"), []byte("FAKEMP4"), 0o644); err != nil {
		t.Fatal(err)
	}

	// С media-token: гейт активен.
	h, st, _ := newSecServer(t, Deps{MediaDir: mediaDir, MediaToken: "mtok"})
	mustSave(t, st, model.Player{ID: "p5", Name: "p5", Mode: model.PlayerModePull, AdSlots: 14, PullToken: "secret5"})

	if w := do(t, h, "GET", "/media/lib/a1.mp4", "", ""); w.Code != 401 {
		t.Errorf("anon media: want 401, got %d", w.Code)
	}
	if w := do(t, h, "GET", "/media/lib/a1.mp4", "wrong", ""); w.Code != 401 {
		t.Errorf("bad media token: want 401, got %d", w.Code)
	}
	if w := do(t, h, "GET", "/media/lib/a1.mp4", "mtok", ""); w.Code != 200 {
		t.Errorf("media-token: want 200, got %d", w.Code)
	}
	if w := do(t, h, "GET", "/media/lib/a1.mp4", "secret5", ""); w.Code != 200 {
		t.Errorf("fleet pull-token: want 200, got %d", w.Code)
	}

	// Без media-token: /media открыт (dev/доверенная сеть, превью admin).
	h2, _, _ := newSecServer(t, Deps{MediaDir: mediaDir})
	if w := do(t, h2, "GET", "/media/lib/a1.mp4", "", ""); w.Code != 200 {
		t.Errorf("open media (no token): want 200, got %d", w.Code)
	}
}

// TestReportRateLimit — мягкий rate-cap на /report (spec_7.9 §5): второй репорт в
// окне → 429 + Retry-After.
func TestReportRateLimit(t *testing.T) {
	h, st, _ := newSecServer(t, Deps{ReportMin: time.Hour})
	mustSave(t, st, model.Player{ID: "p5", Name: "p5", Mode: model.PlayerModePull, AdSlots: 14, PullToken: "secret5"})

	rep := reportJSON("revA", "2026-07-07", true)
	if w := do(t, h, "POST", "/api/players/p5/report", "secret5", rep); w.Code != 200 {
		t.Fatalf("first report: %d %s", w.Code, w.Body)
	}
	w := do(t, h, "POST", "/api/players/p5/report", "secret5", rep)
	if w.Code != 429 {
		t.Fatalf("second report within window: want 429, got %d", w.Code)
	}
	if w.Header().Get("Retry-After") == "" {
		t.Errorf("429 must carry Retry-After")
	}
}

// TestPlanETag — план отдаёт ETag=revision; If-None-Match → 304 (spec_7.9 §5).
func TestPlanETag(t *testing.T) {
	h, st, _ := newSecServer(t, Deps{})
	mustSave(t, st, model.Player{ID: "p5", Name: "p5", Mode: model.PlayerModePull, AdSlots: 14, PullToken: "secret5"})

	w := do(t, h, "GET", "/api/players/p5/plan", "secret5", "")
	if w.Code != 200 {
		t.Fatalf("plan: %d", w.Code)
	}
	etag := w.Header().Get("ETag")
	if etag == "" {
		t.Fatal("plan must set ETag")
	}
	// Повтор с If-None-Match → 304 без тела.
	req := httptest.NewRequest("GET", "/api/players/p5/plan", nil)
	req.Header.Set("Authorization", "Bearer secret5")
	req.Header.Set("If-None-Match", etag)
	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, req)
	if w2.Code != 304 {
		t.Fatalf("If-None-Match: want 304, got %d", w2.Code)
	}
	if w2.Body.Len() != 0 {
		t.Errorf("304 must have empty body, got %d bytes", w2.Body.Len())
	}
}
