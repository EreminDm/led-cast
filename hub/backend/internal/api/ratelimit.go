package api

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
)

// defaultReportMin — мин. интервал между принятыми репортами одного плеера
// (spec_7.9 §5): защита от заспамленного/сломанного агента. Heartbeat 7.7 — 30s,
// так что нормальная работа сюда не упирается.
const defaultReportMin = 5 * time.Second

// rateLimiter — простой per-key лимитер «не чаще, чем раз в min». Потокобезопасен.
// Хватает для парка ~100 плееров: карта из id → время последнего принятого запроса.
type rateLimiter struct {
	mu   sync.Mutex
	last map[string]time.Time
	min  time.Duration
}

func newRateLimiter(min time.Duration) *rateLimiter {
	if min <= 0 {
		min = defaultReportMin
	}
	return &rateLimiter{last: make(map[string]time.Time), min: min}
}

// allow сообщает, можно ли ключу пройти сейчас; при разрешении фиксирует время.
func (rl *rateLimiter) allow(key string, now time.Time) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	if t, ok := rl.last[key]; ok && now.Sub(t) < rl.min {
		return false
	}
	rl.last[key] = now
	return true
}

// limitReport — мягкий rate-cap на POST /report (spec_7.9 §5): сверх лимита → 429
// + Retry-After. Стоит после requirePlayerAuth, поэтому ключ (id) уже доверенный.
func (s *server) limitReport(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		if !s.reportRL.allow(id, time.Now()) {
			w.Header().Set("Retry-After", strconv.Itoa(int(s.reportRL.min.Seconds())))
			writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", "reports too frequent", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}
