package weather

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// mockProvider — управляемый провайдер для тестов сервиса (§6).
type mockProvider struct {
	mu       sync.Mutex
	temp     float64
	obs      time.Time
	geoCalls int
	curCalls int
	fail     bool
}

func (m *mockProvider) Geocode(_ context.Context, _ string) (float64, float64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.geoCalls++
	if m.fail {
		return 0, 0, errors.New("down")
	}
	return 43.2, 76.9, nil
}
func (m *mockProvider) Current(_ context.Context, _, _ float64) (float64, time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.curCalls++
	if m.fail {
		return 0, time.Time{}, errors.New("down")
	}
	return m.temp, m.obs, nil
}

func TestCurrentCachesWithinTTL(t *testing.T) {
	now := time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC)
	m := &mockProvider{temp: 24.5, obs: now.Add(-10 * time.Minute)}
	svc := New(Config{Provider: m, Refresh: 15 * time.Minute, Now: func() time.Time { return now }})

	r1, err := svc.Current(context.Background(), "Almaty")
	if err != nil || r1.TempC != 24.5 || r1.Stale {
		t.Fatalf("first: %+v err=%v", r1, err)
	}
	// Второй вызов в пределах TTL → кэш, без нового обращения к провайдеру.
	r2, _ := svc.Current(context.Background(), "almaty ") // другой регистр/пробел → тот же ключ
	if r2.TempC != 24.5 {
		t.Fatalf("cache miss: %+v", r2)
	}
	if m.curCalls != 1 || m.geoCalls != 1 {
		t.Fatalf("expected 1 geocode + 1 current, got geo=%d cur=%d", m.geoCalls, m.curCalls)
	}
}

func TestCurrentStaleOnProviderDown(t *testing.T) {
	base := time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC)
	cur := base
	m := &mockProvider{temp: 20, obs: base}
	svc := New(Config{Provider: m, Refresh: time.Minute, Now: func() time.Time { return cur }})

	if _, err := svc.Current(context.Background(), "Almaty"); err != nil {
		t.Fatal(err)
	}
	// TTL истёк + провайдер лёг → отдаём последнее известное со stale:true.
	cur = base.Add(5 * time.Minute)
	m.mu.Lock()
	m.fail = true
	m.mu.Unlock()
	r, err := svc.Current(context.Background(), "Almaty")
	if err != nil {
		t.Fatalf("должны отдать кэш, а не ошибку: %v", err)
	}
	if !r.Stale || r.TempC != 20 {
		t.Fatalf("expected stale last-known 20, got %+v", r)
	}
}

func TestCurrentErrorNoCache(t *testing.T) {
	m := &mockProvider{fail: true}
	svc := New(Config{Provider: m, Refresh: time.Minute})
	if _, err := svc.Current(context.Background(), "Nowhere"); err == nil {
		t.Fatal("ожидали ошибку при недоступном провайдере без кэша")
	}
}

func TestHandlerCurrentAndHealth(t *testing.T) {
	now := time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC)
	m := &mockProvider{temp: 27.3, obs: now}
	svc := New(Config{Provider: m, Source: "open-meteo", Refresh: time.Minute, Now: func() time.Time { return now }})
	h := svc.Handler()

	// healthz
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("healthz: %d", rr.Code)
	}

	// current
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/v1/current?city=Almaty", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("current: %d %s", rr.Code, rr.Body)
	}
	var rd Reading
	if err := json.Unmarshal(rr.Body.Bytes(), &rd); err != nil {
		t.Fatal(err)
	}
	if rd.TempC != 27.3 || rd.Source != "open-meteo" || rd.City != "Almaty" || rd.Stale {
		t.Fatalf("reading: %+v", rd)
	}

	// пустой city → 400
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/v1/current", nil))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("empty city: %d", rr.Code)
	}
}
