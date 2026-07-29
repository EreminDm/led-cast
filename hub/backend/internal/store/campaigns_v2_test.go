package store

import (
	"testing"

	"ledcasthub/internal/model"
)

// TestCreativeV2RoundTripAndLegacyMirror — spec_13 §4/§13: v2-креатив (версии базы +
// альфа-слои) сохраняется и читается без потерь, а legacy-зеркало (kind/asset_id/
// overlay_asset_id) заполняется из Base[0]/первого рабочего альфа-слоя — компилятор
// плана продолжает работать до перехода на v2.
func TestCreativeV2RoundTripAndLegacyMirror(t *testing.T) {
	st := openTemp(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(scopedOf(st).SavePlayer(model.Player{ID: "p1", Name: "p1", AdSlots: 12}))
	must(scopedOf(st).SavePartner(model.Partner{ID: "pp", Name: "PP"}))
	for _, id := range []string{"ru", "kz", "fx", "badge"} {
		must(scopedOf(st).SaveAsset(model.Asset{ID: id, Kind: "video", Name: id, PartnerID: "pp"}))
	}

	cr := &model.Creative{
		DurSec: 15, Fit: "cover",
		Base: []model.CreativeVersion{{AssetID: "ru", Label: "RU"}, {AssetID: "kz", Label: "KZ"}},
		Alpha: []model.AlphaLayer{
			{ID: "L1", Placement: model.AlphaFullscreen, Source: model.AlphaSourceLocal,
				Versions: []model.CreativeVersion{{AssetID: "fx", Label: "RU"}}},
			{ID: "L2", Placement: model.AlphaRegions, Source: model.AlphaSourceLocal,
				Regions: []model.Quad{{
					TL: model.Point{X: 10, Y: 20}, TR: model.Point{X: 100, Y: 15},
					BR: model.Point{X: 110, Y: 200}, BL: model.Point{X: 5, Y: 210}}},
				Versions: []model.CreativeVersion{{AssetID: "badge"}}},
			{ID: "L3", Placement: model.AlphaFullscreen, Source: model.AlphaSourceAPI, APIURL: "https://x/y"},
		},
	}
	must(scopedOf(st).SaveCampaign(model.Campaign{
		ID: "c1", Name: "Multi", PartnerID: "pp", StartDate: "2026-07-01", EndDate: "2026-07-31",
		SlotsPerPlayer: 1, Status: model.CampaignScheduled,
		Creative: cr,
		Targets:  []model.CampaignTarget{{PlayerID: "p1", SlotPos: 1}},
	}))

	got, err := scopedOf(st).GetCampaign("c1")
	if err != nil {
		t.Fatal(err)
	}
	g := got.Creative
	if g == nil {
		t.Fatal("creative nil")
	}
	// Версии базы: порядок + ярлыки.
	if len(g.Base) != 2 || g.Base[0].AssetID != "ru" || g.Base[0].Label != "RU" || g.Base[1].AssetID != "kz" {
		t.Fatalf("base versions lost: %+v", g.Base)
	}
	// Альфа-слои целиком: placement, regions, versions, api-url.
	if len(g.Alpha) != 3 {
		t.Fatalf("want 3 alpha layers, got %d: %+v", len(g.Alpha), g.Alpha)
	}
	if g.Alpha[0].Placement != model.AlphaFullscreen || len(g.Alpha[0].Versions) != 1 || g.Alpha[0].Versions[0].AssetID != "fx" {
		t.Fatalf("alpha[0] wrong: %+v", g.Alpha[0])
	}
	if g.Alpha[1].Placement != model.AlphaRegions || len(g.Alpha[1].Regions) != 1 ||
		g.Alpha[1].Regions[0].BR.X != 110 || g.Alpha[1].Regions[0].BL.Y != 210 {
		t.Fatalf("alpha[1] regions wrong: %+v", g.Alpha[1])
	}
	if g.Alpha[2].Source != model.AlphaSourceAPI || g.Alpha[2].APIURL != "https://x/y" {
		t.Fatalf("alpha[2] api source wrong: %+v", g.Alpha[2])
	}
	// Legacy-зеркало: Base[0] + первый рабочий (local) слой = fullscreen → alpha_fullscreen.
	if g.AssetID != "ru" || g.Kind != model.CreativeAlphaFullscreen || g.OverlayAssetID != "fx" {
		t.Fatalf("legacy mirror wrong: assetID=%q kind=%q overlay=%q", g.AssetID, g.Kind, g.OverlayAssetID)
	}

	// Компилятор (legacy-путь) работает: assetId и overlay из зеркала, dur_sec слота.
	pl, err := scopedOf(st).CompilePlaylist("p1", "2026-07-15")
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.Items) != 1 {
		t.Fatalf("want 1 item, got %d", len(pl.Items))
	}
	if it := pl.Items[0]; it.AssetID != "ru" || it.Overlay != "fx" || it.OverlayTarget != "fullscreen" || it.DurSec != 15 {
		t.Fatalf("compiled item wrong: %+v", it)
	}
}

// TestLegacyCreativeInputSynthesizesV2 — spec_13 §13: креатив, заданный по-старому
// (kind/assetId/overlayAssetId, без base/alpha), при сохранении поднимается в v2:
// alpha_overlay → альфа-слой placement=adzone; legacy-колонки сохраняются для компиляции.
func TestLegacyCreativeInputSynthesizesV2(t *testing.T) {
	st := openTemp(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(scopedOf(st).SavePlayer(model.Player{ID: "p1", Name: "p1", AdSlots: 12}))
	must(scopedOf(st).SavePartner(model.Partner{ID: "pp", Name: "PP"}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "a1", Kind: "video", Name: "a1", PartnerID: "pp"}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "ov", Kind: "alpha_video", Name: "ov", PartnerID: "pp"}))

	must(scopedOf(st).SaveCampaign(model.Campaign{
		ID: "c1", Name: "Legacy", PartnerID: "pp", StartDate: "2026-07-01", EndDate: "2026-07-31",
		SlotsPerPlayer: 1, Status: model.CampaignScheduled,
		Creative: &model.Creative{Kind: model.CreativeAlphaOverlay, AssetID: "a1", OverlayAssetID: "ov", DurSec: 6},
		Targets:  []model.CampaignTarget{{PlayerID: "p1", SlotPos: 1}},
	}))

	got, err := scopedOf(st).GetCampaign("c1")
	if err != nil {
		t.Fatal(err)
	}
	g := got.Creative
	if len(g.Base) != 1 || g.Base[0].AssetID != "a1" {
		t.Fatalf("legacy base not synthesized: %+v", g.Base)
	}
	if len(g.Alpha) != 1 || g.Alpha[0].Placement != model.AlphaAdZone || g.Alpha[0].Versions[0].AssetID != "ov" {
		t.Fatalf("legacy alpha_overlay not synthesized to adzone: %+v", g.Alpha)
	}
	// Legacy-колонки сохранены → компиляция даёт overlay поверх ad-зоны.
	if g.Kind != model.CreativeAlphaOverlay || g.OverlayAssetID != "ov" {
		t.Fatalf("legacy columns not preserved: kind=%q overlay=%q", g.Kind, g.OverlayAssetID)
	}
}
