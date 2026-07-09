// Package screen применяет screen-секцию плана (spec_8/9): строит композицию плеера
// из разрешения, ориентации и блоков с долями, заданных на hub, и рассылает её
// рендереру.
//
// Блоки = зоны рендерера (info/social/ad). Ориентация задаёт ось раскладки
// (vertical — сверху вниз, horizontal — слева направо); при пустой ориентации —
// авто по длинной стороне. Доли (pct) заданы на блок; если не заданы — авто-доли
// (реклама доминирует, время/соц — полосы). Применяется только при изменении
// конфигурации экрана (по сигнатуре), поэтому обычные обновления плана композицию
// не трогают.
package screen

import (
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"

	"ledcast/internal/hubagent"
	"ledcast/internal/model"
	"ledcast/internal/state"
	"ledcast/internal/store"
	"ledcast/internal/ws"
)

// Блоки экрана = kind зон рендерера; ориентация раскладки (spec_9).
const (
	blockInfo   = string(model.ZoneInfo)
	blockSocial = string(model.ZoneSocial)
	blockAd     = string(model.ZoneAd)

	orientVertical   = "vertical"
	orientHorizontal = "horizontal"
)

// layoutOrder — порядок блоков вдоль оси стопки; он же дефолт-набор.
var layoutOrder = []string{blockInfo, blockSocial, blockAd}

// bandFrac — авто-доля блок-полосы (info/social) при незаданных pct. Реклама — остаток.
var bandFrac = map[string]float64{blockInfo: 0.12, blockSocial: 0.20}

// blk — нормализованный блок: kind + доля (%). Все pct = 0 → авто-раскладка.
type blk struct {
	kind string
	pct  int
}

// Applier — потребитель хука OnPlan (spec_7.5), строящий композицию из screen.
type Applier struct {
	store *store.Store
	state *state.State
	hub   *ws.Hub
	log   *slog.Logger

	mu   sync.Mutex
	last string // сигнатура последнего применённого экрана
}

// New собирает применятель экрана.
func New(st *store.Store, sc *state.State, hub *ws.Hub, log *slog.Logger) *Applier {
	if log == nil {
		log = slog.Default()
	}
	return &Applier{store: st, state: sc, hub: hub, log: log}
}

