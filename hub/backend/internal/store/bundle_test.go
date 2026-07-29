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
	must(scopedOf(st).SavePlayer(model.Player{ID: "p5", Name: "p5", Mode: model.PlayerModePull, AdSlots: 14}))
	must(scopedOf(st).SavePartner(model.Partner{ID: "pepsi", Name: "Pepsi"}))
	must(scopedOf(st).SavePartner(model.Partner{ID: "fanta", Name: "Fanta"}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "a1", Kind: "video", Name: "a1.mp4", Path: "lib/a1.mp4", SHA256: "sha-a1", Size: 100, DurSec: 8, Width: 1920, Height: 1080}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "a2", Kind: "video", Name: "a2.mp4", Path: "lib/a2.mp4", SHA256: "sha-a2", Size: 200, DurSec: 6, Width: 1920, Height: 1080}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "ov", Kind: "alpha_video", Name: "ov.webm", Path: "lib/ov.webm", SHA256: "sha-ov", Size: 50, DurSec: 6, Width: 1920, Height: 1080}))
	must(scopedOf(st).SaveCampaign(model.Campaign{
		ID: "c1", Name: "Pepsi", PartnerID: "pepsi", ContractSlotID: "K-1",
		StartDate: "2026-07-01", EndDate: "2026-07-31", SlotsPerPlayer: 1, Status: model.CampaignScheduled,
		Creative: &model.Creative{Kind: model.CreativeStandard, AssetID: "a1", DurSec: 8, Fit: "cover"},
		Targets:  []model.CampaignTarget{{PlayerID: "p5", SlotPos: 1}},
	}))
	must(scopedOf(st).SaveCampaign(model.Campaign{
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
	b, err := scopedOf(st).CompileBundle("p5", "2026-07-14", 3, "")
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
	// v2-контракт (spec_13 §8.1): версии базы по sha + альфа-слои. Pepsi — одна
	// версия без альфы; Fanta — база + один local-слой placement=adzone.
	if len(d0.Items[0].BaseVersions) != 1 || d0.Items[0].BaseVersions[0].AssetSha != "sha-a1" || len(d0.Items[0].Alpha) != 0 {
		t.Fatalf("item0 v2: base=%v alpha=%+v", d0.Items[0].BaseVersions, d0.Items[0].Alpha)
	}
	if len(d0.Items[1].BaseVersions) != 1 || d0.Items[1].BaseVersions[0].AssetSha != "sha-a2" {
		t.Fatalf("item1 v2 base: %v", d0.Items[1].BaseVersions)
	}
	if len(d0.Items[1].Alpha) != 1 || d0.Items[1].Alpha[0].Placement != "adzone" ||
		len(d0.Items[1].Alpha[0].Versions) != 1 || d0.Items[1].Alpha[0].Versions[0] != "sha-ov" {
		t.Fatalf("item1 v2 alpha: %+v", d0.Items[1].Alpha)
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

// TestCompileBundleV2VersionsAndAlpha — креатив v2 (spec_13 §8): несколько версий
// базы + альфа-слои (fullscreen + regions + api). Проверяет: (1) версии/слои НЕ
// плодят слоты (один слот на позицию, §12); (2) baseVersions/alpha по sha в
// порядке ротации; (3) api-слой пропущен (§7); (4) все sha в манифесте; (5)
// legacy-зеркало для фолбэка (§8.3).
func TestCompileBundleV2VersionsAndAlpha(t *testing.T) {
	st := openTemp(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(scopedOf(st).SavePlayer(model.Player{ID: "p6", Name: "p6", Mode: model.PlayerModePull, AdSlots: 12, Width: 1080, Height: 1920}))
	must(scopedOf(st).SavePartner(model.Partner{ID: "kro", Name: "Kro"}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "a1", PartnerID: "kro", Kind: "video", Name: "ru.mp4", Path: "lib/ru.mp4", SHA256: "sha-a1", Size: 100, DurSec: 8, Width: 1080, Height: 1920}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "a3", PartnerID: "kro", Kind: "video", Name: "kz.mp4", Path: "lib/kz.mp4", SHA256: "sha-a3", Size: 120, DurSec: 10, Width: 1080, Height: 1920}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "ov", PartnerID: "kro", Kind: "alpha_video", Name: "fx.webm", Path: "lib/fx.webm", SHA256: "sha-ov", Size: 40, DurSec: 8}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "a4", PartnerID: "kro", Kind: "alpha_video", Name: "badge.webm", Path: "lib/badge.webm", SHA256: "sha-a4", Size: 30, DurSec: 6}))

	quad := model.Quad{TL: model.Point{X: 80, Y: 120}, TR: model.Point{X: 520, Y: 90}, BR: model.Point{X: 540, Y: 760}, BL: model.Point{X: 60, Y: 800}}
	must(scopedOf(st).SaveCampaign(model.Campaign{
		ID: "cv", Name: "Kro multi", PartnerID: "kro", ContractSlotID: "K-9",
		StartDate: "2026-07-01", EndDate: "2026-07-31", SlotsPerPlayer: 1, Status: model.CampaignScheduled,
		Creative: &model.Creative{
			Fit:  "cover",
			Base: []model.CreativeVersion{{AssetID: "a1", Label: "RU"}, {AssetID: "a3", Label: "KZ"}},
			Alpha: []model.AlphaLayer{
				{ID: "L0", Placement: model.AlphaFullscreen, Source: model.AlphaSourceLocal, Versions: []model.CreativeVersion{{AssetID: "ov"}}},
				{ID: "L1", Placement: model.AlphaRegions, Source: model.AlphaSourceLocal, Regions: []model.Quad{quad}, Versions: []model.CreativeVersion{{AssetID: "a4"}}},
				{ID: "L2", Placement: model.AlphaRegions, Source: model.AlphaSourceAPI, Regions: []model.Quad{quad}, APIURL: "https://x/api"},
			},
		},
		Targets: []model.CampaignTarget{{PlayerID: "p6", SlotPos: 3}},
	}))

	b, err := scopedOf(st).CompileBundle("p6", "2026-07-15", 1, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Days) != 1 || len(b.Days[0].Playlist.Items) != 1 {
		t.Fatalf("версии/слои не должны плодить слоты — один слот на позицию: %+v", b.Days)
	}
	it := b.Days[0].Playlist.Items[0]
	if len(it.BaseVersions) != 2 || it.BaseVersions[0].AssetSha != "sha-a1" || it.BaseVersions[1].AssetSha != "sha-a3" {
		t.Fatalf("baseVersions (порядок ротации): %v", it.BaseVersions)
	}
	if len(it.Alpha) != 2 {
		t.Fatalf("want 2 alpha layers (api-слой пропущен), got %d: %+v", len(it.Alpha), it.Alpha)
	}
	if it.Alpha[0].Placement != "fullscreen" || len(it.Alpha[0].Versions) != 1 || it.Alpha[0].Versions[0] != "sha-ov" {
		t.Fatalf("alpha0 fullscreen: %+v", it.Alpha[0])
	}
	if it.Alpha[1].Placement != "regions" || len(it.Alpha[1].Regions) != 1 || it.Alpha[1].Regions[0] != quad ||
		len(it.Alpha[1].Versions) != 1 || it.Alpha[1].Versions[0] != "sha-a4" {
		t.Fatalf("alpha1 regions: %+v", it.Alpha[1])
	}
	// Legacy-зеркало (§8.3): первая базовая версия + первый local-слой (fullscreen).
	if it.AssetSha != "sha-a1" || it.OverlaySha != "sha-ov" || it.OverlayTarget != "fullscreen" {
		t.Fatalf("legacy mirror: assetSha=%q overlaySha=%q target=%q", it.AssetSha, it.OverlaySha, it.OverlayTarget)
	}
	// Манифест: все 4 версии (2 базы + 2 local-альфы), api-файл не качаем.
	if len(b.Media) != 4 {
		t.Fatalf("manifest want 4 (все версии), got %d: %+v", len(b.Media), b.Media)
	}
	if b.Revision == "" {
		t.Fatal("revision empty")
	}
}

// TestCompileBundleTimeWidget — spec_15 §5: у версии базы time_of_day-виджет.
// Проверяет: (1) виджет доезжает до плана по sha; (2) ассеты окон в манифесте;
// (3) окно с недоступным ассетом выпадает; (4) legacy-зеркало = база версии.
func TestCompileBundleTimeWidget(t *testing.T) {
	st := openTemp(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(scopedOf(st).SavePlayer(model.Player{ID: "pw", Name: "pw", Mode: model.PlayerModePull, AdSlots: 12, Timezone: "Europe/Moscow"}))
	must(scopedOf(st).SavePartner(model.Partner{ID: "kro", Name: "Kro"}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "base", PartnerID: "kro", Kind: "video", Name: "base.mp4", Path: "lib/base.mp4", SHA256: "sha-base", Size: 100, DurSec: 8}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "morning", PartnerID: "kro", Kind: "video", Name: "morning.mp4", Path: "lib/morning.mp4", SHA256: "sha-morning", Size: 90, DurSec: 8}))
	// day-ролик НЕ загружаем в медиатеку → окно должно выпасть.

	must(scopedOf(st).SaveCampaign(model.Campaign{
		ID: "cw", Name: "Kro time", PartnerID: "kro", ContractSlotID: "K-1",
		StartDate: "2026-07-01", EndDate: "2026-07-31", SlotsPerPlayer: 1, Status: model.CampaignScheduled,
		Creative: &model.Creative{
			Fit: "cover",
			Base: []model.CreativeVersion{{AssetID: "base", Widget: &model.Widget{
				Type: model.WidgetTimeOfDay,
				TimeOfDay: &model.TimeOfDayWidget{Slots: []model.TimeSlot{
					{FromMin: 360, ToMin: 720, AssetID: "morning", Label: "Утро"},
					{FromMin: 720, ToMin: 1080, AssetID: "missingDay"}, // нет в медиатеке → выпадает
				}},
			}}},
		},
		Targets: []model.CampaignTarget{{PlayerID: "pw", SlotPos: 2}},
	}))

	b, err := scopedOf(st).CompileBundle("pw", "2026-07-15", 1, "")
	if err != nil {
		t.Fatal(err)
	}
	it := b.Days[0].Playlist.Items[0]
	if len(it.BaseVersions) != 1 || it.BaseVersions[0].AssetSha != "sha-base" {
		t.Fatalf("base version: %+v", it.BaseVersions)
	}
	w := it.BaseVersions[0].Widget
	if w == nil || w.Type != model.WidgetTimeOfDay || w.TimeOfDay == nil {
		t.Fatalf("widget missing: %+v", w)
	}
	// Таймзона экрана штампуется из player.Timezone (spec_15 §6).
	if w.TimeOfDay.TZ != "Europe/Moscow" {
		t.Fatalf("screen tz not stamped: %q", w.TimeOfDay.TZ)
	}
	if len(w.TimeOfDay.Slots) != 1 || w.TimeOfDay.Slots[0].AssetSha != "sha-morning" ||
		w.TimeOfDay.Slots[0].FromMin != 360 || w.TimeOfDay.Slots[0].Label != "Утро" {
		t.Fatalf("widget slots (missing window must drop): %+v", w.TimeOfDay.Slots)
	}
	if it.AssetSha != "sha-base" {
		t.Fatalf("legacy mirror base: %q", it.AssetSha)
	}
	// Манифест: база + ролик утреннего окна (day-ролик недоступен, не качаем).
	if len(b.Media) != 2 {
		t.Fatalf("manifest want 2 (база + утро), got %d: %+v", len(b.Media), b.Media)
	}
}

