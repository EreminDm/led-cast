package screen

import (
	"testing"

	"ledcast/internal/hubagent"
	"ledcast/internal/model"
)

func sb(kind string, pct int) hubagent.ScreenBlock { return hubagent.ScreenBlock{Kind: kind, Pct: pct} }

// normalize: известные блоки, дедуп (первый выигрывает), порядок layoutOrder, pct.
func TestNormalizeOrderFilterDedupPct(t *testing.T) {
	got := normalize([]hubagent.ScreenBlock{sb("ad", 68), sb("social", 20), sb("bogus", 5), sb("info", 12), sb("ad", 99)})
	want := []blk{{"info", 12}, {"social", 20}, {"ad", 68}}
	if len(got) != len(want) {
		t.Fatalf("len=%d want %d (%+v)", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// Заданные pct → доли нормируются к сумме 1; незаданные → авто (spec_8 §6).
func TestFractions(t *testing.T) {
	fr := fractionsFor([]blk{{"info", 10}, {"ad", 90}})
	if fr[0] != 0.1 || fr[1] != 0.9 {
		t.Fatalf("explicit pct → %v, want [0.1 0.9]", fr)
	}
	auto := fractionsFor([]blk{{"info", 0}, {"social", 0}, {"ad", 0}})
	if auto[0] != 0.12 || auto[1] != 0.20 || auto[2] <= auto[0]+auto[1] {
		t.Fatalf("auto → %v, want info .12 social .20 ad остаток", auto)
	}
}

// orientation: явная приоритетнее; пусто → авто по длинной стороне.
func TestOrientation(t *testing.T) {
	if orientation("horizontal", model.Size{W: 480, H: 1000}) != orientHorizontal {
		t.Fatal("явная horizontal должна побеждать аспект")
	}
	if orientation("", model.Size{W: 480, H: 1000}) != orientVertical {
		t.Fatal("портрет без ориентации → vertical")
	}
	if orientation("", model.Size{W: 960, H: 480}) != orientHorizontal {
		t.Fatal("ландшафт без ориентации → horizontal")
	}
}

// Вертикальная раскладка по явным долям: полосы во всю ширину, стык без щелей.
func TestLayoutVerticalByPct(t *testing.T) {
	c := model.Size{W: 480, H: 1000}
	rects := layout(c, fractionsFor([]blk{{"info", 10}, {"social", 30}, {"ad", 60}}), true)
	want := []int{100, 300, 600} // высоты по долям; последний добирает остаток
	y := 0
	for i, r := range rects {
		if r.X != 0 || r.W != c.W || r.Y != y || r.H != want[i] {
			t.Fatalf("[%d] = %+v, want Y=%d H=%d W=%d", i, r, y, want[i], c.W)
		}
		y += r.H
	}
	if y != c.H {
		t.Fatalf("сумма высот %d != %d", y, c.H)
	}
}

// Горизонтальная раскладка: колонки во всю высоту, сумма ширин == W.
func TestLayoutHorizontal(t *testing.T) {
	c := model.Size{W: 1000, H: 560}
	rects := layout(c, fractionsFor([]blk{{"info", 25}, {"ad", 75}}), false)
	x := 0
	for i, r := range rects {
		if r.Y != 0 || r.H != c.H || r.X != x {
			t.Fatalf("[%d] = %+v (Y/H/X)", i, r)
		}
		x += r.W
	}
	if x != c.W {
		t.Fatalf("сумма ширин %d != %d", x, c.W)
	}
}

// build: canvas, зоны по долям/ориентации, ad-зона хранит плейлист, слои.
func TestBuildByPctCarriesPlaylist(t *testing.T) {
	cur := model.Composition{ID: "default", Name: "default",
		Zones: []model.Zone{{ID: "zone-ad", Kind: model.ZoneAd, Playlist: "hub-ad"}}}
	comp := build("default", model.Size{W: 480, H: 1000},
		[]blk{{"info", 10}, {"social", 30}, {"ad", 60}}, orientVertical, cur)
	if comp.Canvas != (model.Size{W: 480, H: 1000}) {
		t.Fatalf("canvas %+v", comp.Canvas)
	}
	byKind := map[model.ZoneKind]model.Zone{}
	for _, z := range comp.Zones {
		byKind[z.Kind] = z
	}
	if byKind[model.ZoneAd].Playlist != "hub-ad" {
		t.Fatalf("ad playlist = %q, want hub-ad", byKind[model.ZoneAd].Playlist)
	}
	if byKind[model.ZoneInfo].Rect.H != 100 || byKind[model.ZoneAd].Rect.H != 600 {
		t.Fatalf("доли не применились: info %+v ad %+v", byKind[model.ZoneInfo].Rect, byKind[model.ZoneAd].Rect)
	}
	if len(comp.Layers) != 2 {
		t.Fatalf("layers=%d, want ad_overlay+fullscreen", len(comp.Layers))
	}
}

// Без ad — нет ad-зоны и слоя ad_overlay (только fullscreen).
func TestBuildNoAd(t *testing.T) {
	comp := build("default", model.Size{W: 480, H: 1000}, []blk{{"info", 40}, {"social", 60}}, orientVertical, model.Composition{})
	for _, z := range comp.Zones {
		if z.Kind == model.ZoneAd {
			t.Fatalf("не должно быть ad-зоны: %+v", comp.Zones)
		}
	}
	if len(comp.Layers) != 1 || comp.Layers[0].Kind != model.LayerKind("fullscreen") {
		t.Fatalf("layers = %+v, want только fullscreen", comp.Layers)
	}
}
