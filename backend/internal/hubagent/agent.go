package hubagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/nats-io/nats.go"

	"ledcast/internal/store"
	"ledcast/internal/transfer"
)

// Config — параметры hub-agent (spec_7.4 §3). Пустой HubURL ⇒ агент выключен.
type Config struct {
	HubURL    string // база hub, напр. https://hub.example.com
	HubToken  string // bearer к hub (/api/... и /media/)
	NATSURL   string // tls://...; пусто = только поллинг
	NATSCreds string // creds-файл плеера для NATS
	// NATSSubject — subject nudge ЦЕЛИКОМ, как его выдал хаб в провижн-бандле
	// (spec_18 §6.6.2): ledcast.<tenant>.pl.<id>.
	//
	// Берётся готовым, а не собирается здесь, намеренно: схема subject'ов —
	// решение хаба, и плеер не должен её знать. Пусто → старая схема
	// ledcast.pl.<id>, чтобы парк, поднятый до spec_18, продолжал получать
	// nudge до перепровижининга.
	NATSSubject string
	PlayerID    string // identity.ID — subject ledcast.pl.<id>
	Version     string // версия плеерного бинаря (для репорта 7.7)
	Poll        time.Duration
	TimePoll    time.Duration
	WeatherPoll time.Duration // период опроса t° для температурного виджета (spec_14 §7)
}

const (
	defaultPoll        = 60 * time.Second
	defaultTimePoll    = 5 * time.Minute
	defaultWeatherPoll = 10 * time.Minute        // t° меняется медленно (spec_14 §7)
	debounceWindow     = 1500 * time.Millisecond // коалесценция пачки nudge в один fetch
	maxFetchRetry      = 3                       // экспоненциальный бэкофф на fetch
	httpTimeout        = 30 * time.Second
)

// Agent забирает и хранит план от hub, держит offset ко времени hub и уведомляет
// потребителей (OnPlan). Потокобезопасен; один инстанс на процесс плеера.
type Agent struct {
	cfg       Config
	store     *store.Store
	transfers *transfer.Manager // для media-sync (spec_7.5); в 7.4 не используется
	log       *slog.Logger
	http      *http.Client

	mu        sync.RWMutex
	offset    time.Duration             // serverNow − localNow
	loc       *time.Location            // TZ парка из плана
	current   Plan                      // последний применённый план
	hasPlan   bool                      //
	fetchedAt string                    // когда план применён (RFC3339; для репорта 7.7)
	hooks     []func(Plan)              // OnPlan-подписчики (7.5/7.6)
	weather   map[string]WeatherReading // t° по ключу города ("" = город экрана); spec_14 §7

	nc      *nats.Conn
	trigger chan struct{} // сигнал «сходи за планом» (nudge/reconnect/старт)
}

// New собирает агента. Дефолты периодов подставляются, если не заданы.
func New(cfg Config, db *store.Store, transfers *transfer.Manager, log *slog.Logger) *Agent {
	if cfg.Poll <= 0 {
		cfg.Poll = defaultPoll
	}
	if cfg.TimePoll <= 0 {
		cfg.TimePoll = defaultTimePoll
	}
	if cfg.WeatherPoll <= 0 {
		cfg.WeatherPoll = defaultWeatherPoll
	}
	if log == nil {
		log = slog.Default()
	}
	return &Agent{
		cfg:       cfg,
		store:     db,
		transfers: transfers,
		log:       log,
		http:      &http.Client{Timeout: httpTimeout},
		loc:       time.UTC,
		trigger:   make(chan struct{}, 1),
		weather:   map[string]WeatherReading{},
	}
}

// OnPlan регистрирует хук, вызываемый после применения плана (и один раз на старте
// из БД). Регистрировать до Run. Хуки вызываются синхронно по порядку регистрации.
func (a *Agent) OnPlan(fn func(Plan)) {
	a.mu.Lock()
	a.hooks = append(a.hooks, fn)
	a.mu.Unlock()
}

// HubNow — текущее время hub по последнему offset (spec_7.4 §5.2).
func (a *Agent) HubNow() time.Time {
	a.mu.RLock()
	off := a.offset
	a.mu.RUnlock()
	return time.Now().Add(off)
}

// HubToday — календарная дата hub в TZ парка (YYYY-MM-DD); основа ротации (7.6).
func (a *Agent) HubToday() string {
	a.mu.RLock()
	loc := a.loc
	a.mu.RUnlock()
	if loc == nil {
		loc = time.UTC
	}
	return a.HubNow().In(loc).Format("2006-01-02")
}

// HubTZ — IANA-имя часового пояса парка (для info-часов renderer'а, §13.6).
func (a *Agent) HubTZ() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.loc == nil {
		return "UTC"
	}
	return a.loc.String()
}

