// Package dayrotation — day-scheduler плеера (spec_7.6). По времени hub
// (HubToday, 7.4) определяет текущий день плана и активирует его плейлист на
// рекламной зоне локально (spec_4), с гейтом готовности медиа (DayReady, 7.5).
// Ротация переключает день на суточной границе hub без участия hub в момент.
package dayrotation

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"ledcast/internal/hubagent"
	"ledcast/internal/model"
)

// adPlaylistID — стабильный id рекламного плейлиста (совпадает с push hub, spec_6).
const adPlaylistID = "hub-ad"

// PlanProvider — источник плана и времени hub (реализует *hubagent.Agent, 7.4).
type PlanProvider interface {
	CurrentPlan() (hubagent.Plan, bool)
	HubToday() string
}

// MediaGate — резолв контент-адреса и готовность медиа (реализует *mediasync.Syncer, 7.5).
type MediaGate interface {
	ResolveSlot(assetSha string) (assetID string, ok bool)
	DayReady(date string) bool
}

// Activator — локальная активация рекламной зоны (spec_4) без HTTP.
type Activator interface {
	AdZoneID() string                                // id ad-зоны; "" если нет
	Activate(zoneID string, pl model.Playlist) error // Save+Set+Reload+Send
	Deactivate(zoneID string) error                  // снять плейлист (зона гаснет)
}

// Config — зависимости day-scheduler'а.
type Config struct {
	Plan   PlanProvider
	Media  MediaGate
	Act    Activator
	Tick   time.Duration // проверка суточной границы, дефолт 60s
	Logger *slog.Logger
}

// Scheduler активирует плейлист текущего дня hub и ротирует его по суточной границе.
type Scheduler struct {
	cfg Config
	log *slog.Logger

	mu          sync.Mutex
	activeDate  string // дата активированного дня
	activeSig   string // подпись активного набора (идемпотентность)
	activeItems int    // слотов в активном плейлисте (для репорта 7.7)
	lastEval    string // последний статус переоценки (анти-спам логов)
	onChange    []func()

	trigger chan struct{}
}

// New собирает Scheduler.
func New(cfg Config) *Scheduler {
	if cfg.Tick <= 0 {
		cfg.Tick = time.Minute
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Scheduler{cfg: cfg, log: cfg.Logger, trigger: make(chan struct{}, 1)}
}

// Notify просит переоценку (регистрируется как mediasync.OnReady и на OnPlan).
func (s *Scheduler) Notify() {
	select {
	case s.trigger <- struct{}{}:
	default:
	}
}

// OnChange регистрирует подписчика смены активного дня/плейлиста (репортер 7.7).
// Регистрировать до Run.
func (s *Scheduler) OnChange(fn func()) {
	s.mu.Lock()
	s.onChange = append(s.onChange, fn)
	s.mu.Unlock()
}

// Playing — снапшот активной ротации (для репорта 7.7): дата дня, id плейлиста,
// число слотов и реально ли ad-зона привязана. Пустой день ⇒ active=false.
func (s *Scheduler) Playing() (date, playlistID string, items int, active bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activeDate == "" || s.activeSig == emptySig {
		return s.activeDate, "", 0, false
	}
	return s.activeDate, adPlaylistID, s.activeItems, true
}

// fireChange уведомляет подписчиков (вызывать под удержанным s.mu).
func (s *Scheduler) fireChange() {
	subs := make([]func(), len(s.onChange))
	copy(subs, s.onChange)
	go func() {
		for _, fn := range subs {
			fn()
		}
	}()
}

// Run — цикл: суточный тик (граница дня hub) + триггеры готовности/плана.
func (s *Scheduler) Run(ctx context.Context) {
	t := time.NewTicker(s.cfg.Tick)
	defer t.Stop()
	s.reevaluate() // стартовая оценка (план мог загрузиться из БД, 7.4)
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.trigger:
			s.reevaluate()
		case <-t.C:
			s.reevaluate()
		}
	}
}

