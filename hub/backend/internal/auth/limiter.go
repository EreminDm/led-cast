package auth

import (
	"sync"
	"time"
)

// Ограничение попыток входа (spec_18 §7.1, порт из hub/licensed/internal/auth).
//
// Два независимых рубежа:
//
//   - по адресу — экспоненциальная задержка после нескольких промахов;
//   - общий — потолок на весь сервис, потому что ботнет размазывает попытки
//     по тысяче адресов, и одного лимита по IP против него не хватает.
//
// Состояние держится в памяти: на перезапуске оно теряется, но перезапуском
// сервиса атакующий не управляет, а платить записью в БД за каждую неудачную
// попытку — значит дать ему же рычаг раздувать базу.
const (
	freeAttempts  = 5               // столько промахов прощаются без задержки
	baseDelay     = time.Second     // дальше 1с, 2с, 4с…
	maxDelay      = 5 * time.Minute // …и не больше
	failTTL       = time.Hour       // через час бездействия счётчик забывается
	globalWindow  = 15 * time.Minute
	globalMaxFail = 100 // промахов со всех адресов за окно
	globalDelay   = 30 * time.Second
)

// Limiter — счётчик неудачных входов.
type Limiter struct {
	mu     sync.Mutex
	perIP  map[string]*attempt
	global []time.Time
	lastGC time.Time
}

type attempt struct {
	fails    int
	lastFail time.Time
}

// NewLimiter создаёт пустой ограничитель.
func NewLimiter() *Limiter {
	return &Limiter{perIP: make(map[string]*attempt)}
}

// Allow сообщает, можно ли сейчас пробовать с этого адреса.
// Второе значение — сколько ждать, если нельзя.
func (l *Limiter) Allow(ip string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.gc(now)

	if d := l.globalPenalty(now); d > 0 {
		return false, d
	}
	a := l.perIP[ip]
	if a == nil || a.fails <= freeAttempts {
		return true, 0
	}
	wait := backoff(a.fails)
	if until := a.lastFail.Add(wait); now.Before(until) {
		return false, until.Sub(now)
	}
	return true, 0
}

// Fail отмечает неудачную попытку.
func (l *Limiter) Fail(ip string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.gc(now)

	a := l.perIP[ip]
	if a == nil {
		a = &attempt{}
		l.perIP[ip] = a
	}
	a.fails++
	a.lastFail = now
	l.global = append(l.global, now)
}

// Success сбрасывает счётчик адреса после удачного входа.
func (l *Limiter) Success(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.perIP, ip)
}

// backoff — задержка после n промахов: 1с, 2с, 4с… до потолка.
func backoff(fails int) time.Duration {
	over := fails - freeAttempts
	if over <= 0 {
		return 0
	}
	d := baseDelay
	for i := 1; i < over && d < maxDelay; i++ {
		d *= 2
	}
	if d > maxDelay {
		d = maxDelay
	}
	return d
}

// globalPenalty включается, когда промахов со всех адресов слишком много.
func (l *Limiter) globalPenalty(now time.Time) time.Duration {
	if len(l.global) < globalMaxFail {
		return 0
	}
	return globalDelay
}

// gc выбрасывает протухшие записи. Вызывается под мьютексом, не чаще раза в
// минуту — иначе на каждый запрос платили бы проходом по всей карте.
func (l *Limiter) gc(now time.Time) {
	if now.Sub(l.lastGC) < time.Minute {
		return
	}
	l.lastGC = now
	for ip, a := range l.perIP {
		if now.Sub(a.lastFail) > failTTL {
			delete(l.perIP, ip)
		}
	}
	cut := now.Add(-globalWindow)
	kept := l.global[:0]
	for _, t := range l.global {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	l.global = kept
}
