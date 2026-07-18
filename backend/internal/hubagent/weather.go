package hubagent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// WeatherReading — t° одного города для температурного виджета (spec_14 §7). Отдаётся
// рендереру через /api/weather плеера. Screen=true — город экрана (citySource=screen).
type WeatherReading struct {
	City       string    `json:"city"`
	TempC      float64   `json:"tempC"`
	ObservedAt time.Time `json:"observedAt"`
	Stale      bool      `json:"stale"`
	Screen     bool      `json:"screen"`
}

// hubWeatherResp — ответ хаба GET /api/players/{id}/weather (зеркалит weather.Reading).
type hubWeatherResp struct {
	City       string    `json:"city"`
	TempC      float64   `json:"tempC"`
	ObservedAt time.Time `json:"observedAt"`
	Stale      bool      `json:"stale"`
}

// Weather возвращает снапшот известных t° (город экрана + фиксированные города из
// плана). Порядок стабилен: сперва экран. Для рендерера (spec_14 §7/§8).
func (a *Agent) Weather() []WeatherReading {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]WeatherReading, 0, len(a.weather))
	if r, ok := a.weather[""]; ok {
		out = append(out, r)
	}
	for k, r := range a.weather {
		if k != "" {
			out = append(out, r)
		}
	}
	return out
}

// weatherKeys собирает города, нужные текущему плану (spec_14 §7): "" — город экрана
// (citySource=screen), lowercase(fixedCity) — для citySource=fixed. Пусто = в плане
// нет температурных виджетов → опрашивать нечего.
func (a *Agent) weatherKeys() map[string]string {
	a.mu.RLock()
	plan := a.current
	has := a.hasPlan
	a.mu.RUnlock()
	if !has {
		return nil
	}
	keys := map[string]string{} // key → город для запроса ("" → без city-параметра)
	for _, d := range plan.Days {
		for _, it := range d.Playlist.Items {
			for _, v := range it.BaseVersions {
				w := v.Widget
				if w == nil || w.Type != "temperature" || w.Temperature == nil {
					continue
				}
				if w.Temperature.CitySource == "fixed" && strings.TrimSpace(w.Temperature.FixedCity) != "" {
					keys[strings.ToLower(w.Temperature.FixedCity)] = w.Temperature.FixedCity
				} else {
					keys[""] = "" // город экрана
				}
			}
		}
	}
	return keys
}

// pollWeather опрашивает хаб по нужным городам и кэширует t° локально (spec_14 §7).
// Ошибка/недоступность → сохраняем прежнее значение (офлайн-устойчивость). Города,
// которые больше не нужны плану, вычищаются.
func (a *Agent) pollWeather(ctx context.Context) {
	if a.cfg.HubURL == "" {
		return
	}
	keys := a.weatherKeys()
	if len(keys) == 0 {
		a.mu.Lock()
		a.weather = map[string]WeatherReading{}
		a.mu.Unlock()
		return
	}
	for key, city := range keys {
		u := fmt.Sprintf("%s/api/players/%s/weather", a.cfg.HubURL, a.cfg.PlayerID)
		if city != "" {
			u += "?city=" + url.QueryEscape(city)
		}
		raw, err := a.get(ctx, u)
		if err != nil {
			a.log.Debug("hub-agent: weather poll failed", "city", city, "err", err)
			continue // сохраняем прежнее известное
		}
		var r hubWeatherResp
		if json.Unmarshal(raw, &r) != nil {
			continue
		}
		a.mu.Lock()
		a.weather[key] = WeatherReading{
			City: r.City, TempC: r.TempC, ObservedAt: r.ObservedAt, Stale: r.Stale, Screen: key == "",
		}
		a.mu.Unlock()
	}
	// Вычистка ненужных городов.
	a.mu.Lock()
	for k := range a.weather {
		if _, need := keys[k]; !need {
			delete(a.weather, k)
		}
	}
	a.mu.Unlock()
}
