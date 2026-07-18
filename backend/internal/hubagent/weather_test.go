package hubagent

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// planWithTempWidget — минимальный план с температурным виджетом на версии базы.
func planWithTempWidget(citySource, fixedCity string) Plan {
	return Plan{
		PlayerID: "p5",
		Days: []PlanDay{{
			Date: "2026-07-18",
			Playlist: PlanPlaylist{Items: []PlanItem{{
				AssetSha: "shaBase",
				BaseVersions: []PlanBaseVersion{{AssetSha: "shaBase", Widget: &PlanWidget{
					Type: "temperature",
					Temperature: &PlanTemperatureWidget{
						CitySource: citySource, FixedCity: fixedCity, StaleAfterMin: 60,
						Thresholds: []PlanTempThreshold{{AtOrAboveC: 20, AssetSha: "shaWarm"}},
					},
				}}},
			}}},
		}},
	}
}

func TestPollWeatherScreenCity(t *testing.T) {
	st := newStore(t)
	var gotCity string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/weather") {
			http.NotFound(w, r)
			return
		}
		gotCity = r.URL.Query().Get("city") // пусто → город экрана
		_, _ = w.Write([]byte(`{"city":"Almaty","tempC":24.5,"observedAt":"2026-07-18T12:00:00Z","stale":false}`))
	}))
	defer srv.Close()

	a := New(Config{HubURL: srv.URL, PlayerID: "p5"}, st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	a.apply(planWithTempWidget("screen", ""), "now")
	a.pollWeather(context.Background())

	if gotCity != "" {
		t.Fatalf("screen widget должен запрашивать без city, got %q", gotCity)
	}
	rs := a.Weather()
	if len(rs) != 1 || !rs[0].Screen || rs[0].TempC != 24.5 || rs[0].City != "Almaty" {
		t.Fatalf("weather readings: %+v", rs)
	}
}

func TestPollWeatherFixedCity(t *testing.T) {
	st := newStore(t)
	var gotCity string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCity = r.URL.Query().Get("city")
		_, _ = w.Write([]byte(`{"city":"` + gotCity + `","tempC":31,"observedAt":"2026-07-18T12:00:00Z","stale":false}`))
	}))
	defer srv.Close()

	a := New(Config{HubURL: srv.URL, PlayerID: "p5"}, st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	a.apply(planWithTempWidget("fixed", "Shymkent"), "now")
	a.pollWeather(context.Background())

	if gotCity != "Shymkent" {
		t.Fatalf("fixed widget должен запрашивать город %q, got %q", "Shymkent", gotCity)
	}
	rs := a.Weather()
	if len(rs) != 1 || rs[0].Screen || rs[0].City != "Shymkent" || rs[0].TempC != 31 {
		t.Fatalf("weather readings: %+v", rs)
	}
}

func TestPollWeatherNoTempWidgetClears(t *testing.T) {
	st := newStore(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"city":"X","tempC":10,"observedAt":"2026-07-18T12:00:00Z","stale":false}`))
	}))
	defer srv.Close()

	a := New(Config{HubURL: srv.URL, PlayerID: "p5"}, st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	// План без температурного виджета → опрашивать нечего, кэш пуст.
	a.apply(Plan{PlayerID: "p5", Days: []PlanDay{{Date: "2026-07-18", Playlist: PlanPlaylist{Items: []PlanItem{{AssetSha: "x"}}}}}}, "now")
	a.pollWeather(context.Background())
	if len(a.Weather()) != 0 {
		t.Fatalf("без температурного виджета кэш должен быть пуст: %+v", a.Weather())
	}
}
