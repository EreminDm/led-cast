package model

import "testing"

// TestValidateCreative — spec_13 §12: структурная валидация v2-креатива.
func TestValidateCreative(t *testing.T) {
	base := []CreativeVersion{{AssetID: "a"}}
	cases := []struct {
		name   string
		cr     *Creative
		wantOK bool
	}{
		{"nil ok", nil, true},
		{"no base", &Creative{}, false},
		{"empty base assetid", &Creative{Base: []CreativeVersion{{}}}, false},
		{"ok base only", &Creative{Base: base}, true},
		{"regions without shapes", &Creative{Base: base, Alpha: []AlphaLayer{
			{Placement: AlphaRegions, Source: AlphaSourceLocal, Versions: []CreativeVersion{{AssetID: "x"}}}}}, false},
		{"regions with shape ok", &Creative{Base: base, Alpha: []AlphaLayer{
			{Placement: AlphaRegions, Source: AlphaSourceLocal, Regions: []Quad{{}}, Versions: []CreativeVersion{{AssetID: "x"}}}}}, true},
		{"local without versions", &Creative{Base: base, Alpha: []AlphaLayer{
			{Placement: AlphaFullscreen, Source: AlphaSourceLocal}}}, false},
		{"api empty url ok", &Creative{Base: base, Alpha: []AlphaLayer{
			{Placement: AlphaFullscreen, Source: AlphaSourceAPI}}}, true},
		{"adzone ok", &Creative{Base: base, Alpha: []AlphaLayer{
			{Placement: AlphaAdZone, Source: AlphaSourceLocal, Versions: []CreativeVersion{{AssetID: "x"}}}}}, true},
		{"bad placement", &Creative{Base: base, Alpha: []AlphaLayer{
			{Placement: "weird", Source: AlphaSourceLocal, Versions: []CreativeVersion{{AssetID: "x"}}}}}, false},
		{"bad source", &Creative{Base: base, Alpha: []AlphaLayer{
			{Placement: AlphaFullscreen, Source: "weird"}}}, false},
	}
	for _, c := range cases {
		if got := ValidateCreative(c.cr); (got == "") != c.wantOK {
			t.Errorf("%s: ValidateCreative=%q wantOK=%v", c.name, got, c.wantOK)
		}
	}
}

// TestCreativeAssetIDs — spec_13 §12: собираем ассеты базы + local-альфа-версий,
// дедуп, api-слои пропускаем (для партнёр-гейта).
func TestCreativeAssetIDs(t *testing.T) {
	cr := &Creative{
		Base: []CreativeVersion{{AssetID: "ru"}, {AssetID: "kz"}, {AssetID: "ru"}}, // дубль ru
		Alpha: []AlphaLayer{
			{Source: AlphaSourceLocal, Versions: []CreativeVersion{{AssetID: "fx"}, {AssetID: "ru"}}},
			{Source: AlphaSourceAPI, APIURL: "http://x", Versions: []CreativeVersion{{AssetID: "SKIP"}}},
		},
	}
	got := cr.CreativeAssetIDs()
	want := []string{"ru", "kz", "fx"}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

// TestNormalizeCreativeMirrorAndSynth — spec_13 §4/§13: v2→legacy зеркало и
// legacy→v2 синтез, идемпотентно.
func TestNormalizeCreativeMirrorAndSynth(t *testing.T) {
	// v2 → legacy: Base[0] + первый рабочий adzone-слой → alpha_overlay.
	cr := &Creative{
		Base:  []CreativeVersion{{AssetID: "b0"}},
		Alpha: []AlphaLayer{{Placement: AlphaAdZone, Source: AlphaSourceLocal, Versions: []CreativeVersion{{AssetID: "ov"}}}},
	}
	NormalizeCreative(cr)
	if cr.AssetID != "b0" || cr.Kind != CreativeAlphaOverlay || cr.OverlayAssetID != "ov" || cr.Fit != "cover" {
		t.Fatalf("v2->legacy mirror wrong: %+v", cr)
	}

	// legacy → v2: alpha_fullscreen поднимается в fullscreen-слой.
	lg := &Creative{Kind: CreativeAlphaFullscreen, AssetID: "a", OverlayAssetID: "o"}
	NormalizeCreative(lg)
	if len(lg.Base) != 1 || lg.Base[0].AssetID != "a" ||
		len(lg.Alpha) != 1 || lg.Alpha[0].Placement != AlphaFullscreen || lg.Alpha[0].Versions[0].AssetID != "o" {
		t.Fatalf("legacy->v2 synth wrong: base=%+v alpha=%+v", lg.Base, lg.Alpha)
	}
}
