// Package licenseagent — лицензионный агент плеера (spec_17 §11.3).
//
// # Что он делает
//
// Раз в пять минут стучится на hub (`POST /api/players/{id}/license`), получает
// подписанную аренду и хранит её. Аренда — разрешение применять новые планы;
// она живёт семь суток, поэтому обрыв связи экран переживает спокойно.
//
// # instance_id
//
// Генерируется в память при старте процесса и НА ДИСК НЕ ПИШЕТСЯ. Это
// единственное, что отличает клона от оригинала: образ диска копируется целиком
// вместе с player_id, ключом и всем остальным, а вот случайное число, которое
// нигде не хранится, скопировать нельзя. Сохрани мы его — детектор конфликтов
// (§6) ослеп бы в тот же день.
//
// # Почему агент продолжает стучаться после отказа
//
// Конфликт снимается сам, когда живым остаётся один инстанс (§6.2). Распознать
// выжившего сервис может только по продолжающимся хартбитам. Замолчав в ответ
// на «нет», плеер запер бы себя навсегда.
package licenseagent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"ledcast/internal/licenselease"
	"ledcast/internal/store"
)

// Значения по умолчанию (§6.2).
const (
	defaultInterval = 5 * time.Minute
	// retryInterval — после неудачи не ждём полный интервал: связь могла
	// моргнуть, а аренда, возможно, на исходе.
	retryInterval = 1 * time.Minute
	httpTimeout   = 20 * time.Second
)

// Config — параметры агента. Пустой LicenseKey ⇒ агент выключен.
type Config struct {
	HubURL     string
	HubToken   string
	PlayerID   string
	LicenseKey string
	Version    string
	// TrustedKeys — публичные ключи подписи аренд, вшитые в бинарь при сборке
	// (-ldflags -X). Пусто ⇒ проверять нечем, агент выключен.
	TrustedKeys []ed25519.PublicKey
	Interval    time.Duration
}

// State — то, что агент знает о лицензии прямо сейчас.
type State struct {
	Verdict     string    // ok | conflict | revoked | … ; пусто = ещё не спрашивали
	Message     string    // человекочитаемая причина отказа
	Enforcement string    // freeze | blackout
	HasLease    bool      // есть ли действующая аренда
	ExpiresAt   time.Time // до какого момента она действует
	CheckedAt   time.Time
}

// Blocked сообщает, запрещено ли применять новые планы.
//
// Запрет наступает, только если аренды НЕТ. Явный отказ сервиса при живой
// аренде её не отменяет: аренда подписана и действует до своего срока — это и
// есть офлайн-запас. Гасит экран раньше срока серверный гейт на /plan (§8.1),
// а клиентская проверка — запасной слой на случай, когда хаб стоит у клиента.
func (s State) Blocked(now time.Time) bool {
	return !s.HasLease || !now.Before(s.ExpiresAt)
}

// Agent — лицензионный агент. Потокобезопасен; один инстанс на процесс.
type Agent struct {
	cfg   Config
	store *store.Store
	log   *slog.Logger
	http  *http.Client

	// instanceID живёт только здесь, в памяти процесса.
	instanceID string

	mu    sync.RWMutex
	state State
	lease licenselease.Lease
	hooks []func(State)
}

// New создаёт агента. Возвращает nil, если лицензирование не сконфигурировано —
// вызывающий обязан это проверить.
func New(cfg Config, st *store.Store, log *slog.Logger) *Agent {
	if cfg.LicenseKey == "" || len(cfg.TrustedKeys) == 0 || cfg.HubURL == "" {
		return nil
	}
	if cfg.Interval <= 0 {
		cfg.Interval = defaultInterval
	}
	return &Agent{
		cfg:        cfg,
		store:      st,
		log:        log,
		http:       &http.Client{Timeout: httpTimeout},
		instanceID: newInstanceID(),
	}
}

// newInstanceID — 16 байт случайности в hex. Только в памяти (см. док пакета).
func newInstanceID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		// Крипто-рандом не должен падать; если упал — лучше заметный мусор,
		// чем предсказуемый идентификатор.
		return fmt.Sprintf("norand-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

// InstanceID — идентификатор этого запуска (для логов и отчёта).
func (a *Agent) InstanceID() string { return a.instanceID }

// OnChange подписывает обработчик на смену состояния (рендерер, отчёт).
func (a *Agent) OnChange(fn func(State)) {
	a.mu.Lock()
	a.hooks = append(a.hooks, fn)
	a.mu.Unlock()
}

// State возвращает текущее состояние.
func (a *Agent) State() State {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.state
}

// Run запускает цикл до отмены контекста.
func (a *Agent) Run(ctx context.Context) {
	a.bootstrap()

	// Первый хартбит сразу: если лицензия отозвана, узнать об этом лучше
	// немедленно, а не через пять минут.
	next := a.beat(ctx)
	t := time.NewTimer(next)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			t.Reset(a.beat(ctx))
		}
	}
}

