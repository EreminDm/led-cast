package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"ledcast/internal/model"
)

func openTemp(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func mustAsset(t *testing.T, st *Store, id string) {
	t.Helper()
	if err := st.CreateAsset(model.Asset{ID: id, Kind: model.AssetImage, Path: id + ".png"}); err != nil {
		t.Fatalf("create asset %s: %v", id, err)
	}
}

func TestMissingAssets(t *testing.T) {
	st := openTemp(t)
	mustAsset(t, st, "a1")
	mustAsset(t, st, "ov1") // существующий оверлей

	pl := model.Playlist{ID: "p", Loop: true, Items: []model.PlaylistItem{
		{AssetID: "a1", Overlay: "ov1"},        // оба есть
		{AssetID: "a1"},                        // дубль основного — не считается
		{AssetID: "missing-main"},              // нет
		{AssetID: "a1", Overlay: "missing-ov"}, // нет оверлея
	}}

	got, err := st.MissingAssets(pl)
	if err != nil {
		t.Fatalf("MissingAssets: %v", err)
	}
	// отсортировано, без дублей: missing-main, missing-ov
	want := []string{"missing-main", "missing-ov"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("missing = %v, want %v", got, want)
	}
}

func TestMissingAssetsEmptyWhenAllPresent(t *testing.T) {
	st := openTemp(t)
	mustAsset(t, st, "a1")
	pl := model.Playlist{ID: "p", Items: []model.PlaylistItem{{AssetID: "a1"}}}
	got, err := st.MissingAssets(pl)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("expected no missing, got %v", got)
	}
}

// TestPlaylistV2RoundTrip — креатив v2 (spec_13 §9): версии базы + альфа-слои
// (fullscreen + regions с геометрией) переживают SavePlaylist→GetPlaylist через
// JSON-колонки, а MissingAssets видит все версии.
func TestPlaylistV2RoundTrip(t *testing.T) {
	st := openTemp(t)
	for _, id := range []string{"ru", "kz", "fx", "badge"} {
		mustAsset(t, st, id)
	}
	quad := model.Quad{TL: model.Point{X: 80, Y: 120}, TR: model.Point{X: 520, Y: 90}, BR: model.Point{X: 540, Y: 760}, BL: model.Point{X: 60, Y: 800}}
	in := model.Playlist{ID: "hub-ad", Loop: true, Items: []model.PlaylistItem{{
		AssetID: "ru", DurSec: 8, Fit: "cover", CreativeID: "cr1", PartnerID: "kro", ContractSlotID: "K-9",
		BaseVersions: []model.PlaylistBaseVersion{
			{AssetID: "ru", Widget: &model.PlaylistWidget{Type: model.WidgetTimeOfDay, TimeOfDay: &model.PlaylistTimeOfDayWidget{
				Slots: []model.PlaylistTimeSlot{{FromMin: 360, ToMin: 720, AssetID: "kz", Label: "Утро"}},
			}}},
			{AssetID: "kz"},
		},
		Alpha: []model.PlaylistAlpha{
			{Placement: "fullscreen", Versions: []string{"fx"}},
			{Placement: "regions", Regions: []model.Quad{quad}, Versions: []string{"badge"}},
		},
	}}}
	if err := st.SavePlaylist(in); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := st.GetPlaylist("hub-ad")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if len(got.Items) != 1 {
		t.Fatalf("items: %d", len(got.Items))
	}
	it := got.Items[0]
	if len(it.BaseVersions) != 2 || it.BaseVersions[0].AssetID != "ru" || it.BaseVersions[1].AssetID != "kz" {
		t.Fatalf("baseVersions round-trip: %v", it.BaseVersions)
	}
	w := it.BaseVersions[0].Widget
	if w == nil || w.Type != model.WidgetTimeOfDay || w.TimeOfDay == nil || len(w.TimeOfDay.Slots) != 1 ||
		w.TimeOfDay.Slots[0].FromMin != 360 || w.TimeOfDay.Slots[0].AssetID != "kz" || w.TimeOfDay.Slots[0].Label != "Утро" {
		t.Fatalf("widget round-trip: %+v", w)
	}
	if len(it.Alpha) != 2 || it.Alpha[0].Placement != "fullscreen" || it.Alpha[0].Versions[0] != "fx" {
		t.Fatalf("alpha0 round-trip: %+v", it.Alpha)
	}
	if it.Alpha[1].Placement != "regions" || len(it.Alpha[1].Regions) != 1 || it.Alpha[1].Regions[0] != quad ||
		it.Alpha[1].Versions[0] != "badge" {
		t.Fatalf("alpha1 regions round-trip: %+v", it.Alpha[1])
	}

	// MissingAssets видит версии: удалим одну и ждём её в списке недостающих.
	if err := st.DeleteAsset("kz"); err != nil {
		t.Fatalf("delete asset: %v", err)
	}
	missing, err := st.MissingAssets(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 1 || missing[0] != "kz" {
		t.Fatalf("MissingAssets over versions: %v", missing)
	}
}

func TestDeletePlaylistCascades(t *testing.T) {
	st := openTemp(t)
	mustAsset(t, st, "a1")
	if err := st.SavePlaylist(model.Playlist{ID: "p", Loop: true,
		Items: []model.PlaylistItem{{AssetID: "a1", DurSec: 5, Fit: "cover"}}}); err != nil {
		t.Fatalf("save: %v", err)
	}

	if err := st.DeletePlaylist("p"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := st.GetPlaylist("p"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected ErrNoRows after delete, got %v", err)
	}
	// элементы тоже должны уйти каскадом
	var n int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM playlist_items WHERE playlist_id = 'p'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("expected 0 orphan items, got %d", n)
	}
}

func TestDeletePlaylistMissing(t *testing.T) {
	st := openTemp(t)
	if err := st.DeletePlaylist("nope"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected ErrNoRows, got %v", err)
	}
}