// reevaluate собирает день HubToday, гейтит по готовности и активирует (spec_7.6 §5).
func (s *Scheduler) reevaluate() {
	s.mu.Lock()
	defer s.mu.Unlock()

	plan, ok := s.cfg.Plan.CurrentPlan()
	if !ok {
		return // плана ещё нет
	}
	date := s.cfg.Plan.HubToday()

	day, found := dayFor(plan, date)
	if !found {
		// День вне горизонта (hub давно оффлайн) — оставить текущий, не чернить экран.
		s.note("noday:"+date, func() { s.log.Warn("day-rotation: day out of plan horizon, keeping current", "date", date) })
		return
	}
	zone := s.cfg.Act.AdZoneID()
	if zone == "" {
		s.note("nozone", func() { s.log.Warn("day-rotation: no ad zone (kind==ad / --hub-ad-zone)") })
		return
	}

	// Пустой день — снять плейлист (ad-зона гаснет штатно).
	if len(day.Playlist.Items) == 0 {
		if s.activeDate == date && s.activeSig == emptySig {
			return // уже пусто на этот день
		}
		if err := s.cfg.Act.Deactivate(zone); err != nil {
			s.log.Warn("day-rotation: deactivate failed", "err", err)
			return
		}
		s.activeDate, s.activeSig, s.activeItems = date, emptySig, 0
		s.fireChange()
		s.note("empty:"+date, func() { s.log.Info("day-rotation: empty day, ad zone cleared", "date", date, "zone", zone) })
		return
	}

	// Гейт готовности: неполное медиа дня — держим текущее, ждём сигнала media-sync.
	if !s.cfg.Media.DayReady(date) {
		s.note("hold:"+date, func() { s.log.Info("day-rotation: media not ready, holding", "date", date) })
		return
	}

	pl, ok := s.buildDayPlaylist(day)
	if !ok {
		// DayReady истинно, но резолв не удался — не должно случаться; держим текущее.
		s.note("unresolved:"+date, func() { s.log.Warn("day-rotation: slot resolve failed despite DayReady", "date", date) })
		return
	}
	sig := signature(pl)
	if s.activeDate == date && s.activeSig == sig {
		return // идемпотентно: тот же день, тот же набор
	}
	if err := s.cfg.Act.Activate(zone, pl); err != nil {
		s.log.Warn("day-rotation: activate failed", "err", err)
		return
	}
	s.activeDate, s.activeSig, s.activeItems = date, sig, len(pl.Items)
	s.fireChange()
	s.log.Info("day-rotation: activated day", "date", date, "zone", zone, "items", len(pl.Items))
	s.lastEval = "active:" + date
}

