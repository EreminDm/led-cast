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
