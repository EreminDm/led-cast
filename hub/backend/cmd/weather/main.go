// Command weather — сервис погоды (spec_14 §6): единственная точка, знающая про
// внешний погодный API. Отдельный контейнер, наружу не публикуется; хаб ходит сюда
// по WEATHER_URL. Провайдер за интерфейсом — v1 Open-Meteo (без ключа).
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"ledcasthub/internal/weather"
)

func main() {
	addr := env("WEATHER_ADDR", ":8090")
	refresh := envDur("WEATHER_REFRESH", 15*time.Minute)
	persist := os.Getenv("WEATHER_PERSIST") // "" = без персиста
	providerName := env("WEATHER_PROVIDER", "open-meteo")

	var prov weather.Provider
	switch providerName {
	case "open-meteo":
		prov = weather.NewOpenMeteo()
	default:
		log.Fatalf("weather: неизвестный WEATHER_PROVIDER=%q", providerName)
	}

	svc := weather.New(weather.Config{
		Provider: prov, Source: providerName, Refresh: refresh, PersistPath: persist,
	})

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go svc.Run(ctx)

	srv := &http.Server{Addr: addr, Handler: svc.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		sh, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sh)
	}()

	log.Printf("weather: provider=%s addr=%s refresh=%s", providerName, addr, refresh)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("weather: %v", err)
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envDur(k string, def time.Duration) time.Duration {
	if v := os.Getenv(k); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}
