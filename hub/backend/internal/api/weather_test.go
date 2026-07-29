package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"ledcasthub/internal/model"
	"ledcasthub/internal/store"
	"ledcasthub/internal/weatherclient"
)

// newWeatherHandler — как newTestHandler, но с weather-клиентом на фейковый сервис.
func newWeatherHandler(t *testing.T, weatherURL string) http.Handler {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := scopedOf(st).SavePlayer(model.Player{ID: "p1", Name: "Экран 1", City: "Almaty", Mode: model.PlayerModePull, AdSlots: 12, PullToken: "tok"}); err != nil {
		t.Fatal(err)
	}
	seedAdminSession(t, st)
	return Router(withAuth(st, Deps{Weather: weatherclient.New(weatherURL)}))
}

// fakeWeather — заглушка weather-сервиса: отдаёт фиксированную t° и эхо города.
func fakeWeather(t *testing.T) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/current" {
			http.NotFound(w, r)
			return
		}
		city := r.URL.Query().Get("city")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"city":"` + city + `","tempC":22.5,"observedAt":"2026-07-18T12:00:00Z","source":"open-meteo","stale":false}`))
	}))
}

func TestAdminWeather(t *testing.T) {
	ws := fakeWeather(t)
	defer ws.Close()
	h := newWeatherHandler(t, ws.URL)

	rr := do(t, h, "GET", "/api/weather?city=Astana", "", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("admin weather: %d %s", rr.Code, rr.Body)
	}
	if !contains(rr.Body.String(), `"tempC":22.5`) || !contains(rr.Body.String(), `"city":"Astana"`) {
		t.Fatalf("body: %s", rr.Body)
	}

	// city обязателен
	if rr := do(t, h, "GET", "/api/weather", "", ""); rr.Code != http.StatusBadRequest {
		t.Fatalf("empty city: %d", rr.Code)
	}
}

func TestPlayerWeatherResolvesScreenCity(t *testing.T) {
	ws := fakeWeather(t)
	defer ws.Close()
	h := newWeatherHandler(t, ws.URL)

	// без токена → 401/403
	if rr := do(t, h, "GET", "/api/players/p1/weather", "", ""); rr.Code == http.StatusOK {
		t.Fatalf("expected auth required, got %d", rr.Code)
	}
	// с pull-токеном → город экрана (Almaty) подставлен автоматически
	rr := do(t, h, "GET", "/api/players/p1/weather", "tok", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("player weather: %d %s", rr.Code, rr.Body)
	}
	if !contains(rr.Body.String(), `"city":"Almaty"`) {
		t.Fatalf("expected screen city Almaty: %s", rr.Body)
	}
	// ?city= override (для citySource=fixed)
	rr = do(t, h, "GET", "/api/players/p1/weather?city=Shymkent", "tok", "")
	if rr.Code != http.StatusOK || !contains(rr.Body.String(), `"city":"Shymkent"`) {
		t.Fatalf("city override: %d %s", rr.Code, rr.Body)
	}
}

func TestWeatherDisabledWhenNoURL(t *testing.T) {
	h := newWeatherHandler(t, "") // weather не сконфигурирован
	if rr := do(t, h, "GET", "/api/weather?city=Almaty", "", ""); rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when disabled, got %d", rr.Code)
	}
}

func contains(s, sub string) bool { return len(s) >= len(sub) && (indexOf(s, sub) >= 0) }
func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