// buildDayPlaylist собирает model.Playlist дня из слотов плана: ResolveSlot по sha
// + перенос атрибуции (spec_7.6 §3). ok=false, если какой-то слот не резолвится.
func (s *Scheduler) buildDayPlaylist(day hubagent.PlanDay) (model.Playlist, bool) {
	// resolveVers переводит sha версий в локальные asset_id (spec_13 §5), пропуская
	// отсутствующие на диске (фолбэк по доступному подмножеству, §9.5).
	resolveVers := func(shas []string) []string {
		if len(shas) == 0 {
			return nil
		}
		out := make([]string, 0, len(shas))
		for _, sha := range shas {
			if id, ok := s.cfg.Media.ResolveSlot(sha); ok {
				out = append(out, id)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	// resolveWidget переводит виджет версии (sha в окнах) в локальный (asset_id),
	// пропуская окна без файла на диске (spec_15 §5; плеер в это время играет базу).
	// Виджет без доступных окон → nil (версия остаётся обычной).
	resolveWidget := func(w *hubagent.PlanWidget) *model.PlaylistWidget {
		if w == nil {
			return nil
		}
		switch w.Type {
		case model.WidgetTimeOfDay:
			if w.TimeOfDay == nil {
				return nil
			}
			var slots []model.PlaylistTimeSlot
			for _, sl := range w.TimeOfDay.Slots {
				id, ok := s.cfg.Media.ResolveSlot(sl.AssetSha)
				if !ok {
					continue
				}
				slots = append(slots, model.PlaylistTimeSlot{FromMin: sl.FromMin, ToMin: sl.ToMin, AssetID: id, Label: sl.Label})
			}
			if len(slots) == 0 {
				return nil
			}
			return &model.PlaylistWidget{Type: w.Type, TimeOfDay: &model.PlaylistTimeOfDayWidget{TZ: w.TimeOfDay.TZ, Slots: slots}}
		case model.WidgetTemperature:
			if w.Temperature == nil {
				return nil
			}
			var ths []model.PlaylistTempThreshold
			for _, t := range w.Temperature.Thresholds {
				id, ok := s.cfg.Media.ResolveSlot(t.AssetSha)
				if !ok {
					continue
				}
				ths = append(ths, model.PlaylistTempThreshold{AtOrAboveC: t.AtOrAboveC, AssetID: id, Label: t.Label})
			}
			if len(ths) == 0 {
				return nil
			}
			return &model.PlaylistWidget{Type: w.Type, Temperature: &model.PlaylistTemperatureWidget{
				CitySource:    w.Temperature.CitySource,
				FixedCity:     w.Temperature.FixedCity,
				Thresholds:    ths,
				StaleAfterMin: w.Temperature.StaleAfterMin,
				HysteresisC:   w.Temperature.HysteresisC,
			}}
		default:
			return nil
		}
	}
	// resolveBaseVersions переводит версии базы (sha) в локальные (asset_id) + виджет
	// (spec_13 §5, spec_15 §5), пропуская версии без файла на диске (фолбэк §9.5).
	resolveBaseVersions := func(vs []hubagent.PlanBaseVersion) []model.PlaylistBaseVersion {
		if len(vs) == 0 {
			return nil
		}
		out := make([]model.PlaylistBaseVersion, 0, len(vs))
		for _, v := range vs {
			id, ok := s.cfg.Media.ResolveSlot(v.AssetSha)
			if !ok {
				continue
			}
			out = append(out, model.PlaylistBaseVersion{AssetID: id, Widget: resolveWidget(v.Widget)})
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	items := make([]model.PlaylistItem, 0, len(day.Playlist.Items))
	for _, it := range day.Playlist.Items {
		assetID, ok := s.cfg.Media.ResolveSlot(it.AssetSha)
		if !ok {
			return model.Playlist{}, false
		}
		pi := model.PlaylistItem{
			AssetID:        assetID,
			DurSec:         it.DurSec,
			Fit:            it.Fit,
			OverlayTarget:  it.OverlayTarget,
			CreativeID:     it.CreativeID,
			PartnerID:      it.PartnerID,
			ContractSlotID: it.ContractSlotID,
		}
		if it.OverlaySha != "" {
			ov, ok := s.cfg.Media.ResolveSlot(it.OverlaySha)
			if !ok {
				return model.Playlist{}, false
			}
			pi.Overlay = ov
		}
		// Креатив v2 (spec_13 §9): версии базы + альфа-слои по локальным asset_id.
		pi.BaseVersions = resolveBaseVersions(it.BaseVersions)
		for _, l := range it.Alpha {
			vers := resolveVers(l.Versions)
			if len(vers) == 0 {
				continue // ни одной версии слоя на диске — слой пропускаем (§9.5)
			}
			pi.Alpha = append(pi.Alpha, model.PlaylistAlpha{
				Placement: l.Placement,
				Regions:   toModelQuads(l.Regions),
				Versions:  vers,
			})
		}
		items = append(items, pi)
	}
	return model.Playlist{ID: adPlaylistID, Loop: true, Items: items}, true
}

// toModelQuads переводит четырёхугольники плана в доменные (spec_13 §6.2).
func toModelQuads(qs []hubagent.Quad) []model.Quad {
	if len(qs) == 0 {
		return nil
	}
	out := make([]model.Quad, len(qs))
	for i, q := range qs {
		out[i] = model.Quad{
			TL: model.Point{X: q.TL.X, Y: q.TL.Y},
			TR: model.Point{X: q.TR.X, Y: q.TR.Y},
			BR: model.Point{X: q.BR.X, Y: q.BR.Y},
			BL: model.Point{X: q.BL.X, Y: q.BL.Y},
		}
	}
	return out
}

// note логирует действие только при смене статуса (анти-спам на тиках).
func (s *Scheduler) note(status string, log func()) {
	if s.lastEval == status {
		return
	}
	s.lastEval = status
	log()
}

const emptySig = "<empty>"

// dayFor находит день плана по дате.
func dayFor(plan hubagent.Plan, date string) (hubagent.PlanDay, bool) {
	for _, d := range plan.Days {
		if d.Date == date {
			return d, true
		}
	}
	return hubagent.PlanDay{}, false
}

// signature — стабильная подпись набора слотов (для идемпотентности активации).
// Включает v2-поля (версии базы + альфа-слои с геометрией, spec_13 §9), чтобы смена
// версий/областей/слоёв тоже переактивировала день.
func signature(pl model.Playlist) string {
	var b strings.Builder
	for _, it := range pl.Items {
		b.WriteString(it.AssetID)
		b.WriteByte('|')
		b.WriteString(it.Overlay)
		b.WriteByte('|')
		b.WriteString(it.OverlayTarget)
		b.WriteByte('|')
		b.WriteString(it.CreativeID)
		b.WriteByte('|')
		for _, v := range it.BaseVersions {
			b.WriteString(v.AssetID)
			// Виджет версии (spec_14/15 §5) в подписи → смена окон/порогов/роликов
			// переактивирует день.
			if w := v.Widget; w != nil && w.TimeOfDay != nil {
				b.WriteString("~t:")
				b.WriteString(w.TimeOfDay.TZ)
				for _, sl := range w.TimeOfDay.Slots {
					fmt.Fprintf(&b, ";%d-%d=%s", sl.FromMin, sl.ToMin, sl.AssetID)
				}
			}
			if w := v.Widget; w != nil && w.Temperature != nil {
				fmt.Fprintf(&b, "~c:%s/%s", w.Temperature.CitySource, w.Temperature.FixedCity)
				for _, th := range w.Temperature.Thresholds {
					fmt.Fprintf(&b, ";%.2f=%s", th.AtOrAboveC, th.AssetID)
				}
			}
			b.WriteByte(',')
		}
		for _, l := range it.Alpha {
			b.WriteByte('|')
			b.WriteString(l.Placement)
			b.WriteByte(':')
			b.WriteString(strings.Join(l.Versions, ","))
			for _, q := range l.Regions {
				fmt.Fprintf(&b, "@%d,%d,%d,%d,%d,%d,%d,%d",
					q.TL.X, q.TL.Y, q.TR.X, q.TR.Y, q.BR.X, q.BR.Y, q.BL.X, q.BL.Y)
			}
		}
		b.WriteByte('#')
	}
	return b.String()
}