// bootstrap поднимает сохранённую аренду ДО первого сетевого вызова.
//
// Ровно как hub-agent поднимает план: экран должен знать своё состояние сразу
// после старта, не дожидаясь ответа сети.
func (a *Agent) bootstrap() {
	saved, ok, err := a.store.GetLicenseLease()
	if err != nil {
		a.log.Warn("license-agent: чтение сохранённой аренды", "err", err)
		return
	}
	if !ok {
		return
	}
	l, err := licenselease.Verify([]byte(saved.Raw), saved.Sig, a.cfg.TrustedKeys)
	if err != nil {
		// Подпись не сошлась: аренда битая либо ключ сменился настолько давно,
		// что этот бинарь его уже не знает. Держать её незачем.
		a.log.Warn("license-agent: сохранённая аренда отвергнута", "err", err)
		_ = a.store.ClearLicenseLease()
		return
	}
	now := time.Now()
	if err := l.Check(a.cfg.PlayerID, a.cfg.LicenseKey, now); err != nil {
		a.log.Warn("license-agent: сохранённая аренда недействительна", "err", err)
		_ = a.store.ClearLicenseLease()
		return
	}
	a.set(State{
		Verdict: "ok", Enforcement: l.Enforcement, HasLease: true,
		ExpiresAt: l.Expiry(),
	}, l)
	a.log.Info("license-agent: аренда восстановлена", "expiresAt", l.ExpiresAt,
		"instance", a.instanceID)
}

// beat делает один хартбит и возвращает паузу до следующего.
func (a *Agent) beat(ctx context.Context) time.Duration {
	if err := a.once(ctx); err != nil {
		a.log.Warn("license-agent: хартбит не прошёл", "err", err)
		return retryInterval
	}
	return a.cfg.Interval
}

type request struct {
	LicenseKey   string `json:"licenseKey"`
	PlayerID     string `json:"playerId"`
	InstanceID   string `json:"instanceId"`
	Nonce        string `json:"nonce"`
	AgentVersion string `json:"agentVersion"`
	PlayerNow    string `json:"playerNow"`
}

type response struct {
	Verdict     string          `json:"verdict"`
	Lease       json.RawMessage `json:"lease,omitempty"`
	LeaseSig    string          `json:"leaseSig,omitempty"`
	RenewAfter  string          `json:"renewAfter,omitempty"`
	Enforcement string          `json:"enforcement,omitempty"`
	Reason      string          `json:"reason,omitempty"`
	Message     string          `json:"message,omitempty"`
}

func (a *Agent) once(ctx context.Context) error {
	nonce := newInstanceID() // те же 16 байт случайности, но на один запрос
	body, err := json.Marshal(request{
		LicenseKey: a.cfg.LicenseKey, PlayerID: a.cfg.PlayerID,
		InstanceID: a.instanceID, Nonce: nonce,
		AgentVersion: a.cfg.Version,
		PlayerNow:    time.Now().Format(time.RFC3339),
	})
	if err != nil {
		return err
	}
	url := fmt.Sprintf("%s/api/players/%s/license", a.cfg.HubURL, a.cfg.PlayerID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if a.cfg.HubToken != "" {
		req.Header.Set("Authorization", "Bearer "+a.cfg.HubToken)
	}
	resp, err := a.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// Сюда попадает и 503 от хаба, когда лицензионный сервис недоступен.
		// Это НЕ отказ: состояние и аренду не трогаем.
		return fmt.Errorf("hub вернул статус %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return err
	}
	var out response
	if err := json.Unmarshal(raw, &out); err != nil {
		return err
	}

	// Явный отказ.
	if len(out.Lease) == 0 {
		a.deny(out)
		return nil
	}

	l, err := licenselease.Verify(out.Lease, out.LeaseSig, a.cfg.TrustedKeys)
	if err != nil {
		// Подделка или сбой. Прежнюю аренду не трогаем — она подписана и жива.
		return fmt.Errorf("аренда отвергнута: %w", err)
	}
	if err := l.CheckFresh(a.cfg.PlayerID, a.cfg.LicenseKey, nonce, time.Now()); err != nil {
		return fmt.Errorf("аренда не принята: %w", err)
	}
	if err := a.store.SaveLicenseLease(store.LicenseLease{
		Raw: string(out.Lease), Sig: out.LeaseSig, LicenseKey: l.LicenseKey,
		ExpiresAt: l.ExpiresAt, Enforcement: l.Enforcement,
	}); err != nil {
		a.log.Warn("license-agent: аренда не сохранена", "err", err)
	}
	prev := a.State()
	a.set(State{
		Verdict: "ok", Enforcement: l.Enforcement, HasLease: true,
		ExpiresAt: l.Expiry(), CheckedAt: time.Now(),
	}, l)
	if prev.Verdict != "ok" {
		a.log.Info("license-agent: лицензия действует", "expiresAt", l.ExpiresAt)
	}
	return nil
}

// deny обрабатывает явный отказ сервиса.
func (a *Agent) deny(out response) {
	prev := a.State()
	now := time.Now()

	// Действующая аренда переживает отказ: она подписана и действует до своего
	// срока. Это и есть офлайн-запас — гасить экран раньше времени не наша
	// задача, для быстрой реакции есть серверный гейт на /plan (§8.1).
	keepLease := prev.HasLease && now.Before(prev.ExpiresAt)
	if !keepLease {
		_ = a.store.ClearLicenseLease()
	}

	st := State{
		Verdict: out.Verdict, Message: out.Message, Enforcement: out.Enforcement,
		HasLease: keepLease, ExpiresAt: prev.ExpiresAt, CheckedAt: now,
	}
	if st.Enforcement == "" {
		st.Enforcement = prev.Enforcement
	}
	a.set(st, a.currentLease())

	if prev.Verdict != out.Verdict {
		a.log.Warn("license-agent: отказ", "verdict", out.Verdict,
			"message", out.Message, "аренда ещё действует", keepLease)
	}
}

func (a *Agent) currentLease() licenselease.Lease {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.lease
}

// set обновляет состояние и зовёт подписчиков вне блокировки.
func (a *Agent) set(s State, l licenselease.Lease) {
	a.mu.Lock()
	a.state, a.lease = s, l
	hooks := append([]func(State){}, a.hooks...)
	a.mu.Unlock()
	for _, fn := range hooks {
		fn(s)
	}
}