// OnPlan применяет screen из плана, если он задан и изменился. План без screen не
// трогает — плеер остаётся на своей композиции (обратная совместимость).
func (a *Applier) OnPlan(p hubagent.Plan) {
	scr := p.Screen
	if scr == nil || scr.W <= 0 || scr.H <= 0 {
		return
	}
	blocks := normalize(scr.Blocks)
	if len(blocks) == 0 {
		for _, k := range layoutOrder { // экран задан, блоки не выбраны → все, авто
			blocks = append(blocks, blk{kind: k})
		}
	}
	canvas := model.Size{W: scr.W, H: scr.H}
	orient := orientation(scr.Orientation, canvas)
	sig := signature(canvas, orient, blocks)

	a.mu.Lock()
	if sig == a.last {
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()

	id := a.state.CompositionID()
	if id == "" {
		id = "default"
	}
	comp := build(id, canvas, blocks, orient, a.state.Composition())
	if err := a.store.SaveComposition(comp); err != nil {
		a.log.Error("screen: сохранить композицию не удалось", "err", err)
		return
	}
	if err := a.state.SetActiveComposition(id); err != nil {
		a.log.Error("screen: перезагрузить композицию не удалось", "err", err)
		return
	}
	a.hub.PushScene() // разослать новую композицию рендерерам

	a.mu.Lock()
	a.last = sig
	a.mu.Unlock()
	a.log.Info("screen applied", "w", scr.W, "h", scr.H, "orient", orient, "blocks", sig, "comp", id)
}

// build собирает композицию: canvas = разрешение, зоны = блоки в раскладке по
// ориентации и долям. Плейлисты зон сохраняются из текущей композиции (по kind) —
// иначе рекламный контент от day-rotation сбросился бы.
func build(id string, canvas model.Size, blocks []blk, orient string, cur model.Composition) model.Composition {
	plByKind := map[model.ZoneKind]string{}
	for _, z := range cur.Zones {
		plByKind[z.Kind] = z.Playlist
	}
	name := cur.Name
	if name == "" {
		name = id
	}
	comp := model.Composition{ID: id, Name: name, Canvas: canvas}
	rects := layout(canvas, fractionsFor(blocks), orient == orientVertical)
	hasAd := false
	for i, b := range blocks {
		kind := model.ZoneKind(b.kind)
		comp.Zones = append(comp.Zones, model.Zone{
			ID:       "zone-" + b.kind,
			Kind:     kind,
			Rect:     rects[i],
			Playlist: plByKind[kind],
		})
		if kind == model.ZoneAd {
			hasAd = true
		}
	}
	// Слои: ad_overlay поверх рекламной зоны (если есть) + полноэкранный (всегда).
	if hasAd {
		comp.Layers = append(comp.Layers, fadeLayer("layer-ad-overlay", "ad_overlay", "zone-ad", 50))
	}
	comp.Layers = append(comp.Layers, fadeLayer("layer-fullscreen", "fullscreen", "", 100))
	return comp
}

// orientation — ось раскладки: явная из плана (vertical/horizontal) либо авто по
// длинной стороне (портрет H≥W → vertical).
func orientation(o string, c model.Size) string {
	if o == orientVertical || o == orientHorizontal {
		return o
	}
	if c.H >= c.W {
		return orientVertical
	}
	return orientHorizontal
}

// layout раскладывает блоки стопкой вдоль оси: vertical — по высоте (полосы во всю
// ширину), horizontal — по ширине (колонки во всю высоту). Последний блок добирает
// остаток пикселей (стык впритык, без щели от округления).
func layout(c model.Size, fr []float64, vertical bool) []model.Rect {
	n := len(fr)
	rects := make([]model.Rect, n)
	axis := c.H
	if !vertical {
		axis = c.W
	}
	pos := 0
	for i := range fr {
		size := axis - pos // последний блок — остаток
		if i < n-1 {
			size = int(math.Round(fr[i] * float64(axis)))
		}
		if vertical {
			rects[i] = model.Rect{X: 0, Y: pos, W: c.W, H: size}
		} else {
			rects[i] = model.Rect{X: pos, Y: 0, W: size, H: c.H}
		}
		pos += size
	}
	return rects
}

// fractionsFor — доли блоков вдоль оси. Если заданы pct — нормируем их к сумме 1;
// иначе авто (spec_8 §6): полосы info/social берут фикс-долю, реклама — остаток.
func fractionsFor(blocks []blk) []float64 {
	sum := 0
	for _, b := range blocks {
		sum += b.pct
	}
	if sum > 0 {
		out := make([]float64, len(blocks))
		for i, b := range blocks {
			out[i] = float64(b.pct) / float64(sum)
		}
		return out
	}
	kinds := make([]string, len(blocks))
	for i, b := range blocks {
		kinds[i] = b.kind
	}
	return autoFractions(kinds)
}

// autoFractions — авто-доли (spec_8 §6): полосы info/social — фикс, реклама —
// остаток; без рекламы полосы делят экран пропорционально своим долям.
func autoFractions(kinds []string) []float64 {
	used, hasAd := 0.0, false
	for _, k := range kinds {
		if k == blockAd {
			hasAd = true
			continue
		}
		used += bandFrac[k]
	}
	out := make([]float64, len(kinds))
	if hasAd {
		for i, k := range kinds {
			if k == blockAd {
				out[i] = 1 - used
			} else {
				out[i] = bandFrac[k]
			}
		}
		return out
	}
	for i, k := range kinds {
		if used > 0 {
			out[i] = bandFrac[k] / used
		} else {
			out[i] = 1.0 / float64(len(kinds))
		}
	}
	return out
}

// normalize оставляет известные блоки, убирает дубли (первый выигрывает) и
// упорядочивает по layoutOrder, сохраняя долю (pct).
func normalize(in []hubagent.ScreenBlock) []blk {
	seen := make(map[string]bool, len(in))
	pct := make(map[string]int, len(in))
	for _, b := range in {
		if (b.Kind == blockAd || b.Kind == blockInfo || b.Kind == blockSocial) && !seen[b.Kind] {
			seen[b.Kind] = true
			if b.Pct > 0 {
				pct[b.Kind] = b.Pct
			}
		}
	}
	var out []blk
	for _, k := range layoutOrder {
		if seen[k] {
			out = append(out, blk{kind: k, pct: pct[k]})
		}
	}
	return out
}

// signature — стабильная подпись экрана (WxH|orient|kind:pct,…) для идемпотентности.
func signature(c model.Size, orient string, blocks []blk) string {
	parts := make([]string, len(blocks))
	for i, b := range blocks {
		parts[i] = fmt.Sprintf("%s:%d", b.kind, b.pct)
	}
	return fmt.Sprintf("%dx%d|%s|%s", c.W, c.H, orient, strings.Join(parts, ","))
}

// fadeLayer — слой с fade-переходами 400мс, скрытый (как в seed-композиции).
func fadeLayer(id, kind, target string, z int) model.Layer {
	return model.Layer{
		ID:      id,
		Kind:    model.LayerKind(kind),
		Z:       z,
		Target:  target,
		Opacity: 1,
		Visible: false,
		Enter:   model.Transition{Kind: "fade", DurMs: 400},
		Exit:    model.Transition{Kind: "fade", DurMs: 400},
	}
}
