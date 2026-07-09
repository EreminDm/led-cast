package api

import (
	"testing"

	"ledcasthub/internal/model"
)

// TestPlaceSlots — раскладка слотов плана по slotPos в сетку 1..capacity (spec_11).
func TestPlaceSlots(t *testing.T) {
	items := []model.PlanItem{{AssetSha: "a", SlotPos: 1}, {AssetSha: "b", SlotPos: 3}}
	byPos, n := placeSlots(items, 4)
	if n != 4 {
		t.Fatalf("capacity=%d, want 4", n)
	}
	if byPos[1].AssetSha != "a" || byPos[3].AssetSha != "b" {
		t.Fatalf("placement wrong: %+v", byPos)
	}
	if _, ok := byPos[2]; ok {
		t.Fatalf("pos 2 must be free")
	}
	// Без ёмкости — плоский список.
	byPos0, n0 := placeSlots(items, 0)
	if n0 != 2 || byPos0[1].AssetSha != "a" || byPos0[2].AssetSha != "b" {
		t.Fatalf("no-capacity placement wrong: n=%d %+v", n0, byPos0)
	}
}

// TestParseNotReady — разбор карты не-готовых из отчёта; битое/пусто → пустая карта.
func TestParseNotReady(t *testing.T) {
	nr := parseNotReady(`[{"sha":"x","state":"downloading","percent":42.5},{"sha":"y","state":"failed"}]`)
	if len(nr) != 2 {
		t.Fatalf("len=%d, want 2", len(nr))
	}
	if nr["x"].State != "downloading" || nr["x"].Percent != 42.5 {
		t.Errorf("x=%+v", nr["x"])
	}
	if nr["y"].State != "failed" {
		t.Errorf("y=%+v", nr["y"])
	}
	if len(parseNotReady("")) != 0 || len(parseNotReady("not-json")) != 0 {
		t.Errorf("empty/bad JSON must yield empty map")
	}
}

// TestCalSlotState — состояние слота из отчёта: unknown без репорта, ready если не в
// карте не-готовых, иначе состояние из карты; оверлей учитывается как худший.
func TestCalSlotState(t *testing.T) {
	nr := map[string]nrEntry{
		"dl":    {State: "downloading", Percent: 40},
		"verif": {State: "verifying"},
		"fail":  {State: "failed"},
		"ov":    {State: "downloading", Percent: 30},
	}
	cases := []struct {
		name       string
		asset, ovl string
		hasRT      bool
		wantState  string
		wantPct    float64
	}{
		{"no report", "have", "", false, rtcUnknown, 0},
		{"ready (not in map)", "have", "", true, rtcReady, 0},
		{"downloading", "dl", "", true, rtcDownloading, 40},
		{"verifying", "verif", "", true, rtcVerifying, 0},
		{"failed", "fail", "", true, rtcFailed, 0},
		{"overlay worse", "have", "ov", true, rtcDownloading, 30}, // основной ready, оверлей качается
		{"main failed beats overlay", "fail", "ov", true, rtcFailed, 0},
	}
	for _, c := range cases {
		st, pctv := calSlotState(c.asset, c.ovl, c.hasRT, nr)
		if st != c.wantState || pctv != c.wantPct {
			t.Errorf("%s: got %q/%.0f, want %q/%.0f", c.name, st, pctv, c.wantState, c.wantPct)
		}
	}
}
