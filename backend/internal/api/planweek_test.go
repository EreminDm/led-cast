package api

import (
	"testing"

	"ledcast/internal/hubagent"
	"ledcast/internal/model"
)

// TestPlaceItems — раскладка слотов по slotPos в сетку 1..capacity (spec_10).
func TestPlaceItems(t *testing.T) {
	items := []hubagent.PlanItem{
		{AssetSha: "a", SlotPos: 1},
		{AssetSha: "b", SlotPos: 3},
	}
	byPos, seq := placeItems(items, 4)
	if len(seq) != 2 {
		t.Fatalf("seq=%d, want 2", len(seq))
	}
	if byPos[1].AssetSha != "a" || byPos[3].AssetSha != "b" {
		t.Fatalf("placement by slotPos wrong: %+v", byPos)
	}
	if _, ok := byPos[2]; ok {
		t.Fatalf("pos 2 must be free")
	}
	if _, ok := byPos[4]; ok {
		t.Fatalf("pos 4 must be free")
	}
}

// TestPlaceItemsNoCapacity — старый бандл без ёмкости → плоский список по порядку.
func TestPlaceItemsNoCapacity(t *testing.T) {
	items := []hubagent.PlanItem{{AssetSha: "a"}, {AssetSha: "b"}}
	byPos, _ := placeItems(items, 0)
	if byPos[1].AssetSha != "a" || byPos[2].AssetSha != "b" {
		t.Fatalf("sequential placement wrong: %+v", byPos)
	}
}

// TestPlaceItemsLeftover — элемент без валидного slotPos добирается в свободную позицию.
func TestPlaceItemsLeftover(t *testing.T) {
	items := []hubagent.PlanItem{
		{AssetSha: "a", SlotPos: 1},
		{AssetSha: "b", SlotPos: 0}, // без позиции → в первую свободную (2)
	}
	byPos, _ := placeItems(items, 4)
	if byPos[1].AssetSha != "a" || byPos[2].AssetSha != "b" {
		t.Fatalf("leftover placement wrong: %+v", byPos)
	}
}

// TestAssetState — состояние ассета: ready/downloading(%)/failed/pending (spec_10 §3).
func TestAssetState(t *testing.T) {
	ready := func(sha string) bool { return sha == "have" }
	tx := map[string]model.Transfer{
		"dl":     {SHA256: "dl", Status: model.TransferDownloading, Received: 50, Size: 100},
		"dldone": {SHA256: "dldone", Status: model.TransferDownloading, Received: 100, Size: 100},
		"verif":  {SHA256: "verif", Status: model.TransferVerifying, Received: 100, Size: 100},
		"ingest": {SHA256: "ingest", Status: model.TransferIngesting, Received: 100, Size: 100},
		"fail":   {SHA256: "fail", Status: model.TransferFailed},
	}
	cases := []struct {
		sha       string
		wantState string
		wantPct   float64
	}{
		{"have", slotReady, 0},
		{"dl", slotDownloading, 50},
		{"dldone", slotVerifying, 0}, // все байты, ещё не готов → обработка, не «downloading 100%»
		{"verif", slotVerifying, 0},
		{"ingest", slotVerifying, 0},
		{"fail", slotFailed, 0},
		{"missing", slotPending, 0},
	}
	for _, c := range cases {
		st, pctv := assetState(c.sha, ready, tx)
		if st != c.wantState || pctv != c.wantPct {
			t.Errorf("assetState(%q)=%q/%.0f, want %q/%.0f", c.sha, st, pctv, c.wantState, c.wantPct)
		}
	}
}

// TestWorseState — слот с оверлеем = «худшее» из двух состояний, процент — минимум.
func TestWorseState(t *testing.T) {
	cases := []struct {
		aS   string
		aP   float64
		bS   string
		bP   float64
		want string
		wP   float64
	}{
		{slotReady, 0, slotDownloading, 40, slotDownloading, 40},
		{slotReady, 0, slotFailed, 0, slotFailed, 0},
		{slotDownloading, 60, slotDownloading, 40, slotDownloading, 40},
		{slotReady, 0, slotReady, 0, slotReady, 0},
		{slotDownloading, 30, slotPending, 0, slotPending, 0},
	}
	for i, c := range cases {
		st, p := worseState(c.aS, c.aP, c.bS, c.bP)
		if st != c.want || p != c.wP {
			t.Errorf("case %d: got %q/%.0f, want %q/%.0f", i, st, p, c.want, c.wP)
		}
	}
}
