// Package hubclock — единый источник времени hub (spec_7.1 §4). Обёртка над
// системными часами + настройками (TZ парка + ручной сдвиг). Все «сегодня»/датные
// вычисления hub идут через Clock, а не через сырой time.Now() в TZ машины.
package hubclock

import (
	"fmt"
	"sync"
	"time"
)

// Clock — потокобезопасный источник времени hub с горячей перезагрузкой настроек.
type Clock struct {
	mu     sync.RWMutex
	loc    *time.Location
	offset time.Duration
}

// New создаёт часы по TZ (IANA) и сдвигу в секундах. Невалидная TZ → ошибка.
func New(tz string, offsetSec int) (*Clock, error) {
	c := &Clock{}
	if err := c.Reload(tz, offsetSec); err != nil {
		return nil, err
	}
	return c, nil
}

// Reload переустанавливает TZ и сдвиг (после PUT /api/settings). Невалидная TZ →
// ошибка, текущее состояние не меняется.
func (c *Clock) Reload(tz string, offsetSec int) error {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return fmt.Errorf("load timezone %q: %w", tz, err)
	}
	c.mu.Lock()
	c.loc = loc
	c.offset = time.Duration(offsetSec) * time.Second
	c.mu.Unlock()
	return nil
}

// Now — текущее время hub: системное + сдвиг, в TZ парка.
func (c *Clock) Now() time.Time {
	c.mu.RLock()
	loc, off := c.loc, c.offset
	c.mu.RUnlock()
	return time.Now().Add(off).In(loc)
}

// Today — календарная дата hub (YYYY-MM-DD), по которой собирается дневной
// плейлист и решается ротация на плеере (spec_7.6).
func (c *Clock) Today() string { return c.Now().Format("2006-01-02") }

// Location — TZ парка.
func (c *Clock) Location() *time.Location {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.loc
}

// OffsetSec — текущий сдвиг часов в секундах.
func (c *Clock) OffsetSec() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return int(c.offset / time.Second)
}
