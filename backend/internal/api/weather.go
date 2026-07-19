package api

import (
	"net/http"

	"ledcast/internal/hubagent"
)

// getWeather — GET /api/weather: последние известные t° (город экрана + фиксированные
// города плана) для температурного виджета (spec_14 §7/§8). Рендерер поллит этот
// эндпоинт и кэширует локально; нет hub-агента → пустой список (виджет играет базу).
func (s *server) getWeather(w http.ResponseWriter, _ *http.Request) {
	var out []hubagent.WeatherReading
	if s.d.Weather != nil {
		out = s.d.Weather.Weather()
	}
	if out == nil {
		out = []hubagent.WeatherReading{}
	}
	// t° живая и меняется — запрещаем кэширование, иначе браузер отдаёт рендереру
	// устаревший ответ (напр. пустой [] с момента, когда город экрана был не задан).
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}
