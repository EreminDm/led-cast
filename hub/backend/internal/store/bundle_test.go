package store

import (
	"sort"
	"testing"

	"ledcasthub/internal/model"
)

// seedBundleFixture заводит плеер p5, партнёров и два креатива:
// Pepsi standard (asset a1) весь июль @#1; Fanta alpha_overlay (a2 + оверлей ov)
// 10–20 июля @#2. Ассеты с sha/размером для манифеста.
func seedBundleFixture(t *testing.T, st *Store) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.SavePlayer(model.Player{ID: "p5", Name: "p5", Mode: model.PlayerModePull, AdSlots: 14}))
	must(st.SavePartner(model.Partner{ID: "pepsi", Name: "Pepsi"}))
	must(st.SavePartner(model.Partner{ID: "fanta", Name: "Fanta"}))
	must(st.SaveAsset(model.Asset{ID: "a1", Kind: "video", Name: "a1.mp4", Path: "lib/a1.mp4", SHA256: "sha-a1", Size: 100, DurSec: 8, Width: 1920, Height: 1080}))
	must(st.SaveAsset(model.Asset{ID: "a2", Kind: "video", Name: "a2.mp4", Path: "lib/a2.mp4", SHA256: "sha-a2", Size: 200, DurSec: 6, Width: 1920, Height: 1080}))
	must(st.SaveAsset(model.Asset{ID: "ov", Kind: "alpha_video", Name: "ov.webm", Path: "lib/ov.webm", SHA256: "sha-ov", Size: 50, DurSec: 6, Width: 1920, Height: 1080}))
	must(st.SaveCampaign(model.Campaign{
		ID: "c1", Name: "Pepsi", PartnerID: "pepsi", ContractSlotID: "K-1",
		StartDate: "2026-07-01", EndDate: "2026-07-31", SlotsPerPlayer: 1, Status: model.CampaignScheduled,
		Creative: &model.Creative{Kind: model.CreativeStandard, AssetID: "a1", DurSec: 8, Fit: "cover"},
		Targets:  []model.CampaignTarget{{PlayerID: "p5", SlotPos: 1}},
	}))
	must(st.SaveCampaign(model.Campaign{
		ID: "c2", Name: "Fanta", PartnerID: "fanta", ContractSlotID: "K-2",
		StartDate: "2026-07-10", EndDate: "2026-07-20", SlotsPerPlayer: 1, Status: model.CampaignScheduled,
		Creative: &model.Creative{Kind: model.CreativeAlphaOverlay, AssetID: "a2", OverlayAssetID: "ov", DurSec: 6, Fit: "cover"},
		Targets:  []model.CampaignTarget{{PlayerID: "p5", SlotPos: 2}},
	}))
}

func TestCompileBundleShapeAndDedup(t *testing.T) {
	st := openTemp(t)
	seedBundleFixture(t, st)

	// 14–16 июля: обе кампании активны все три дня.
	b, err := st.CompileBundle("p5", "2026-07-14", 3, "")
	if err != nil {
		t.Fatal(err)
	}
	if b.PlayerID != "p5" || b.HorizonDays != 3 || len(b.Days) != 3 {
		t.Fatalf("bundle head: player=%s horizon=%d days=%d", b.PlayerID, b.HorizonDays, len(b.Days))
	}
	if b.Days[0].Date != "2026-07-14" || b.Days[2].Date != "2026-07-16" {
		t.Fatalf("day dates: %s .. %s", b.Days[0].Date, b.Days[2].Date)
	}
	// Слоты адресуются по sha, оверлей — по sha; hub-контекста нет.
	d0 := b.Days[0].Playlist
	if !d0.Loop || len(d0.Items) != 2 {
		t.Fatalf("day0 playlist: loop=%v items=%d", d0.Loop, len(d0.Items))
	}
	if d0.Items[0].AssetSha != "sha-a1" || d0.Items[0].OverlaySha != "" {
		t.Fatalf("item0 (pepsi): %+v", d0.Items[0])
	}
	if d0.Items[1].AssetSha != "sha-a2" || d0.Items[1].OverlaySha != "sha-ov" || d0.Items[1].OverlayTarget != "ad_overlay" {
		t.Fatalf("item1 (fanta): %+v", d0.Items[1])
	}
	if d0.Items[0].ContractSlotID != "K-1" || d0.Items[1].PartnerID != "fanta" {
		t.Fatalf("attribution lost: %+v %+v", d0.Items[0], d0.Items[1])
	}
	// Манифест: 3 уникальных медиа за весь горизонт (a1 встречается в каждом дне,
	// но дедуплицируется), отсортированы по sha, без url (base пуст).
	if len(b.Media) != 3 {
		t.Fatalf("manifest dedup: want 3 unique media, got %d: %+v", len(b.Media), b.Media)
	}
	shas := []string{b.Media[0].SHA256, b.Media[1].SHA256, b.Media[2].SHA256}
	if !sort.StringsAreSorted(shas) {
		t.Fatalf("manifest not sorted by sha: %v", shas)
	}
	for _, m := range b.Media {
		if m.URL != "" {
			t.Fatalf("url must be empty without public_base_url: %+v", m)
		}
		if m.SHA256 == "sha-a1" && (m.Size != 100 || m.Path != "lib/a1.mp4" || m.Kind != "video") {
			t.Fatalf("a1 media meta: %+v", m)
		}
	}
	if b.Revision == "" {
		t.Fatal("revision empty")
	}
}