// TestCompileBundleTemperatureWidget — spec_14 §5: у версии базы температурный
// виджет. Проверяет: (1) пороги доезжают до плана по sha + citySource; (2) ассеты
// порогов в манифесте; (3) порог с недоступным ассетом выпадает; (4) staleAfterMin
// получает дефолт; (5) сам сигнал t° в план не кладём.
func TestCompileBundleTemperatureWidget(t *testing.T) {
	st := openTemp(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(scopedOf(st).SavePlayer(model.Player{ID: "pt", Name: "pt", Mode: model.PlayerModePull, AdSlots: 12}))
	must(scopedOf(st).SavePartner(model.Partner{ID: "kro", Name: "Kro"}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "base", PartnerID: "kro", Kind: "video", Name: "base.mp4", Path: "lib/base.mp4", SHA256: "sha-base", Size: 100, DurSec: 8}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "warm", PartnerID: "kro", Kind: "video", Name: "warm.mp4", Path: "lib/warm.mp4", SHA256: "sha-warm", Size: 90, DurSec: 8}))
	// hot-ролик НЕ загружаем → порог должен выпасть.

	must(scopedOf(st).SaveCampaign(model.Campaign{
		ID: "ct", Name: "Kro temp", PartnerID: "kro", ContractSlotID: "K-2",
		StartDate: "2026-07-01", EndDate: "2026-07-31", SlotsPerPlayer: 1, Status: model.CampaignScheduled,
		Creative: &model.Creative{
			Fit: "cover",
			Base: []model.CreativeVersion{{AssetID: "base", Widget: &model.Widget{
				Type: model.WidgetTemperature,
				Temperature: &model.TemperatureWidget{
					CitySource: model.CitySourceScreen,
					Thresholds: []model.TempThreshold{
						{AtOrAboveC: 20, AssetID: "warm", Label: "Тепло"},
						{AtOrAboveC: 30, AssetID: "hot"}, // нет в медиатеке → выпадает
					},
				},
			}}},
		},
		Targets: []model.CampaignTarget{{PlayerID: "pt", SlotPos: 2}},
	}))

	b, err := scopedOf(st).CompileBundle("pt", "2026-07-15", 1, "")
	if err != nil {
		t.Fatal(err)
	}
	it := b.Days[0].Playlist.Items[0]
	if len(it.BaseVersions) != 1 || it.BaseVersions[0].AssetSha != "sha-base" {
		t.Fatalf("base version: %+v", it.BaseVersions)
	}
	w := it.BaseVersions[0].Widget
	if w == nil || w.Type != model.WidgetTemperature || w.Temperature == nil {
		t.Fatalf("temperature widget missing: %+v", w)
	}
	tw := w.Temperature
	if tw.CitySource != model.CitySourceScreen || tw.StaleAfterMin != model.DefaultStaleAfterMin {
		t.Fatalf("temperature meta: %+v", tw)
	}
	if len(tw.Thresholds) != 1 || tw.Thresholds[0].AssetSha != "sha-warm" ||
		tw.Thresholds[0].AtOrAboveC != 20 || tw.Thresholds[0].Label != "Тепло" {
		t.Fatalf("thresholds (missing must drop): %+v", tw.Thresholds)
	}
	if len(b.Media) != 2 {
		t.Fatalf("manifest want 2 (база + тепло), got %d", len(b.Media))
	}
}

func TestCompileBundleEmptyDaysIncluded(t *testing.T) {
	st := openTemp(t)
	seedBundleFixture(t, st)

	// 30 июля..1 авг: 30–31 июля только Pepsi, 1 авг — вне сроков обеих (пусто).
	b, err := scopedOf(st).CompileBundle("p5", "2026-07-30", 3, "")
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
		b, err := scopedOf(st).CompileBundle("p5", from, days, "")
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
	if err := scopedOf(st).SaveCampaign(model.Campaign{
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
	b, err := scopedOf(st).CompileBundle("p5", "2026-07-15", 0, "https://hub.example.com/")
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
