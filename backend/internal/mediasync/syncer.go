// Package mediasync — подготовка медиа под план hub (spec_7.5). По каждому
// применённому плану (хук OnPlan, 7.4) докачивает недостающие файлы манифеста
// pull-передачей (spec_3) с файл-сервера hub и держит только окно [сегодня..+7]
// (ретеншн GC). Контент-адресация: карта hub_sha → локальный assetId (после
// нормализации ingest'ом sha меняется), таблица hub_assets.
package mediasync

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ledcast/internal/hubagent"
	"ledcast/internal/model"
	"ledcast/internal/store"
	"ledcast/internal/transfer"
)

// Config — зависимости реконсилятора.
type Config struct {
	Store     *store.Store
	Transfers *transfer.Manager
	HubURL    string
	HubToken  string
	MediaDir  string
	Sweep     time.Duration // период страхующего sweep: дрейф/удалённые файлы + GC (дефолт 5м)
	Logger    *slog.Logger
}

// Syncer держит текущий план и реконсилирует медиа под него.
type Syncer struct {
	cfg Config
	log *slog.Logger

	mu      sync.RWMutex
	current hubagent.Plan
	hasPlan bool
	onReady []func() // подписчики изменения готовности медиа (day-scheduler 7.6)

	rmu     sync.Mutex // сериализует Reconcile
	trigger chan struct{}
}

// New собирает Syncer.
func New(cfg Config) *Syncer {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Sweep <= 0 {
		cfg.Sweep = 5 * time.Minute
	}
	return &Syncer{cfg: cfg, log: cfg.Logger, trigger: make(chan struct{}, 1)}
}

// OnPlan — хук для agent.OnPlan (7.4): запомнить план и запустить реконсиляцию.
func (s *Syncer) OnPlan(p hubagent.Plan) {
	s.mu.Lock()
	s.current = p
	s.hasPlan = true
	s.mu.Unlock()
	s.kick()
}

// OnAssetReady — колбэк готовности передачи (transfer onAsset): собрать готовое в
// карту и, возможно, докачать следующее.
func (s *Syncer) OnAssetReady(model.Asset) { s.kick() }

// OnReady регистрирует подписчика изменения готовности медиа (day-scheduler 7.6
// переоценивает активацию дня). Вызывается после каждой реконсиляции. До Run.
func (s *Syncer) OnReady(fn func()) {
	s.mu.Lock()
	s.onReady = append(s.onReady, fn)
	s.mu.Unlock()
}

// Run — воркер: страхующий периодический sweep + триггеры (OnPlan/onAsset/Kick).
// Sweep ловит дрейф без события: пропущенный nudge, а также медиафайл, удалённый
// с диска мимо плеера (тогда have()=false ⇒ реконсиляция перекачает). Один поток
// ⇒ реконсиляции сериализованы.
func (s *Syncer) Run(ctx context.Context) {
	t := time.NewTicker(s.cfg.Sweep)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.trigger:
			s.reconcileCurrent()
		case <-t.C:
			s.reconcileCurrent()
		}
	}
}

func (s *Syncer) kick() {
	select {
	case s.trigger <- struct{}{}:
	default:
	}
}

func (s *Syncer) plan() (hubagent.Plan, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current, s.hasPlan
}

func (s *Syncer) reconcileCurrent() {
	if p, ok := s.plan(); ok {
		s.Reconcile(p)
	}
}

// Reconcile приводит медиатеку в соответствие с планом (spec_7.5 §4): harvest
// готовых передач → карта, докачка недостающего, GC вне окна. Идемпотентна.
func (s *Syncer) Reconcile(plan hubagent.Plan) {
	s.rmu.Lock()
	defer s.rmu.Unlock()

	// Зафиксировать план как текущий — по нему считается готовность (7.6/7.7).
	s.mu.Lock()
	s.current = plan
	s.hasPlan = true
	s.mu.Unlock()

	need := make(map[string]hubagent.PlanMedia, len(plan.Media))
	for _, m := range plan.Media {
		if m.SHA256 != "" {
			need[m.SHA256] = m
		}
	}

	// 1. Harvest передач: ready → карта (запись больше не нужна), учёт in-flight.
	inflight := s.harvest()

	// 2. Докачка недостающего.
	for sha, m := range need {
		if s.have(sha) || inflight[sha] {
			continue
		}
		s.announce(m)
	}

	// 3. GC: hub-ассеты вне окна.
	hubs, err := s.cfg.Store.ListHubAssets()
	if err != nil {
		s.log.Warn("mediasync: list hub assets failed", "err", err)
		return
	}
	for _, h := range hubs {
		if _, ok := need[h.HubSHA256]; ok {
			continue
		}
		s.gc(h)
	}

	// Сигнал подписчикам: готовность медиа могла измениться (7.6 переоценит день).
	s.mu.RLock()
	subs := make([]func(), len(s.onReady))
	copy(subs, s.onReady)
	s.mu.RUnlock()
	for _, fn := range subs {
		fn()
	}
}

// harvest переносит готовые передачи в карту hub_assets и возвращает множество
// sha с активной передачей (для дедупа докачки).
func (s *Syncer) harvest() map[string]bool {
	inflight := map[string]bool{}
	transfers, err := s.cfg.Store.ListTransfers()
	if err != nil {
		s.log.Warn("mediasync: list transfers failed", "err", err)
		return inflight
	}
	for _, t := range transfers {
		if t.Mode != model.TransferModePull {
			continue
		}
		switch t.Status {
		case model.TransferReady:
			if t.AssetID != "" {
				if _, e := s.cfg.Store.GetAsset(t.AssetID); e == nil {
					if err := s.cfg.Store.SaveHubAsset(t.SHA256, t.AssetID, t.Name, t.Size); err != nil {
						s.log.Warn("mediasync: save hub asset failed", "err", err)
						continue // оставить передачу, повторить позже
					}
					s.log.Info("mediasync: media ready", "sha", short(t.SHA256), "assetId", t.AssetID)
				}
			}
			_ = s.cfg.Store.DeleteTransfer(t.ID) // собрано в карту — запись не нужна
		case model.TransferAnnounced, model.TransferDownloading, model.TransferVerifying, model.TransferIngesting:
			inflight[t.SHA256] = true
		case model.TransferFailed:
			_ = s.cfg.Store.DeleteTransfer(t.ID) // дать переанонсить на след. проходе
		}
	}
	return inflight
}

