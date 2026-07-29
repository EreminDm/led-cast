package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
	d.Clock = clk
	seedAdminSession(t, st)
	seedRoles(t, st)
	return Router(withAuth(st, d)), st, clk
}

func mustSave(t *testing.T, st *store.Store, p model.Player) {
	t.Helper()
	if err := scopedOf(st).SavePlayer(p); err != nil {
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
	// Ротация оператором → 403: секреты экрана отделены от операционки по роли,
	// а не отдельным токеном (spec_18 §8).
	if w := doSess(t, h, "POST", "/api/players/p5/rotate-token", testOperatorTok, ""); w.Code != 403 {
		t.Errorf("ротация оператором: want 403, got %d", w.Code)
	}
	if w := doSess(t, h, "POST", "/api/players/p5/rotate-token", "", ""); w.Code != 401 {
		t.Errorf("ротация без сессии: want 401, got %d", w.Code)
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

	// Оператору провижн-бандл недоступен: он отдаёт pull-токен, NATS-креды и
	// лицензионный ключ (spec_18 §8).
	if w := doSess(t, h, "GET", "/api/players/p5/provision", testOperatorTok, ""); w.Code != 403 {
		t.Fatalf("provision оператором: want 403, got %d", w.Code)
	}
	if w := doSess(t, h, "GET", "/api/players/p5/provision", "", ""); w.Code != 401 {
		t.Fatalf("provision без сессии: want 401, got %d", w.Code)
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
		b.NATSURL != "tls://nats.example.com:4222" || b.NATSCreds == "" ||
		!strings.HasSuffix(b.Subject, ".pl.p5") || !strings.HasPrefix(b.Subject, "ledcast.t_") {
		t.Fatalf("provision bundle incomplete: %+v", b)
	}
	// push-плеер → 409 NOT_PULL (провижн только для pull).
	if w := do(t, h, "GET", "/api/players/push1/provision", "admin", ""); w.Code != 409 {
		t.Errorf("provision push: want 409, got %d", w.Code)
	}
}

// TestMediaAuth — гейт /media (spec_7.9 §3.3, spec_18 §7.4).
//
// Правило изменилось: раньше подходил pull-токен ЛЮБОГО плеера парка («свой
// среди парка»), теперь предъявитель обязан принадлежать тому же клиенту, что
// и файл. Чужой файл отвечает 404, а не 403.
func TestMediaAuth(t *testing.T) {
	mediaDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(mediaDir, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a1.mp4", "b1.mp4"} {
		if err := os.WriteFile(filepath.Join(mediaDir, "lib", name), []byte("FAKEMP4"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	h, st, _ := newSecServer(t, Deps{MediaDir: mediaDir, MediaToken: "mtok"})
	mustSave(t, st, model.Player{ID: "p5", Name: "p5", Mode: model.PlayerModePull, AdSlots: 14, PullToken: "secret5"})

	// Свой ролик — у клиента этого экрана.
	if err := scopedOf(st).SaveAsset(model.Asset{
		ID: "a1", Kind: "video", Name: "a1.mp4", Path: "lib/a1.mp4",
	}); err != nil {
		t.Fatal(err)
	}
	// Ролик ЧУЖОГО клиента — тот же каталог, другой владелец.
	other := seedOtherTenant(t, st)
	if err := st.For(other).SaveAsset(model.Asset{
		ID: "b1", Kind: "video", Name: "b1.mp4", Path: "lib/b1.mp4",
	}); err != nil {
		t.Fatal(err)
	}

	if w := doSess(t, h, "GET", "/media/lib/a1.mp4", "", ""); w.Code != 401 {
		t.Errorf("анонимно: want 401, got %d", w.Code)
	}
	if w := do(t, h, "GET", "/media/lib/a1.mp4", "wrong", ""); w.Code != 401 {
		t.Errorf("неверный токен: want 401, got %d", w.Code)
	}
	// Владельческий media-token — сквозной доступ к обоим клиентам.
	if w := do(t, h, "GET", "/media/lib/a1.mp4", "mtok", ""); w.Code != 200 {
		t.Errorf("media-token: want 200, got %d", w.Code)
	}
	if w := do(t, h, "GET", "/media/lib/b1.mp4", "mtok", ""); w.Code != 200 {
		t.Errorf("media-token на чужой файл: want 200, got %d", w.Code)
	}
	// pull-токен экрана — только к файлам своего клиента.
	if w := do(t, h, "GET", "/media/lib/a1.mp4", "secret5", ""); w.Code != 200 {
		t.Errorf("свой файл по pull-токену: want 200, got %d", w.Code)
	}
	if w := do(t, h, "GET", "/media/lib/b1.mp4", "secret5", ""); w.Code != 404 {
		t.Errorf("ЧУЖОЙ файл по pull-токену: want 404, got %d — межклиентское чтение открыто", w.Code)
	}
	// Сессия клиента — превью в админке, тоже только своё.
	if w := doSess(t, h, "GET", "/media/lib/a1.mp4", testSessionTok, ""); w.Code != 200 {
		t.Errorf("свой файл по сессии: want 200, got %d", w.Code)
	}
	if w := doSess(t, h, "GET", "/media/lib/b1.mp4", testSessionTok, ""); w.Code != 404 {
		t.Errorf("чужой файл по сессии: want 404, got %d", w.Code)
	}
	// Файл без записи в медиатеке не принадлежит никому → 404.
	if err := os.WriteFile(filepath.Join(mediaDir, "lib", "orphan.mp4"), []byte("X"), 0o644); err != nil {
		t.Fatal(err)
	}
	if w := do(t, h, "GET", "/media/lib/orphan.mp4", "secret5", ""); w.Code != 404 {
		t.Errorf("файл без владельца: want 404, got %d", w.Code)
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

// TestAdminTrailingSlash — /admin отдаёт редирект, а не index.html.
//
// Собранный SPA ссылается на ассеты относительно (base:"./"), поэтому на
// странице БЕЗ слэша браузер ищет их в /assets/… и не находит: приходит
// валидный HTML с кодом 200 и пустым <div id="root">. Белый экран по адресу,
// который набирают руками, — не та вещь, о которой догадываются.
func TestAdminTrailingSlash(t *testing.T) {
	h, _, _ := newSecServer(t, Deps{})

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/admin", nil))
	if rr.Code != http.StatusMovedPermanently {
		t.Fatalf("GET /admin = %d, ждали %d", rr.Code, http.StatusMovedPermanently)
	}
	if loc := rr.Header().Get("Location"); loc != "/admin/" {
		t.Fatalf("Location = %q, ждали /admin/", loc)
	}

	// Со слэшем — сам SPA, и в нём должен быть узел, куда монтируется React.
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/admin/", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /admin/ = %d, ждали 200", rr.Code)
	}
	if !strings.Contains(rr.Body.String(), `id="root"`) {
		t.Fatal("GET /admin/ не отдал оболочку SPA")
	}
}
