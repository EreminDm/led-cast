package store

import (
	"testing"
	"time"

	"ledcast/internal/model"
)

func TestSequenceMonotonicPerPlayer(t *testing.T) {
	st := openTemp(t)
	for want := int64(1); want <= 3; want++ {
		ev, err := st.CreatePlayEvent(model.PlayEvent{PlayerID: "p1", AssetID: "a", StartedAt: time.Now().UTC()})
		if err != nil {
			t.Fatal(err)
		}
		if ev.Sequence != want {
			t.Fatalf("player p1 seq = %d, want %d", ev.Sequence, want)
		}
	}
	// другой плеер — своя нумерация с 1
	ev, err := st.CreatePlayEvent(model.PlayEvent{PlayerID: "p2", AssetID: "a", StartedAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if ev.Sequence != 1 {
		t.Fatalf("player p2 first seq = %d, want 1", ev.Sequence)
	}
}

func TestCountsAndScreenTime(t *testing.T) {
	st := openTemp(t)
	now := time.Now().UTC()
	// pepsi: 2 показа по 10с; cola: 1 показ 5с
	mk := func(partner string, dur float64, asset string, slot int) {
		if _, err := st.CreatePlayEvent(model.PlayEvent{
			PlayerID: "p1", PlaylistID: "pl", SlotIndex: slot, AssetID: asset, AssetName: asset,
			PartnerID: partner, PartnerName: partner, StartedAt: now, DurationS: dur,
		}); err != nil {
			t.Fatal(err)
		}
	}
	mk("pepsi", 10, "a1", 0)
	mk("pepsi", 10, "a1", 0)
	mk("cola", 5, "a2", 1)

	counts, err := st.Counts(PlayFilter{})
	if err != nil {
		t.Fatal(err)
	}
	// a1/slot0 → 2, a2/slot1 → 1; отсортировано по count убыв.
	if len(counts) != 2 || counts[0].Count != 2 || counts[0].AssetID != "a1" {
		t.Fatalf("counts unexpected: %+v", counts)
	}

	stime, err := st.ScreenTime(PlayFilter{})
	if err != nil {
		t.Fatal(err)
	}
	// pepsi 20с (66.7%), cola 5с (16.7%)... total 25 → pepsi 80%, cola 20%
	var pepsi, cola ScreenTimeRow
	for _, r := range stime {
		if r.PartnerID == "pepsi" {
			pepsi = r
		}
		if r.PartnerID == "cola" {
			cola = r
		}
	}
	if pepsi.ScreenTimeS != 20 || pepsi.Plays != 2 {
		t.Fatalf("pepsi screentime = %+v", pepsi)
	}
	if pepsi.SharePct != 80 || cola.SharePct != 20 {
		t.Fatalf("share of voice wrong: pepsi=%v cola=%v", pepsi.SharePct, cola.SharePct)
	}
}

func TestRetentionDeletesOldAndShots(t *testing.T) {
	st := openTemp(t)
	old := time.Now().UTC().Add(-48 * time.Hour)
	recent := time.Now().UTC().Add(-1 * time.Hour)
	oldEv, _ := st.CreatePlayEvent(model.PlayEvent{PlayerID: "p", AssetID: "a", StartedAt: old})
	newEv, _ := st.CreatePlayEvent(model.PlayEvent{PlayerID: "p", AssetID: "a", StartedAt: recent})
	st.AddPlayShot(model.PlayShot{EventID: oldEv.ID, Phase: "start", Path: "analytics/x/start.jpg"})

	ids, err := st.DeleteOlderThan(time.Now().Add(-24 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != oldEv.ID {
		t.Fatalf("expected to purge old event %s, got %v", oldEv.ID, ids)
	}
	// старое событие и его скриншот ушли, свежее осталось
	plays, _ := st.ListPlays(PlayFilter{})
	if len(plays) != 1 || plays[0].ID != newEv.ID {
		t.Fatalf("expected only recent event left, got %d", len(plays))
	}
	var nShots int
	st.db.QueryRow(`SELECT COUNT(*) FROM play_shots`).Scan(&nShots)
	if nShots != 0 {
		t.Fatalf("expected shots cascaded away, got %d", nShots)
	}
}

// TestPlayedLabelRoundTrip — spec_14 §8 / spec_15 §10: атрибуция сыгравшего окна/
// порога (played_label) и t° на момент показа (played_temp_c) сохраняются и
// возвращаются в ListPlays.
func TestPlayedLabelRoundTrip(t *testing.T) {
	st := openTemp(t)
	now := time.Now().UTC()
	temp := 27.5
	if _, err := st.CreatePlayEvent(model.PlayEvent{
		PlayerID: "p", AssetID: "hot", AssetName: "hot.mp4", PlayedLabel: "Жара", PlayedTempC: &temp, StartedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	// Событие без t° (не темп-виджет) — played_temp_c остаётся NULL.
	if _, err := st.CreatePlayEvent(model.PlayEvent{PlayerID: "p", AssetID: "base", AssetName: "base.mp4", StartedAt: now.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	got, err := st.ListPlays(PlayFilter{})
	if err != nil {
		t.Fatal(err)
	}
	var hot, base *model.PlayEvent
	for i := range got {
		switch got[i].AssetName {
		case "hot.mp4":
			hot = &got[i]
		case "base.mp4":
			base = &got[i]
		}
	}
	if hot == nil || hot.PlayedLabel != "Жара" || hot.PlayedTempC == nil || *hot.PlayedTempC != 27.5 {
		t.Fatalf("temp attribution round-trip: %+v", hot)
	}
	if base == nil || base.PlayedTempC != nil {
		t.Fatalf("nil temp must stay nil: %+v", base)
	}
}

func TestListPlaysFilterByName(t *testing.T) {
	st := openTemp(t)
	now := time.Now().UTC()
	st.CreatePlayEvent(model.PlayEvent{PlayerID: "p", AssetID: "a1", AssetName: "promo.mp4", StartedAt: now})
	st.CreatePlayEvent(model.PlayEvent{PlayerID: "p", AssetID: "a2", AssetName: "news.png", StartedAt: now})

	got, err := st.ListPlays(PlayFilter{Name: "promo"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].AssetName != "promo.mp4" {
		t.Fatalf("name filter failed: %+v", got)
	}
}