// CurrentPlan возвращает последний применённый план и есть ли он.
func (a *Agent) CurrentPlan() (Plan, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.current, a.hasPlan
}

// FetchedAt — метка применения текущего плана (RFC3339; для репорта 7.7).
func (a *Agent) FetchedAt() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.fetchedAt
}

// Version — версия плеерного бинаря (для репорта 7.7).
func (a *Agent) Version() string { return a.cfg.Version }

// Mode — режим агента; всегда pull (агент работает только в pull-раздаче).
func (a *Agent) Mode() string { return "pull" }

// Revision — применённая ревизия ("" если плана нет). Для идемпотентности.
func (a *Agent) revision() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if !a.hasPlan {
		return ""
	}
	return a.current.Revision
}

// Run запускает агента: загрузка из БД → эмиссия → подписка NATS → циклы
// поллинга (план + время) и триггеров. Блокирует до ctx.Done().
func (a *Agent) Run(ctx context.Context) {
	a.bootstrap()

	a.connectNATS(ctx) // best-effort; пусто/ошибка → только поллинг

	// Первый забор — сразу на старте.
	a.kick()

	planTick := time.NewTicker(a.cfg.Poll)
	timeTick := time.NewTicker(a.cfg.TimePoll)
	weatherTick := time.NewTicker(a.cfg.WeatherPoll)
	defer planTick.Stop()
	defer timeTick.Stop()
	defer weatherTick.Stop()
	a.pollWeather(ctx) // первый опрос t° сразу (если план требует, spec_14 §7)

	for {
		select {
		case <-ctx.Done():
			return // NATS-соединение дренит горутина в connectNATS
		case <-planTick.C:
			a.tryFetch(ctx)
		case <-timeTick.C:
			a.pollTime(ctx)
		case <-weatherTick.C:
			a.pollWeather(ctx)
		case <-a.trigger:
			// Дебаунс: собрать пачку nudge в один fetch.
			if !a.debounce(ctx) {
				return
			}
			a.tryFetch(ctx)
		}
	}
}

// kick неблокирующе сигналит о необходимости забрать план.
func (a *Agent) kick() {
	select {
	case a.trigger <- struct{}{}:
	default:
	}
}

// debounce ждёт короткое окно, поглощая дребезг nudge; false ⇒ ctx отменён.
func (a *Agent) debounce(ctx context.Context) bool {
	t := time.NewTimer(debounceWindow)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-a.trigger:
			// ещё nudge — окно не продлеваем, просто поглощаем
		case <-t.C:
			return true
		}
	}
}

// bootstrap загружает последний план из БД в память и эмитит OnPlan (spec_7.4 §5.3):
// потребители подхватывают состояние без ожидания первого fetch.
func (a *Agent) bootstrap() {
	row, ok, err := a.store.GetHubPlan()
	if err != nil {
		a.log.Warn("hub-agent: load plan failed", "err", err)
		return
	}
	if !ok {
		a.log.Info("hub-agent: no stored plan yet")
		return
	}
	plan, err := parsePlan([]byte(row.Raw))
	if err != nil {
		a.log.Warn("hub-agent: stored plan unparseable", "err", err)
		return
	}
	a.apply(plan, row.FetchedAt) // из БД: не перезаписываем БД, но эмитим хук
	a.log.Info("hub-agent: loaded stored plan", "revision", plan.Revision, "days", len(plan.Days))
}

// tryFetch забирает план с экспоненциальным бэкоффом; текущий план не трогается
// при ошибке (экран продолжает играть).
func (a *Agent) tryFetch(ctx context.Context) {
	backoff := time.Second
	for attempt := 1; attempt <= maxFetchRetry; attempt++ {
		if err := a.fetchOnce(ctx); err == nil {
			return
		} else {
			a.log.Warn("hub-agent: fetch failed", "attempt", attempt, "err", err)
			if attempt == maxFetchRetry {
				return // следующий тик поллинга повторит
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
				backoff *= 2
			}
		}
	}
}

