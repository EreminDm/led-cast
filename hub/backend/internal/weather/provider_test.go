package weather

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOpenMeteoGeocodeAndCurrent(t *testing.T) {
	geo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("name") == "" {
			t.Error("geocode without name")
		}
		_, _ = w.Write([]byte(`{"results":[{"latitude":43.25,"longitude":76.95}]}`))
	}))
	defer geo.Close()
	fcst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("current") != "temperature_2m" {
			t.Errorf("current param: %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{"current":{"time":"2026-07-18T12:00","temperature_2m":24.5}}`))
	}))
	defer fcst.Close()

	o := &OpenMeteo{HTTP: geo.Client(), BaseGeo: geo.URL, BaseFcst: fcst.URL}
	lat, lon, err := o.Geocode(context.Background(), "Алматы")
	if err != nil || lat != 43.25 || lon != 76.95 {
		t.Fatalf("geocode: %v %v %v", lat, lon, err)
	}
	temp, obs, err := o.Current(context.Background(), lat, lon)
	if err != nil || temp != 24.5 {
		t.Fatalf("current: %v %v", temp, err)
	}
	if obs.Hour() != 12 || obs.Year() != 2026 {
		t.Fatalf("observedAt parse: %v", obs)
	}
}

func TestOpenMeteoGeocodeNotFound(t *testing.T) {
	geo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer geo.Close()
	o := &OpenMeteo{HTTP: geo.Client(), BaseGeo: geo.URL}
	if _, _, err := o.Geocode(context.Background(), "Атлантида"); err == nil {
		t.Fatal("ожидали ошибку для несуществующего города")
	}
}
