// Package scheduler — дайпартинг: выбирает активную композицию по расписанию (§8).
// Тикер раз в N секунд вычисляет активную композицию; расписание с большим
// priority прерывает текущее. Тейковер (fullscreen-слой) — отдельный мгновенный
// механизм поверх расписания (см. api/takeover), не дожидается тика.
package scheduler

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"ledcast/internal/model"
	"ledcast/internal/state"
	"ledcast/internal/store"
	"ledcast/internal/ws"
)

// Scheduler периодически пересчитывает активную композицию.
type Scheduler struct {
	store    *store.Store
	state    *state.State
	hub      *ws.Hub
	log      *slog.Logger
	base     string // композиция по умолчанию, когда ни одно расписание не активно
	interval time.Duration
	now      func() time.Time
}

// Config — параметры планировщика.
type Config struct {
	Base     string        // id базовой композиции (fallback)
	Interval time.Duration // период тика
	Now      func() time.Time
}

// New создаёт планировщик.
func New(st *store.Store, state *state.State, hub *ws.Hub, log *slog.Logger, cfg Config) *Scheduler {
	if cfg.Interval == 0 {
		cfg.Interval = 10 * time.Second
	}
	if cfg.Base == "" {
		cfg.Base = "default"
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if log == nil {
		log = slog.Default()
	}
	return &Scheduler{store: st, state: state, hub: hub, log: log,
		base: cfg.Base, interval: cfg.Interval, now: cfg.Now}
}

// Run запускает цикл тикера до отмены контекста.
func (s *Scheduler) Run(ctx context.Context) {
	t := time.NewTicker(s.interval)
	defer t.Stop()
	s.Tick() // сразу один пересчёт на старте
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Tick()
		}
	}
}

// Tick — один пересчёт: при смене активной композиции переключает и рассылает сцену.
func (s *Scheduler) Tick() {
	desired := s.activeCompositionID(s.now())
	if desired == "" || desired == s.state.CompositionID() {
		return
	}
	if err := s.state.SetActiveComposition(desired); err != nil {
		s.log.Error("scheduler switch failed", "comp", desired, "err", err)
		return
	}
	s.log.Info("scheduler switched composition", "comp", desired)
	s.hub.PushScene()
}

// activeCompositionID выбирает композицию для момента t: среди активных окон —
// с наибольшим приоритетом; если активных нет — базовая.
func (s *Scheduler) activeCompositionID(t time.Time) string {
	schedules, err := s.store.ListSchedules()
	if err != nil {
		s.log.Error("list schedules failed", "err", err)
		return ""
	}
	best := ""
	bestPrio := int(^uint(0) >> 1) // -inf не нужен; начнём с min через флаг
	found := false
	for _, sc := range schedules {
		if !windowActive(sc.Window, t) {
			continue
		}
		if !found || sc.Priority > bestPrio {
			best = sc.CompositionID
			bestPrio = sc.Priority
			found = true
		}
	}
	if !found {
		return s.base
	}
	return best
}

// windowActive проверяет, попадает ли t в окно (день недели + интервал HH:MM).
// Поддерживает интервал через полночь (Start > End).
func windowActive(w model.Window, t time.Time) bool {
	if !dayMatches(w.Days, int(t.Weekday())) {
		// для окна через полночь день может относиться к началу (вчера)
		if !(crossesMidnight(w) && dayMatches(w.Days, int(t.AddDate(0, 0, -1).Weekday()))) {
			return false
		}
	}
	start := parseHM(w.Start)
	end := parseHM(w.End)
	if start < 0 || end < 0 {
		return false
	}
	cur := t.Hour()*60 + t.Minute()
	if start <= end {
		return cur >= start && cur < end
	}
	// окно через полночь: [start..24:00) ∪ [00:00..end)
	return cur >= start || cur < end
}

func crossesMidnight(w model.Window) bool {
	return parseHM(w.Start) > parseHM(w.End)
}

func dayMatches(days []int, wd int) bool {
	if len(days) == 0 {
		return true // пустой список — каждый день
	}
	for _, d := range days {
		if d == wd {
			return true
		}
	}
	return false
}

// parseHM парсит "HH:MM" в минуты от полуночи; -1 при ошибке.
func parseHM(s string) int {
	parts := strings.SplitN(strings.TrimSpace(s), ":", 2)
	if len(parts) != 2 {
		return -1
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return -1
	}
	return h*60 + m
}