// fetchOnce делает один GET плана, валидирует и (если revision новая) применяет.
func (a *Agent) fetchOnce(ctx context.Context) error {
	url := fmt.Sprintf("%s/api/players/%s/plan", a.cfg.HubURL, a.cfg.PlayerID)
	raw, err := a.get(ctx, url)
	if err != nil {
		return err
	}
	plan, err := parsePlan(raw)
	if err != nil {
		return err
	}
	if err := plan.validate(a.cfg.PlayerID); err != nil {
		return fmt.Errorf("invalid bundle: %w", err)
	}
	if plan.Revision == a.revision() {
		// Идемпотентно: тот же план — только освежаем offset из бандла.
		a.updateOffsetFromBundle(plan)
		a.log.Debug("hub-agent: plan unchanged", "revision", plan.Revision)
		return nil
	}
	if err := a.persist(plan); err != nil {
		return fmt.Errorf("persist plan: %w", err)
	}
	a.apply(plan, time.Now().UTC().Format(time.RFC3339))
	a.log.Info("hub-agent: plan applied", "revision", plan.Revision, "days", len(plan.Days), "media", len(plan.Media))
	return nil
}

// persist сохраняет бандл в hub_plan (singleton).
func (a *Agent) persist(p Plan) error {
	return a.store.SaveHubPlan(store.HubPlan{
		Revision:    p.Revision,
		GeneratedAt: p.GeneratedAt,
		ServerUTC:   p.ServerTime.UTC,
		TZ:          p.ServerTime.TZ,
		HorizonDays: p.HorizonDays,
		Raw:         string(p.Raw),
	})
}

// apply обновляет текущий план, offset, loc и метку применения, затем вызывает
// хуки. Персист делает вызывающий (fetchOnce) до apply.
func (a *Agent) apply(p Plan, fetchedAt string) {
	a.mu.Lock()
	a.current = p
	a.hasPlan = true
	a.fetchedAt = fetchedAt
	a.syncClock(p.ServerTime.TZ, p.ServerTime.UTC)
	hooks := make([]func(Plan), len(a.hooks))
	copy(hooks, a.hooks)
	a.mu.Unlock()

	for _, fn := range hooks {
		fn(p)
	}
}

// updateOffsetFromBundle освежает только offset/loc (при неизменном плане).
func (a *Agent) updateOffsetFromBundle(p Plan) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.syncClock(p.ServerTime.TZ, p.ServerTime.UTC)
}

// syncClock обновляет loc/offset по времени hub. Вызывать под удержанным a.mu.
// Битый/пустой TZ не трогает loc (и логирует warning), битый UTC — offset.
func (a *Agent) syncClock(tz, utc string) {
	if loc := loadLoc(tz); loc != nil {
		a.loc = loc
	} else if tz != "" {
		a.log.Warn("hub-agent: не удалось загрузить TZ, остаюсь в прежней зоне (нужна встроенная tzdata?)", "tz", tz)
	}
	if off, ok := offsetFromUTC(utc); ok {
		a.offset = off
	}
}

// pollTime освежает offset по GET /api/time (spec_7.1) — точнее, чем из бандла.
func (a *Agent) pollTime(ctx context.Context) {
	raw, err := a.get(ctx, a.cfg.HubURL+"/api/time")
	if err != nil {
		a.log.Debug("hub-agent: time poll failed", "err", err)
		return
	}
	st, err := parseServerTime(raw)
	if err != nil {
		a.log.Debug("hub-agent: time poll parse failed", "err", err)
		return
	}
	a.mu.Lock()
	a.syncClock(st.TZ, st.UTC)
	a.mu.Unlock()
}

// get выполняет GET с bearer-токеном hub и возвращает тело (2xx).
func (a *Agent) get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if a.cfg.HubToken != "" {
		req.Header.Set("Authorization", "Bearer "+a.cfg.HubToken)
	}
	resp, err := a.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// 409 LICENSE_BLOCKED (spec_17 §8.1) — не сетевая ошибка, а решение
		// hub: лицензия экрана заблокирована. Обрабатывать её отдельно НЕ
		// нужно — обычный путь ошибки уже делает ровно то, что требуется:
		// tryFetch залогирует и выйдет, текущий план останется нетронутым,
		// экран продолжит играть. Отличаем только ради внятного лога: иначе
		// оператор будет искать проблему в сети, которой нет.
		if resp.StatusCode == http.StatusConflict && bytes.Contains(body, []byte("LICENSE_BLOCKED")) {
			return nil, fmt.Errorf("%w: %s", ErrLicenseBlocked, licenseReason(body))
		}
		return nil, fmt.Errorf("hub %s: status %d", url, resp.StatusCode)
	}
	return body, nil
}

// ErrLicenseBlocked — hub отказал в плане по лицензии (spec_17 §8.1).
var ErrLicenseBlocked = errors.New("лицензия экрана заблокирована")

// licenseReason достаёт причину из тела ошибки hub.
func licenseReason(body []byte) string {
	var e struct {
		Message string `json:"message"`
		Details struct {
			Reason string `json:"reason"`
		} `json:"details"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		return "причина не разобрана"
	}
	if e.Message != "" {
		return e.Message
	}
	return e.Details.Reason
}