// announce запускает pull-передачу недостающего медиа (spec_3) с bearer к hub.
func (s *Syncer) announce(m hubagent.PlanMedia) {
	src := m.URL
	if src == "" {
		src = strings.TrimRight(s.cfg.HubURL, "/") + "/media/" + m.Path
	}
	headers := map[string]string{}
	if s.cfg.HubToken != "" {
		headers["Authorization"] = "Bearer " + s.cfg.HubToken
	}
	_, f := s.cfg.Transfers.Announce(transfer.AnnounceInput{
		Name: m.Name, Size: m.Size, SHA256: m.SHA256, Kind: m.Kind,
		SourceURL: src, Headers: headers,
	})
	if f != nil {
		// TOO_MANY_TRANSFERS/DISK_FULL — нормальный backpressure; повторим на тике.
		s.log.Debug("mediasync: announce deferred", "sha", short(m.SHA256), "code", f.Code, "msg", f.Msg)
		return
	}
	s.log.Info("mediasync: fetching media", "sha", short(m.SHA256), "name", m.Name, "size", m.Size)
}

// gc удаляет hub-ассет вне окна (spec_7.5 §4.2): файлы+запись ассета удаляются
// только если он не привязан к сохранённому плейлисту; строка карты снимается
// всегда. Локальные (вне карты) ассеты не трогаются.
func (s *Syncer) gc(h store.HubAsset) {
	referenced, err := s.cfg.Store.AssetReferenced(h.AssetID)
	if err != nil {
		s.log.Warn("mediasync: gc ref check failed", "err", err)
		return // повторим на след. тике
	}
	if !referenced {
		if a, e := s.cfg.Store.GetAsset(h.AssetID); e == nil {
			s.removeFiles(a)
			_ = s.cfg.Store.DeleteAsset(h.AssetID)
		}
	}
	_ = s.cfg.Store.DeleteHubAsset(h.HubSHA256)
	s.log.Info("mediasync: gc hub asset", "sha", short(h.HubSHA256), "keptFile", referenced)
}

func (s *Syncer) removeFiles(a model.Asset) {
	if a.Path != "" {
		_ = os.Remove(filepath.Join(s.cfg.MediaDir, filepath.FromSlash(a.Path)))
	}
	if a.Thumb != "" {
		_ = os.Remove(filepath.Join(s.cfg.MediaDir, filepath.FromSlash(a.Thumb)))
	}
}

// have — медиа sha готово: есть привязка в карте и живой локальный ассет.
func (s *Syncer) have(sha string) bool {
	id, ok := s.ResolveSlot(sha)
	return ok && id != ""
}

// --- готовность для 7.6/7.7 ---

// MediaReady — сколько уникальных медиа окна готово из общего числа.
func (s *Syncer) MediaReady() (ready, total int) {
	plan, ok := s.plan()
	if !ok {
		return 0, 0
	}
	seen := map[string]bool{}
	for _, m := range plan.Media {
		if m.SHA256 == "" || seen[m.SHA256] {
			continue
		}
		seen[m.SHA256] = true
		total++
		if s.have(m.SHA256) {
			ready++
		}
	}
	return ready, total
}

// DayReady — всё медиа слотов дня присутствует (гейт активации дня в 7.6).
func (s *Syncer) DayReady(date string) bool {
	plan, ok := s.plan()
	if !ok {
		return false
	}
	for _, d := range plan.Days {
		if d.Date != date {
			continue
		}
		for _, it := range d.Playlist.Items {
			if !s.have(it.AssetSha) {
				return false
			}
			if it.OverlaySha != "" && !s.have(it.OverlaySha) {
				return false
			}
		}
		return true
	}
	return false // дня нет в плане
}

// ResolveSlot — assetSha → локальный assetId (для сборки дневного плейлиста 7.6).
// Готов = есть строка карты, живой ассет в БД И его файл реально лежит на диске.
// Последнее важно: файл могли удалить мимо плеера (ручная чистка, сбой ФС) — тогда
// запись в БД осталась, а рендер ловит 404. Без проверки диска Reconcile считал бы
// медиа готовым и не перекачивал, а отчёт в hub (7.7) врал бы «ready». Проверка =>
// have()=false => реконсиляция переанонсит докачку, а гейт дня держит текущее.
func (s *Syncer) ResolveSlot(assetSha string) (string, bool) {
	id, ok, err := s.cfg.Store.HubAssetID(assetSha)
	if err != nil || !ok {
		return "", false
	}
	a, e := s.cfg.Store.GetAsset(id)
	if e != nil {
		return "", false // карта есть, а ассет пропал — не готов
	}
	if !s.fileOnDisk(a.Path) {
		return "", false // запись есть, а файла на диске нет — не готов, перекачаем
	}
	return id, true
}

// fileOnDisk — основной медиафайл ассета присутствует в библиотеке. Пустой путь
// (у готового ассета не бывает) считаем отсутствием.
func (s *Syncer) fileOnDisk(relPath string) bool {
	if relPath == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(s.cfg.MediaDir, filepath.FromSlash(relPath)))
	return err == nil
}

func short(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}
