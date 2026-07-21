// Package hubreport — исходящий репортинг плеера в hub (spec_7.7). Плеер за NAT
// недоступен для пинга, поэтому сам шлёт снапшот состояния: ack применённой
// ревизии (7.4), heartbeat («жив»), что играет (7.6) и готовность медиа (7.5).
// Best-effort: недоступность hub логируется и не мешает проигрыванию. Приём —
// hub (spec_7.8).
package hubreport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"ledcast/internal/hubagent"
	"ledcast/internal/mediasync"
)

// Report — снапшот состояния плеера (контракт POST /api/players/{id}/report).
type Report struct {
	PlayerID string      `json:"playerId"`
	At       string      `json:"at"`     // время отправки (UTC плеера)
	HubNow   string      `json:"hubNow"` // оценка времени hub (7.4 offset)
	Agent    AgentInfo   `json:"agent"`
	Plan     PlanInfo    `json:"plan"`
	Playing  PlayingInfo `json:"playing"`
	Media    MediaInfo   `json:"media"`
	Health   HealthInfo  `json:"health"`
	// License — состояние лицензии (spec_17 §11.3). Опционально: при выключенном
	// лицензировании блока просто нет, и старый hub этого не заметит — он
	// разбирает тело терпимо, без DisallowUnknownFields.
	License *LicenseInfo `json:"license,omitempty"`
}

// LicenseInfo — что экран знает о своей лицензии. Доезжает до админки хаба,
// чтобы оператор увидел блокировку РАНЬШЕ, чем заметит её по контенту (§8.3).
type LicenseInfo struct {
	KeyTail     string `json:"keyTail"` // последняя группа: полный ключ в отчёте не нужен
	State       string `json:"state"`   // ok | conflict | revoked | …
	Message     string `json:"message,omitempty"`
	Enforcement string `json:"enforcement,omitempty"`
	Blocked     bool   `json:"blocked"`
	ExpiresAt   string `json:"expiresAt,omitempty"`
	CheckedAt   string `json:"checkedAt,omitempty"`
}

type AgentInfo struct {
	Version string `json:"version"`
	Mode    string `json:"mode"`
}

type PlanInfo struct {
	AppliedRevision string `json:"appliedRevision"`
	FetchedAt       string `json:"fetchedAt"`
	HorizonDays     int    `json:"horizonDays"`
}

type PlayingInfo struct {
	Date       string `json:"date"`
	PlaylistID string `json:"playlistId"`
	Items      int    `json:"items"`
	Active     bool   `json:"active"`
}

type MediaInfo struct {
	Ready           int                     `json:"ready"`
	Total           int                     `json:"total"`
	BytesReady      int64                   `json:"bytesReady"`      // spec_11: байтовый прогресс окна
	BytesTotal      int64                   `json:"bytesTotal"`      //
	DownloadPercent float64                 `json:"downloadPercent"` // байтовый %
	NotReady        []mediasync.AssetStatus `json:"notReady,omitempty"`
}

type HealthInfo struct {
	Online          bool  `json:"online"`
	DiskFreeBytes   int64 `json:"diskFreeBytes"`
	TransfersActive int   `json:"transfersActive"`
}

// PlanSource — состояние агента (реализует *hubagent.Agent, 7.4).
type PlanSource interface {
	CurrentPlan() (hubagent.Plan, bool)
	HubNow() time.Time
	FetchedAt() string
	Version() string
	Mode() string
}

// MediaSource — готовность медиа (реализует *mediasync.Syncer, 7.5). WindowStatus
// добавляет байтовый прогресс + карту не-готовых ассетов (spec_11) для отчёта на hub.
type MediaSource interface {
	MediaReady() (ready, total int)
	WindowStatus() mediasync.WindowStatus
}

// PlaySource — что играет (реализует *dayrotation.Scheduler, 7.6).
type PlaySource interface {
	Playing() (date, playlistID string, items int, active bool)
}

// HealthSource — здоровье плеера (диск, активные передачи).
type HealthSource interface {
	DiskFreeBytes() int64
	TransfersActive() int
}

// LicenseSource — состояние лицензии (реализует *licenseagent.Agent, spec_17).
// nil ⇒ лицензирование выключено, блок в отчёт не попадёт.
type LicenseSource interface {
	LicenseInfo() (LicenseInfo, bool)
}

// Config — параметры репортера.
type Config struct {
	HubURL   string
	HubToken string
	PlayerID string
	Every    time.Duration // период heartbeat, дефолт 30s
	Plan     PlanSource
	Media    MediaSource
	Play     PlaySource
	Health   HealthSource
	License  LicenseSource // nil = лицензирование выключено
	Logger   *slog.Logger
}

