package dayrotation

import (
	"io"
	"log/slog"
	"testing"

	"ledcast/internal/hubagent"
	"ledcast/internal/model"
)

// --- фейки зависимостей ---

type fakePlan struct {
	plan  hubagent.Plan
	ok    bool
	today string
}

func (f *fakePlan) CurrentPlan() (hubagent.Plan, bool) { return f.plan, f.ok }
func (f *fakePlan) HubToday() string                   { return f.today }

type fakeMedia struct {
	ready   map[string]bool
	resolve map[string]string
}

func (f *fakeMedia) ResolveSlot(sha string) (string, bool) { id, ok := f.resolve[sha]; return id, ok }
func (f *fakeMedia) DayReady(date string) bool             { return f.ready[date] }

type fakeAct struct {
	zone       string
	activated  []model.Playlist
	deactivate int
}

func (f *fakeAct) AdZoneID() string { return f.zone }
func (f *fakeAct) Activate(_ string, pl model.Playlist) error {
	f.activated = append(f.activated, pl)
	return nil
}
func (f *fakeAct) Deactivate(string) error { f.deactivate++; return nil }

func day(date string, items ...hubagent.PlanItem) hubagent.PlanDay {
	if items == nil {
		items = []hubagent.PlanItem{}
	}
	return hubagent.PlanDay{Date: date, Playlist: hubagent.PlanPlaylist{ID: "hub-ad", Loop: true, Items: items}}
}

func planOf(days ...hubagent.PlanDay) hubagent.Plan {
	return hubagent.Plan{PlayerID: "p5", Revision: "r", HorizonDays: len(days), Days: days}
}

