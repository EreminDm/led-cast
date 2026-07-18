// Package weatherclient — HTTP-клиент хаба к weather-сервису (spec_14 §6/§7). Хаб
// НЕ импортирует internal/weather (развязка §6): общается только по HTTP через
// WEATHER_URL. Пустой BaseURL = фича погоды выключена (эндпоинты вернут 503).
package weatherclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Reading — ответ weather-сервиса (зеркалит weather.Reading; §6).
type Reading struct {
	City       string    `json:"city"`
	TempC      float64   `json:"tempC"`
	ObservedAt time.Time `json:"observedAt"`
	Source     string    `json:"source"`
	Stale      bool      `json:"stale"`
}

// Client — тонкий клиент к weather-сервису.
type Client struct {
	BaseURL string // напр. http://weather:8090; пусто = выключено
	HTTP    *http.Client
}

// New создаёт клиент; baseURL пуст → Enabled()=false.
func New(baseURL string) *Client {
	return &Client{BaseURL: baseURL, HTTP: &http.Client{Timeout: 12 * time.Second}}
}

// Enabled сообщает, сконфигурирован ли weather-сервис.
func (c *Client) Enabled() bool { return c != nil && c.BaseURL != "" }

// Current тянет t° города у weather-сервиса (spec_14 §6).
func (c *Client) Current(ctx context.Context, city string) (Reading, error) {
	if !c.Enabled() {
		return Reading{}, fmt.Errorf("weather: сервис не сконфигурирован (WEATHER_URL)")
	}
	u := c.BaseURL + "/v1/current?city=" + url.QueryEscape(city)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return Reading{}, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Reading{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Reading{}, fmt.Errorf("weather: сервис вернул статус %d", resp.StatusCode)
	}
	var rd Reading
	if err := json.NewDecoder(resp.Body).Decode(&rd); err != nil {
		return Reading{}, err
	}
	return rd, nil
}