const (
	defaultEvery   = 30 * time.Second
	coalesceWindow = 800 * time.Millisecond
	postTimeout    = 15 * time.Second
)

// Reporter собирает и доставляет снапшоты в hub.
type Reporter struct {
	cfg     Config
	log     *slog.Logger
	http    *http.Client
	trigger chan struct{}
}

// New собирает Reporter.
func New(cfg Config) *Reporter {
	if cfg.Every <= 0 {
		cfg.Every = defaultEvery
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Reporter{
		cfg:     cfg,
		log:     cfg.Logger,
		http:    &http.Client{Timeout: postTimeout},
		trigger: make(chan struct{}, 1),
	}
}

// Notify просит внеочередной репорт (ack/ротация/готовность). Неблокирующе.
func (r *Reporter) Notify() {
	select {
	case r.trigger <- struct{}{}:
	default:
	}
}

// Run — heartbeat-тик + событийные триггеры с коалесингом. Блокирует до ctx.Done().
func (r *Reporter) Run(ctx context.Context) {
	t := time.NewTicker(r.cfg.Every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.send(ctx)
		case <-r.trigger:
			// Коалесинг: пачку триггеров в коротком окне → один POST.
			if !r.coalesce(ctx) {
				return
			}
			r.send(ctx)
		}
	}
}

func (r *Reporter) coalesce(ctx context.Context) bool {
	timer := time.NewTimer(coalesceWindow)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-r.trigger:
			// ещё триггер — поглощаем
		case <-timer.C:
			return true
		}
	}
}

// buildReport собирает снапшот из состояния агента/синка/ротации/health.
func (r *Reporter) buildReport() Report {
	rep := Report{
		PlayerID: r.cfg.PlayerID,
		At:       time.Now().UTC().Format(time.RFC3339),
		HubNow:   r.cfg.Plan.HubNow().Format(time.RFC3339),
		Agent:    AgentInfo{Version: r.cfg.Plan.Version(), Mode: r.cfg.Plan.Mode()},
	}
	if plan, ok := r.cfg.Plan.CurrentPlan(); ok {
		rep.Plan = PlanInfo{
			AppliedRevision: plan.Revision,
			FetchedAt:       r.cfg.Plan.FetchedAt(),
			HorizonDays:     plan.HorizonDays,
		}
	}
	date, plID, items, active := r.cfg.Play.Playing()
	rep.Playing = PlayingInfo{Date: date, PlaylistID: plID, Items: items, Active: active}
	ws := r.cfg.Media.WindowStatus()
	rep.Media = MediaInfo{
		Ready:           ws.Ready,
		Total:           ws.Total,
		BytesReady:      ws.BytesReady,
		BytesTotal:      ws.BytesTotal,
		DownloadPercent: pctBytes(ws.BytesReady, ws.BytesTotal),
		NotReady:        ws.NotReady,
	}
	if r.cfg.License != nil {
		if info, ok := r.cfg.License.LicenseInfo(); ok {
			rep.License = &info
		}
	}
	rep.Health = HealthInfo{
		Online:          true,
		DiskFreeBytes:   r.cfg.Health.DiskFreeBytes(),
		TransfersActive: r.cfg.Health.TransfersActive(),
	}
	return rep
}

// send отправляет один снапшот; ошибка/недоступность логируется (ретрай на тике).
func (r *Reporter) send(ctx context.Context) {
	rep := r.buildReport()
	if err := r.post(ctx, rep); err != nil {
		r.log.Warn("hub-report: post failed", "err", err)
		return
	}
	r.log.Debug("hub-report: sent", "revision", short(rep.Plan.AppliedRevision), "playing", rep.Playing.Date, "media", fmt.Sprintf("%d/%d", rep.Media.Ready, rep.Media.Total))
}

func (r *Reporter) post(ctx context.Context, rep Report) error {
	body, err := json.Marshal(rep)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("%s/api/players/%s/report", r.cfg.HubURL, r.cfg.PlayerID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if r.cfg.HubToken != "" {
		req.Header.Set("Authorization", "Bearer "+r.cfg.HubToken)
	}
	resp, err := r.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("hub report status %d", resp.StatusCode)
	}
	return nil
}

func short(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

// pctBytes — байтовый процент готовности окна (0..100, один знак).
func pctBytes(received, total int64) float64 {
	if total <= 0 {
		return 0
	}
	return float64(int(float64(received)/float64(total)*1000+0.5)) / 10
}
