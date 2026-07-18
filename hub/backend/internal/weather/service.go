package weather

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Reading — ответ сервиса по городу (spec_14 §6): t° + время наблюдения + источник +
// признак устаревания. Решение «играть base» принимает плеер по staleAfterMin (§3).
type Reading struct {
	City       string    `json:"city"`
	TempC      float64   `json:"tempC"`
	ObservedAt time.Time `json:"observedAt"`
	Source     string    `json:"source"`
	Stale      bool      `json:"stale"`
}

type entry struct {
	tempC      float64
	observedAt time.Time
	fetchedAt  time.Time
}

// Service — кэш t° по городам поверх Provider (spec_14 §6): on-demand с TTL + фоновый
// рефреш «горячих» городов + маленький персист (переживает рестарт). Провайдер лёг →
// отдаёт последнее известное с stale:true.
type Service struct {
	prov    Provider
	ttl     time.Duration
	source  string
	persist string
	now     func() time.Time

	mu   sync.Mutex
	geo  map[string][2]float64 // ключ города → {lat,lon} (город меняется редко)
	temp map[string]entry      // ключ города → последнее наблюдение
	hot  map[string]string     // ключ города → отображаемое имя (для фонового рефреша)
}

// Config — параметры сервиса (env, §6).
type Config struct {
	Provider    Provider
	Source      string        // имя источника для поля source (напр. "open-meteo")
	Refresh     time.Duration // TTL кэша и период фонового рефреша (WEATHER_REFRESH)
	PersistPath string        // файл персиста последних значений ("" = без персиста)
	Now         func() time.Time
}

// New создаёт сервис и подгружает персист (best-effort).
func New(cfg Config) *Service {
	if cfg.Refresh <= 0 {
		cfg.Refresh = 15 * time.Minute
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	if cfg.Source == "" {
		cfg.Source = "open-meteo"
	}
	s := &Service{
		prov: cfg.Provider, ttl: cfg.Refresh, source: cfg.Source, persist: cfg.PersistPath, now: cfg.Now,
		geo: map[string][2]float64{}, temp: map[string]entry{}, hot: map[string]string{},
	}
	s.load()
	return s
}

func key(city string) string { return strings.ToLower(strings.TrimSpace(city)) }

// Current возвращает t° города (spec_14 §6): свежий кэш → отдаём; иначе тянем у
// провайдера; провайдер лёг → последнее известное со stale:true; нет данных → ошибка.
func (s *Service) Current(ctx context.Context, city string) (Reading, error) {
	k := key(city)
	s.mu.Lock()
	s.hot[k] = city
	e, cached := s.temp[k]
	fresh := cached && s.now().Sub(e.fetchedAt) < s.ttl
	s.mu.Unlock()

	if fresh {
		return s.reading(city, e, false), nil
	}
	e2, err := s.fetch(ctx, k, city)
	if err != nil {
		if cached {
			return s.reading(city, e, true), nil // провайдер лёг → последнее известное
		}
		return Reading{}, err
	}
	return s.reading(city, e2, false), nil
}

// fetch тянет координаты (кэш) и текущую t° у провайдера, обновляет кэш+персист.
func (s *Service) fetch(ctx context.Context, k, city string) (entry, error) {
	s.mu.Lock()
	coord, ok := s.geo[k]
	s.mu.Unlock()
	if !ok {
		lat, lon, err := s.prov.Geocode(ctx, city)
		if err != nil {
			return entry{}, err
		}
		coord = [2]float64{lat, lon}
		s.mu.Lock()
		s.geo[k] = coord
		s.mu.Unlock()
	}
	tempC, obs, err := s.prov.Current(ctx, coord[0], coord[1])
	if err != nil {
		return entry{}, err
	}
	e := entry{tempC: tempC, observedAt: obs, fetchedAt: s.now()}
	s.mu.Lock()
	s.temp[k] = e
	s.mu.Unlock()
	s.save()
	return e, nil
}

func (s *Service) reading(city string, e entry, stale bool) Reading {
	return Reading{City: city, TempC: e.tempC, ObservedAt: e.observedAt, Source: s.source, Stale: stale}
}

// Run запускает фоновый рефреш «горячих» городов раз в ttl до отмены ctx (§6).
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(s.ttl)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.mu.Lock()
			hot := make(map[string]string, len(s.hot))
			for k, v := range s.hot {
				hot[k] = v
			}
			s.mu.Unlock()
			for k, city := range hot {
				_, _ = s.fetch(ctx, k, city) // ошибки игнорим — отдадим последнее известное
			}
		}
	}
}

// --- HTTP ---

// Handler — internal API сервиса для хаба (§6): /v1/current?city= + /healthz.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/v1/current", func(w http.ResponseWriter, r *http.Request) {
		city := strings.TrimSpace(r.URL.Query().Get("city"))
		if city == "" {
			http.Error(w, `{"error":"city required"}`, http.StatusBadRequest)
			return
		}
		rd, err := s.Current(r.Context(), city)
		if err != nil {
			http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rd)
	})
	return mux
}

// --- персист (best-effort) ---

type persistFile struct {
	Geo  map[string][2]float64     `json:"geo"`
	Temp map[string]persistedEntry `json:"temp"`
	Hot  map[string]string         `json:"hot"`
}
type persistedEntry struct {
	TempC      float64   `json:"tempC"`
	ObservedAt time.Time `json:"observedAt"`
	FetchedAt  time.Time `json:"fetchedAt"`
}

func (s *Service) load() {
	if s.persist == "" {
		return
	}
	b, err := os.ReadFile(s.persist)
	if err != nil {
		return
	}
	var pf persistFile
	if json.Unmarshal(b, &pf) != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if pf.Geo != nil {
		s.geo = pf.Geo
	}
	if pf.Hot != nil {
		s.hot = pf.Hot
	}
	for k, v := range pf.Temp {
		s.temp[k] = entry{tempC: v.TempC, observedAt: v.ObservedAt, fetchedAt: v.FetchedAt}
	}
}

func (s *Service) save() {
	if s.persist == "" {
		return
	}
	s.mu.Lock()
	pf := persistFile{Geo: s.geo, Hot: s.hot, Temp: map[string]persistedEntry{}}
	for k, e := range s.temp {
		pf.Temp[k] = persistedEntry{TempC: e.tempC, ObservedAt: e.observedAt, FetchedAt: e.fetchedAt}
	}
	s.mu.Unlock()
	if b, err := json.MarshalIndent(pf, "", "  "); err == nil {
		_ = os.WriteFile(s.persist, b, 0o644)
	}
}