func TestCompileBundleEmptyDaysIncluded(t *testing.T) {
	st := openTemp(t)
	seedBundleFixture(t, st)

	// 30 июля..1 авг: 30–31 июля только Pepsi, 1 авг — вне сроков обеих (пусто).
	b, err := st.CompileBundle("p5", "2026-07-30", 3, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Days) != 3 {
		t.Fatalf("want 3 days incl. empty, got %d", len(b.Days))
	}
	if len(b.Days[0].Playlist.Items) != 1 || b.Days[0].Playlist.Items[0].AssetSha != "sha-a1" {
		t.Fatalf("2026-07-30 should be Pepsi-only: %+v", b.Days[0].Playlist.Items)
	}
	last := b.Days[2]
	if last.Date != "2026-08-01" || len(last.Playlist.Items) != 0 {
		t.Fatalf("2026-08-01 must be present and empty: %+v", last)
	}
	if last.Playlist.Items == nil {
		t.Fatal("empty day items must be [] not null")
	}
}

func TestCompileBundleRevisionStabilityAndChange(t *testing.T) {
	st := openTemp(t)
	seedBundleFixture(t, st)

	rev := func(from string, days int) string {
		b, err := st.CompileBundle("p5", from, days, "")
		if err != nil {
			t.Fatal(err)
		}
		return b.Revision
	}

	// Идемпотентность: тот же контент → та же revision.
	if rev("2026-07-14", 3) != rev("2026-07-14", 3) {
		t.Fatal("revision must be stable on identical content")
	}
	// Сдвиг окна выкидывает Fanta (до 10 июля) → контент меняется → revision другая.
	if rev("2026-07-14", 3) == rev("2026-07-05", 3) {
		t.Fatal("revision must change when window shifts campaigns in/out")
	}
	// Изменение брони кампании → revision меняется.
	before := rev("2026-07-14", 3)
	if err := st.SaveCampaign(model.Campaign{
		ID: "c2", Name: "Fanta", PartnerID: "fanta", ContractSlotID: "K-2",
		StartDate: "2026-07-10", EndDate: "2026-07-12", SlotsPerPlayer: 1, Status: model.CampaignScheduled,
		Creative: &model.Creative{Kind: model.CreativeAlphaOverlay, AssetID: "a2", OverlayAssetID: "ov", DurSec: 6, Fit: "cover"},
		Targets:  []model.CampaignTarget{{PlayerID: "p5", SlotPos: 2}},
	}); err != nil {
		t.Fatal(err)
	}
	if before == rev("2026-07-14", 3) {
		t.Fatal("revision must change after campaign booking change")
	}
}

func TestCompileBundlePublicBaseURLAndClamp(t *testing.T) {
	st := openTemp(t)
	seedBundleFixture(t, st)

	// public_base_url задан (с хвостовым слэшем) → абсолютные url в манифесте.
	b, err := st.CompileBundle("p5", "2026-07-15", 0, "https://hub.example.com/")
	if err != nil {
		t.Fatal(err)
	}
	// horizonDays=0 → дефолт 8.
	if b.HorizonDays != model.DefaultPlanHorizonDays || len(b.Days) != model.DefaultPlanHorizonDays {
		t.Fatalf("horizon clamp: horizon=%d days=%d", b.HorizonDays, len(b.Days))
	}
	for _, m := range b.Media {
		if m.SHA256 == "sha-a1" && m.URL != "https://hub.example.com/media/lib/a1.mp4" {
			t.Fatalf("absolute url wrong: %q", m.URL)
		}
	}
}
