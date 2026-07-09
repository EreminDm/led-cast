package hubreport

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"ledcast/internal/hubagent"
	"ledcast/internal/mediasync"
)

// --- фейковые источники ---

type fakePlan struct {
	plan hubagent.Plan
	ok   bool
}

func (f fakePlan) CurrentPlan() (hubagent.Plan, bool) { return f.plan, f.ok }
func (f fakePlan) HubNow() time.Time                  { return time.Unix(1783440896, 0).UTC() }
func (f fakePlan) FetchedAt() string                  { return "2026-07-07T18:30:00Z" }
func (f fakePlan) Version() string                    { return "dev" }
func (f fakePlan) Mode() string                       { return "pull" }

type fakeMedia struct {
	r, t   int
	status mediasync.WindowStatus
}

func (f fakeMedia) MediaReady() (int, int) { return f.r, f.t }
func (f fakeMedia) WindowStatus() mediasync.WindowStatus {
	ws := f.status
	if ws.Ready == 0 && ws.Total == 0 {
		ws.Ready, ws.Total = f.r, f.t // дефолт — из r/t, если статус не задан явно
	}
	return ws
}

type fakePlay struct {
	date, pl string
	items    int
	active   bool
}

func (f fakePlay) Playing() (string, string, int, bool) { return f.date, f.pl, f.items, f.active }

type fakeHealth struct{}

func (fakeHealth) DiskFreeBytes() int64 { return 1288490188 }
func (fakeHealth) TransfersActive() int { return 2 }

// captureHub — фейковый hub, копящий полученные репорты; статус настраиваемый.
type captureHub struct {
	mu     sync.Mutex
	got    []Report
	status int
	srv    *httptest.Server
}

func newCaptureHub(t *testing.T) *captureHub {
	h := &captureHub{status: 200}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/players/p5/report", func(w http.ResponseWriter, r *http.Request) {
		var rep Report
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &rep)
		h.mu.Lock()
		st := h.status
		if st >= 200 && st < 300 {
			h.got = append(h.got, rep) // копим только успешно принятые
		}
		h.mu.Unlock()
		w.WriteHeader(st)
	})
	h.srv = httptest.NewServer(mux)
	t.Cleanup(h.srv.Close)
	return h
}

func (h *captureHub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.got)
}
func (h *captureHub) last() (Report, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.got) == 0 {
		return Report{}, false
	}
	return h.got[len(h.got)-1], true
}
func (h *captureHub) setStatus(s int) {
	h.mu.Lock()
	h.status = s
	h.mu.Unlock()
}

func newReporter(hubURL string, every time.Duration) *Reporter {
	return New(Config{
		HubURL: hubURL, PlayerID: "p5", Every: every,
		Plan:   fakePlan{plan: hubagent.Plan{Revision: "revA", HorizonDays: 8}, ok: true},
		Media:  fakeMedia{r: 3, t: 3},
		Play:   fakePlay{date: "2026-07-07", pl: "hub-ad", items: 2, active: true},
		Health: fakeHealth{},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

func TestBuildReportSnapshot(t *testing.T) {
	rep := newReporter("http://unused", 0).buildReport()
	if rep.PlayerID != "p5" || rep.Agent.Version != "dev" || rep.Agent.Mode != "pull" {
		t.Fatalf("head: %+v", rep)
	}
	if rep.Plan.AppliedRevision != "revA" || rep.Plan.HorizonDays != 8 || rep.Plan.FetchedAt == "" {
		t.Fatalf("plan: %+v", rep.Plan)
	}
	if rep.Playing.Date != "2026-07-07" || rep.Playing.PlaylistID != "hub-ad" || rep.Playing.Items != 2 || !rep.Playing.Active {
		t.Fatalf("playing: %+v", rep.Playing)
	}
	if rep.Media.Ready != 3 || rep.Media.Total != 3 {
		t.Fatalf("media: %+v", rep.Media)
	}
	if !rep.Health.Online || rep.Health.DiskFreeBytes != 1288490188 || rep.Health.TransfersActive != 2 {
		t.Fatalf("health: %+v", rep.Health)
	}
	if rep.At == "" || rep.HubNow == "" {
		t.Fatalf("timestamps: %+v", rep)
	}
}

func TestPostDeliversAndErrors(t *testing.T) {
	h := newCaptureHub(t)
	r := newReporter(h.srv.URL, 0)

	if err := r.post(context.Background(), r.buildReport()); err != nil {
		t.Fatalf("post 200: %v", err)
	}
	if h.count() != 1 {
		t.Fatalf("want 1 captured, got %d", h.count())
	}
	rep, _ := h.last()
	if rep.Plan.AppliedRevision != "revA" {
		t.Fatalf("captured revision: %s", rep.Plan.AppliedRevision)
	}

	// 5xx → post возвращает ошибку (send её проглатывает, но post сигналит).
	h.setStatus(503)
	if err := r.post(context.Background(), r.buildReport()); err == nil {
		t.Fatal("expected error on 503")
	}
}

func TestRunAckCoalesce(t *testing.T) {
	h := newCaptureHub(t)
	r := newReporter(h.srv.URL, 10*time.Second) // heartbeat не мешает в окне теста
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.Run(ctx)

	// Пачка Notify в коротком окне → один POST (коалесинг).
	r.Notify()
	r.Notify()
	r.Notify()
	waitCount(t, h, 1, 2*time.Second)
	time.Sleep(300 * time.Millisecond) // убедиться, что второго POST не прилетело
	if n := h.count(); n != 1 {
		t.Fatalf("coalesced ack: want 1, got %d", n)
	}
	cancel()
}

func TestRunHeartbeat(t *testing.T) {
	h := newCaptureHub(t)
	r := newReporter(h.srv.URL, 120*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.Run(ctx)
	// Без Notify репорты идут по heartbeat-таймеру.
	waitCount(t, h, 2, 2*time.Second)
	cancel()
}

func TestRunResilientToHubDown(t *testing.T) {
	h := newCaptureHub(t)
	h.setStatus(500)
	r := newReporter(h.srv.URL, 100*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.Run(ctx)

	r.Notify()
	time.Sleep(600 * time.Millisecond) // несколько тиков против 500 — не паникуем
	// hub восстановился → следующий репорт доходит.
	before := h.count()
	h.setStatus(200)
	waitCount(t, h, before+1, 2*time.Second)
	cancel()
}

func waitCount(t *testing.T, h *captureHub, want int, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if h.count() >= want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d reports, got %d", want, h.count())
}
