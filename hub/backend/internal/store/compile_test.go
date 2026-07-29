package store

import (
	"testing"

	"ledcasthub/internal/model"
)

func TestCompilePlaylistOrderOverlayAndDate(t *testing.T) {
	st := openTemp(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(scopedOf(st).SavePlayer(model.Player{ID: "p5", Name: "p5", AdSlots: 14}))
	must(scopedOf(st).SavePartner(model.Partner{ID: "pepsi", Name: "Pepsi"}))
	must(scopedOf(st).SavePartner(model.Partner{ID: "fanta", Name: "Fanta"}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "a1", Kind: "video", Name: "a1"}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "a2", Kind: "video", Name: "a2"}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "ov", Kind: "alpha_video", Name: "ov"}))

	// Pepsi standard @#1 (весь июль).
	must(scopedOf(st).SaveCampaign(model.Campaign{
		ID: "c1", Name: "Pepsi", PartnerID: "pepsi", ContractSlotID: "K-1",
		StartDate: "2026-07-01", EndDate: "2026-07-31", SlotsPerPlayer: 1, Status: model.CampaignScheduled,
		Creative: &model.Creative{Kind: model.CreativeStandard, AssetID: "a1", DurSec: 8, Fit: "cover"},
		Targets:  []model.CampaignTarget{{PlayerID: "p5", SlotPos: 1}},
	}))
	// Fanta alpha_overlay @#2 (10–20 июля).
	must(scopedOf(st).SaveCampaign(model.Campaign{
		ID: "c2", Name: "Fanta", PartnerID: "fanta", ContractSlotID: "K-2",
		StartDate: "2026-07-10", EndDate: "2026-07-20", SlotsPerPlayer: 1, Status: model.CampaignScheduled,
		Creative: &model.Creative{Kind: model.CreativeAlphaOverlay, AssetID: "a2", OverlayAssetID: "ov", DurSec: 6},
		Targets:  []model.CampaignTarget{{PlayerID: "p5", SlotPos: 2}},
	}))

	// 15 июля — обе активны, порядок по позиции.
	pl, err := scopedOf(st).CompilePlaylist("p5", "2026-07-15")
	if err != nil {
		t.Fatal(err)
	}
	if pl.ID != model.CompiledPlaylistID || !pl.Loop || len(pl.Items) != 2 {
		t.Fatalf("unexpected playlist: %+v", pl)
	}
	i0, i1 := pl.Items[0], pl.Items[1]
	if i0.SlotPos != 1 || i0.PartnerID != "pepsi" || i0.Overlay != "" || i0.OverlayTarget != "" {
		t.Fatalf("item#1 (pepsi standard) wrong: %+v", i0)
	}
	if i1.SlotPos != 2 || i1.PartnerID != "fanta" || i1.Overlay != "ov" || i1.OverlayTarget != "ad_overlay" {
		t.Fatalf("item#2 (fanta alpha_overlay) wrong: %+v", i1)
	}
	if i0.ContractSlotID != "K-1" || i1.ContractSlotID != "K-2" {
		t.Fatalf("attribution contract slot mismatch: %q %q", i0.ContractSlotID, i1.ContractSlotID)
	}
	// v2-раскладка (spec_13 §8): legacy standard → одна базовая версия, без альфы;
	// alpha_overlay → база + один local-слой placement=adzone (наследие overlay).
	if len(i0.BaseVersions) != 1 || i0.BaseVersions[0].AssetID != "a1" || len(i0.Alpha) != 0 {
		t.Fatalf("item#1 v2 (pepsi standard): base=%v alpha=%+v", i0.BaseVersions, i0.Alpha)
	}
	if len(i1.BaseVersions) != 1 || i1.BaseVersions[0].AssetID != "a2" {
		t.Fatalf("item#2 v2 base wrong: %v", i1.BaseVersions)
	}
	if len(i1.Alpha) != 1 || i1.Alpha[0].Placement != "adzone" ||
		len(i1.Alpha[0].Versions) != 1 || i1.Alpha[0].Versions[0] != "ov" {
		t.Fatalf("item#2 v2 alpha wrong: %+v", i1.Alpha)
	}

	// 5 июля — только Pepsi (Fanta ещё не началась).
	early, _ := scopedOf(st).CompilePlaylist("p5", "2026-07-05")
	if len(early.Items) != 1 || early.Items[0].PartnerID != "pepsi" {
		t.Fatalf("2026-07-05 should have only Pepsi, got %+v", early.Items)
	}
	// 1 августа — вне сроков обеих → пусто.
	empty, _ := scopedOf(st).CompilePlaylist("p5", "2026-08-01")
	if len(empty.Items) != 0 {
		t.Fatalf("2026-08-01 should be empty, got %d", len(empty.Items))
	}
}
