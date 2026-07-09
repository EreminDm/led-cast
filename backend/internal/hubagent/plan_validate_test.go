package hubagent

import "testing"

// planWith собирает минимально-валидный план с одним днём и заданными слотами.
func planWith(adSlots int, items []PlanItem) Plan {
	media := []PlanMedia{}
	seen := map[string]bool{}
	for _, it := range items {
		if it.AssetSha != "" && !seen[it.AssetSha] {
			media = append(media, PlanMedia{SHA256: it.AssetSha, Size: 10})
			seen[it.AssetSha] = true
		}
	}
	return Plan{
		PlayerID:    "p1",
		Revision:    "r1",
		HorizonDays: 1,
		Days:        []PlanDay{{Date: "2026-07-09", Playlist: PlanPlaylist{ID: "hub-ad", AdSlots: adSlots, Items: items}}},
		Media:       media,
	}
}

// TestValidateSlotPos — spec_10: при заданной ёмкости slotPos в диапазоне и уникален;
// adSlots=0 или slotPos=0 (старый бандл) → проверка пропускается (обратная совместимость).
func TestValidateSlotPos(t *testing.T) {
	cases := []struct {
		name    string
		adSlots int
		items   []PlanItem
		wantErr bool
	}{
		{"valid", 14, []PlanItem{{AssetSha: "a", SlotPos: 1}, {AssetSha: "b", SlotPos: 5}}, false},
		{"out of range", 14, []PlanItem{{AssetSha: "a", SlotPos: 15}}, true},
		{"zero pos skipped (compat)", 14, []PlanItem{{AssetSha: "a", SlotPos: 0}}, false},
		{"duplicate", 14, []PlanItem{{AssetSha: "a", SlotPos: 2}, {AssetSha: "b", SlotPos: 2}}, true},
		{"no capacity skips", 0, []PlanItem{{AssetSha: "a", SlotPos: 99}}, false},
		{"zero slotPos skipped", 14, []PlanItem{{AssetSha: "a", SlotPos: 0}, {AssetSha: "b", SlotPos: 3}}, false},
	}
	for _, c := range cases {
		err := planWith(c.adSlots, c.items).validate("p1")
		if (err != nil) != c.wantErr {
			t.Errorf("%s: err=%v, wantErr=%v", c.name, err, c.wantErr)
		}
	}
}
