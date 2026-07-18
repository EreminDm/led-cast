// Package weather — отдельный сервис погоды (spec_14 §6): единственная точка,
// знающая про внешний погодный API. Провайдер спрятан за интерфейсом Provider —
// смена источника (Open-Meteo → AccuWeather/OWM) не трогает модель/план/плеер.
// Хаб ходит сюда по HTTP (WEATHER_URL), сервис наружу не публикуется.
package weather

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Provider — источник погоды за интерфейсом (spec_14 §6). Реализации меняются без
// изменения контракта сервиса; выбор — env WEATHER_PROVIDER.
type Provider interface {
	// Geocode переводит имя города в координаты. Результат стабилен → кэшируется.
	Geocode(ctx context.Context, city string) (lat, lon float64, err error)
	// Current отдаёт текущую t° (°C) в точке и время наблюдения.
	Current(ctx context.Context, lat, lon float64) (tempC float64, observedAt time.Time, err error)
}

// OpenMeteo — провайдер v1 (spec_14 §6): бесплатно, без ключа. Geocode — geocoding
// API, Current — forecast current API (temperature_2m, °C). BaseGeo/BaseFcst
// переопределяются в тестах.
type OpenMeteo struct {
	HTTP     *http.Client
	BaseGeo  string // по умолчанию https://geocoding-api.open-meteo.com/v1/search
	BaseFcst string // по умолчанию https://api.open-meteo.com/v1/forecast
}

// NewOpenMeteo — провайдер с дефолтными эндпоинтами и таймаутом.
func NewOpenMeteo() *OpenMeteo {
	return &OpenMeteo{
		HTTP:     &http.Client{Timeout: 10 * time.Second},
		BaseGeo:  "https://geocoding-api.open-meteo.com/v1/search",
		BaseFcst: "https://api.open-meteo.com/v1/forecast",
	}
}

func (o *OpenMeteo) getJSON(ctx context.Context, u string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("open-meteo %s: status %d", u, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(dst)
}

// Geocode — город → lat/lon через geocoding API (первый результат).
func (o *OpenMeteo) Geocode(ctx context.Context, city string) (float64, float64, error) {
	u := o.BaseGeo + "?" + url.Values{
		"name":     {city},
		"count":    {"1"},
		"format":   {"json"},
		"language": {"ru"},
	}.Encode()
	var body struct {
		Results []struct {
			Latitude  float64 `json:"latitude"`
			Longitude float64 `json:"longitude"`
		} `json:"results"`
	}
	if err := o.getJSON(ctx, u, &body); err != nil {
		return 0, 0, err
	}
	if len(body.Results) == 0 {
		return 0, 0, fmt.Errorf("geocode: город %q не найден", city)
	}
	return body.Results[0].Latitude, body.Results[0].Longitude, nil
}

// Current — текущая t° (°C) в точке через forecast current API.
func (o *OpenMeteo) Current(ctx context.Context, lat, lon float64) (float64, time.Time, error) {
	u := o.BaseFcst + "?" + url.Values{
		"latitude":  {strconv.FormatFloat(lat, 'f', 4, 64)},
		"longitude": {strconv.FormatFloat(lon, 'f', 4, 64)},
		"current":   {"temperature_2m"},
		"timezone":  {"UTC"},
	}.Encode()
	var body struct {
		Current struct {
			Time          string  `json:"time"`
			Temperature2m float64 `json:"temperature_2m"`
		} `json:"current"`
	}
	if err := o.getJSON(ctx, u, &body); err != nil {
		return 0, time.Time{}, err
	}
	// Open-Meteo отдаёт время без зоны при timezone=UTC (формат 2006-01-02T15:04).
	obs, err := time.Parse("2006-01-02T15:04", body.Current.Time)
	if err != nil {
		obs = time.Now().UTC()
	} else {
		obs = obs.UTC()
	}
	return body.Current.Temperature2m, obs, nil
}
