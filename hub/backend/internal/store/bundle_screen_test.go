package store

import (
	"testing"

	"ledcasthub/internal/model"
)

// CompileBundle кладёт секцию screen для плеера с заданным разрешением (spec_8),
// не кладёт — без него, и меняет revision при смене экрана (плеер переприменит).
func TestCompileBundleScreen(t *testing.T) {
	st := openTemp(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	must(scopedOf(st).SavePlayer(model.Player{
		ID: "s1", Name: "s1", Mode: model.PlayerModePull, AdSlots: 14,
		Width: 480, Height: 1000, Orientation: model.OrientVertical,
		Blocks: []model.ScreenBlock{{Kind: model.BlockInfo, Pct: 12}, {Kind: model.BlockSocial, Pct: 20}, {Kind: model.BlockAd, Pct: 68}},
	}))
	b, err := scopedOf(st).CompileBundle("s1", "2026-07-14", 2, "")
	if err != nil {
		t.Fatal(err)
	}
	if b.Screen == nil {
		t.Fatal("screen отсутствует в бандле плеера с разрешением")
	}
	if b.Screen.W != 480 || b.Screen.H != 1000 || b.Screen.Orientation != model.OrientVertical {
		t.Fatalf("screen = %dx%d %s", b.Screen.W, b.Screen.H, b.Screen.Orientation)
	}
	if len(b.Screen.Blocks) != 3 || b.Screen.Blocks[2].Kind != model.BlockAd || b.Screen.Blocks[2].Pct != 68 {
		t.Fatalf("screen blocks = %+v, want info/social/ad с pct 12/20/68", b.Screen.Blocks)
	}
	rev1 := b.Revision

	// Плеер без разрешения → screen == nil (обратная совместимость).
	must(scopedOf(st).SavePlayer(model.Player{ID: "s2", Name: "s2", Mode: model.PlayerModePull, AdSlots: 14}))
	b2, err := scopedOf(st).CompileBundle("s2", "2026-07-14", 2, "")
	if err != nil {
		t.Fatal(err)
	}
	if b2.Screen != nil {
		t.Fatalf("screen должен быть nil без разрешения: %+v", b2.Screen)
	}

	// Смена экрана → новая revision (иначе плеер не переприменит композицию).
	must(scopedOf(st).SavePlayer(model.Player{
		ID: "s1", Name: "s1", Mode: model.PlayerModePull, AdSlots: 14,
		Width: 600, Height: 960, Blocks: []model.ScreenBlock{{Kind: model.BlockAd, Pct: 100}},
	}))
	b3, err := scopedOf(st).CompileBundle("s1", "2026-07-14", 2, "")
	if err != nil {
		t.Fatal(err)
	}
	if b3.Revision == rev1 {
		t.Fatal("revision не изменился при смене экрана")
	}
}