func newSched(p *fakePlan, m *fakeMedia, a *fakeAct) *Scheduler {
	return New(Config{Plan: p, Media: m, Act: a, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
}

func TestActivatesCurrentDayWithAttribution(t *testing.T) {
	p := &fakePlan{ok: true, today: "2026-07-08", plan: planOf(
		day("2026-07-07", hubagent.PlanItem{AssetSha: "shaX"}), // не сегодня
		day("2026-07-08",
			hubagent.PlanItem{AssetSha: "shaA", DurSec: 15, Fit: "cover", CreativeID: "cr1", PartnerID: "pepsi", ContractSlotID: "K-1"},
			hubagent.PlanItem{AssetSha: "shaB", OverlaySha: "shaOv", OverlayTarget: "ad_overlay", DurSec: 10, CreativeID: "cr2", PartnerID: "fanta", ContractSlotID: "K-2"},
		),
	)}
	m := &fakeMedia{
		ready:   map[string]bool{"2026-07-08": true},
		resolve: map[string]string{"shaA": "a1", "shaB": "b1", "shaOv": "o1"},
	}
	a := &fakeAct{zone: "zone-ad"}
	newSched(p, m, a).reevaluate()

	if len(a.activated) != 1 {
		t.Fatalf("want 1 activation, got %d", len(a.activated))
	}
	pl := a.activated[0]
	if pl.ID != "hub-ad" || !pl.Loop || len(pl.Items) != 2 {
		t.Fatalf("playlist shape: %+v", pl)
	}
	if pl.Items[0].AssetID != "a1" || pl.Items[0].ContractSlotID != "K-1" || pl.Items[0].PartnerID != "pepsi" {
		t.Fatalf("item0 attribution/resolve: %+v", pl.Items[0])
	}
	if pl.Items[1].AssetID != "b1" || pl.Items[1].Overlay != "o1" || pl.Items[1].OverlayTarget != "ad_overlay" || pl.Items[1].CreativeID != "cr2" {
		t.Fatalf("item1 overlay/attribution: %+v", pl.Items[1])
	}
}

// TestBuildsV2VersionsAndAlpha — слот плана v2 (spec_13 §9): версии базы + альфа-слои
// (fullscreen + regions) резолвятся в локальные asset_id, геометрия переносится,
// legacy-зеркало сохранено. Смена версий переактивирует день (новая signature).
func TestBuildsV2VersionsAndAlpha(t *testing.T) {
	quad := hubagent.Quad{TL: hubagent.Point{X: 80, Y: 120}, TR: hubagent.Point{X: 520, Y: 90}, BR: hubagent.Point{X: 540, Y: 760}, BL: hubagent.Point{X: 60, Y: 800}}
	slot := hubagent.PlanItem{
		AssetSha: "shaRu", OverlaySha: "shaFx", OverlayTarget: "fullscreen",
		DurSec: 8, Fit: "cover", CreativeID: "cr1", PartnerID: "kro", ContractSlotID: "K-9",
		BaseVersions: []hubagent.PlanBaseVersion{{AssetSha: "shaRu"}, {AssetSha: "shaKz"}},
		Alpha: []hubagent.PlanAlpha{
			{Placement: "fullscreen", Versions: []string{"shaFx"}},
			{Placement: "regions", Regions: []hubagent.Quad{quad}, Versions: []string{"shaBadge"}},
		},
	}
	p := &fakePlan{ok: true, today: "2026-07-08", plan: planOf(day("2026-07-08", slot))}
	m := &fakeMedia{
		ready:   map[string]bool{"2026-07-08": true},
		resolve: map[string]string{"shaRu": "ru", "shaKz": "kz", "shaFx": "fx", "shaBadge": "badge"},
	}
	a := &fakeAct{zone: "zone-ad"}
	s := newSched(p, m, a)
	s.reevaluate()

	if len(a.activated) != 1 || len(a.activated[0].Items) != 1 {
		t.Fatalf("want 1 activation with 1 slot: %+v", a.activated)
	}
	it := a.activated[0].Items[0]
	if it.AssetID != "ru" || it.Overlay != "fx" || it.OverlayTarget != "fullscreen" {
		t.Fatalf("legacy mirror: %+v", it)
	}
	if len(it.BaseVersions) != 2 || it.BaseVersions[0].AssetID != "ru" || it.BaseVersions[1].AssetID != "kz" {
		t.Fatalf("baseVersions resolve: %v", it.BaseVersions)
	}
	if len(it.Alpha) != 2 || it.Alpha[0].Placement != "fullscreen" || it.Alpha[0].Versions[0] != "fx" {
		t.Fatalf("alpha0: %+v", it.Alpha)
	}
	if it.Alpha[1].Placement != "regions" || len(it.Alpha[1].Regions) != 1 ||
		it.Alpha[1].Regions[0].TL.X != 80 || it.Alpha[1].Regions[0].BR.Y != 760 || it.Alpha[1].Versions[0] != "badge" {
		t.Fatalf("alpha1 regions geometry: %+v", it.Alpha[1])
	}

	// Смена набора версий базы → новая signature → повторная активация того же дня.
	p.plan.Days[0].Playlist.Items[0].BaseVersions = []hubagent.PlanBaseVersion{{AssetSha: "shaKz"}, {AssetSha: "shaRu"}}
	s.reevaluate()
	if len(a.activated) != 2 {
		t.Fatalf("version reorder must re-activate (new signature), got %d activations", len(a.activated))
	}
}

// TestBuildsVersionWidget — spec_15 §5: виджет версии резолвится sha→id; окно без
// файла на диске выпадает; виджет без окон становится nil.
func TestBuildsVersionWidget(t *testing.T) {
	widget := &hubagent.PlanWidget{Type: "time_of_day", TimeOfDay: &hubagent.PlanTimeOfDayWidget{
		TZ: "Asia/Almaty",
		Slots: []hubagent.PlanTimeSlot{
			{FromMin: 360, ToMin: 720, AssetSha: "shaMorning", Label: "Утро"},
			{FromMin: 720, ToMin: 1080, AssetSha: "shaMissing"}, // нет на диске → окно выпадает
		},
	}}
	slot := hubagent.PlanItem{
		AssetSha: "shaRu", DurSec: 8, Fit: "cover", CreativeID: "cr1", ContractSlotID: "K-9",
		BaseVersions: []hubagent.PlanBaseVersion{{AssetSha: "shaRu", Widget: widget}},
	}
	p := &fakePlan{ok: true, today: "2026-07-08", plan: planOf(day("2026-07-08", slot))}
	m := &fakeMedia{
		ready:   map[string]bool{"2026-07-08": true},
		resolve: map[string]string{"shaRu": "ru", "shaMorning": "morning"}, // shaMissing нет
	}
	a := &fakeAct{zone: "zone-ad"}
	s := newSched(p, m, a)
	s.reevaluate()

	if len(a.activated) != 1 || len(a.activated[0].Items) != 1 {
		t.Fatalf("want 1 activation with 1 slot: %+v", a.activated)
	}
	bv := a.activated[0].Items[0].BaseVersions
	if len(bv) != 1 || bv[0].AssetID != "ru" || bv[0].Widget == nil {
		t.Fatalf("base version widget resolve: %+v", bv)
	}
	w := bv[0].Widget.TimeOfDay
	if w == nil || w.TZ != "Asia/Almaty" || len(w.Slots) != 1 ||
		w.Slots[0].AssetID != "morning" || w.Slots[0].FromMin != 360 || w.Slots[0].Label != "Утро" {
		t.Fatalf("widget slots after resolve (missing dropped): %+v", w)
	}
}

// TestBuildsVersionTemperatureWidget — spec_14 §5: температурный виджет версии
// резолвится sha→id; порог без файла выпадает; citySource/stale переносятся.
func TestBuildsVersionTemperatureWidget(t *testing.T) {
	widget := &hubagent.PlanWidget{Type: "temperature", Temperature: &hubagent.PlanTemperatureWidget{
		CitySource: "screen", StaleAfterMin: 60,
		Thresholds: []hubagent.PlanTempThreshold{
			{AtOrAboveC: 20, AssetSha: "shaWarm", Label: "Тепло"},
			{AtOrAboveC: 30, AssetSha: "shaMissing"}, // нет на диске → выпадает
		},
	}}
	slot := hubagent.PlanItem{
		AssetSha: "shaBase", DurSec: 8, Fit: "cover", CreativeID: "cr1", ContractSlotID: "K-2",
		BaseVersions: []hubagent.PlanBaseVersion{{AssetSha: "shaBase", Widget: widget}},
	}
	p := &fakePlan{ok: true, today: "2026-07-08", plan: planOf(day("2026-07-08", slot))}
	m := &fakeMedia{
		ready:   map[string]bool{"2026-07-08": true},
		resolve: map[string]string{"shaBase": "base", "shaWarm": "warm"}, // shaMissing нет
	}
	a := &fakeAct{zone: "zone-ad"}
	s := newSched(p, m, a)
	s.reevaluate()

	bv := a.activated[0].Items[0].BaseVersions
	if len(bv) != 1 || bv[0].AssetID != "base" || bv[0].Widget == nil || bv[0].Widget.Temperature == nil {
		t.Fatalf("temperature widget resolve: %+v", bv)
	}
	tw := bv[0].Widget.Temperature
	if tw.CitySource != "screen" || tw.StaleAfterMin != 60 || len(tw.Thresholds) != 1 ||
		tw.Thresholds[0].AssetID != "warm" || tw.Thresholds[0].AtOrAboveC != 20 || tw.Thresholds[0].Label != "Тепло" {
		t.Fatalf("thresholds after resolve (missing dropped): %+v", tw)
	}
}

func TestRotationOnDayBoundary(t *testing.T) {
	p := &fakePlan{ok: true, today: "2026-07-08", plan: planOf(
		day("2026-07-08", hubagent.PlanItem{AssetSha: "shaA"}),
		day("2026-07-09", hubagent.PlanItem{AssetSha: "shaB"}),
	)}
	m := &fakeMedia{
		ready:   map[string]bool{"2026-07-08": true, "2026-07-09": true},
		resolve: map[string]string{"shaA": "a1", "shaB": "b1"},
	}
	a := &fakeAct{zone: "zone-ad"}
	s := newSched(p, m, a)

	s.reevaluate() // день 08 → a1
	p.today = "2026-07-09"
	s.reevaluate() // суточная граница → день 09 → b1

	if len(a.activated) != 2 {
		t.Fatalf("want 2 activations across boundary, got %d", len(a.activated))
	}
	if a.activated[0].Items[0].AssetID != "a1" || a.activated[1].Items[0].AssetID != "b1" {
		t.Fatalf("rotation wrong: %s then %s", a.activated[0].Items[0].AssetID, a.activated[1].Items[0].AssetID)
	}
}

func TestGateHoldsUntilMediaReady(t *testing.T) {
	p := &fakePlan{ok: true, today: "2026-07-08", plan: planOf(
		day("2026-07-08", hubagent.PlanItem{AssetSha: "shaA"}),
	)}
	m := &fakeMedia{ready: map[string]bool{}, resolve: map[string]string{"shaA": "a1"}}
	a := &fakeAct{zone: "zone-ad"}
	s := newSched(p, m, a)

	s.reevaluate() // media не готово → hold
	if len(a.activated) != 0 {
		t.Fatalf("must hold while media not ready, got %d activations", len(a.activated))
	}
	m.ready["2026-07-08"] = true
	s.reevaluate() // готово → активация
	if len(a.activated) != 1 {
		t.Fatalf("must activate once ready, got %d", len(a.activated))
	}
}

func TestEmptyDayDeactivatesIdempotent(t *testing.T) {
	p := &fakePlan{ok: true, today: "2026-07-08", plan: planOf(day("2026-07-08"))}
	m := &fakeMedia{ready: map[string]bool{"2026-07-08": true}}
	a := &fakeAct{zone: "zone-ad"}
	s := newSched(p, m, a)

	s.reevaluate()
	s.reevaluate() // повтор — идемпотентно
	if a.deactivate != 1 {
		t.Fatalf("empty day must deactivate once, got %d", a.deactivate)
	}
	if len(a.activated) != 0 {
		t.Fatalf("empty day must not activate")
	}
}

func TestNoDayKeepsCurrent(t *testing.T) {
	p := &fakePlan{ok: true, today: "2026-07-20", plan: planOf(day("2026-07-08", hubagent.PlanItem{AssetSha: "shaA"}))}
	m := &fakeMedia{ready: map[string]bool{"2026-07-08": true}, resolve: map[string]string{"shaA": "a1"}}
	a := &fakeAct{zone: "zone-ad"}
	newSched(p, m, a).reevaluate()

	if len(a.activated) != 0 || a.deactivate != 0 {
		t.Fatalf("out-of-horizon day must keep current: act=%d deact=%d", len(a.activated), a.deactivate)
	}
}

func TestNoAdZoneNoop(t *testing.T) {
	p := &fakePlan{ok: true, today: "2026-07-08", plan: planOf(day("2026-07-08", hubagent.PlanItem{AssetSha: "shaA"}))}
	m := &fakeMedia{ready: map[string]bool{"2026-07-08": true}, resolve: map[string]string{"shaA": "a1"}}
	a := &fakeAct{zone: ""} // нет ad-зоны
	newSched(p, m, a).reevaluate()
	if len(a.activated) != 0 {
		t.Fatalf("no ad zone must be no-op, got %d", len(a.activated))
	}
}

func TestIdempotentSameDaySameSet(t *testing.T) {
	p := &fakePlan{ok: true, today: "2026-07-08", plan: planOf(day("2026-07-08", hubagent.PlanItem{AssetSha: "shaA"}))}
	m := &fakeMedia{ready: map[string]bool{"2026-07-08": true}, resolve: map[string]string{"shaA": "a1"}}
	a := &fakeAct{zone: "zone-ad"}
	s := newSched(p, m, a)
	s.reevaluate()
	s.reevaluate()
	s.reevaluate()
	if len(a.activated) != 1 {
		t.Fatalf("same day+set must activate once, got %d", len(a.activated))
	}
}

func TestNoPlanNoop(t *testing.T) {
	p := &fakePlan{ok: false} // плана ещё нет
	a := &fakeAct{zone: "zone-ad"}
	newSched(p, &fakeMedia{}, a).reevaluate()
	if len(a.activated) != 0 || a.deactivate != 0 {
		t.Fatal("no plan must be no-op")
	}
}
