package mediasync

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ledcast/internal/hubagent"
	"ledcast/internal/model"
	"ledcast/internal/store"
	"ledcast/internal/transfer"
)

// fakeIngest имитирует нормализацию: кладёт staged-файл в mediaDir/lib под новым
// id (⇒ sha готового ассета ≠ манифестный sha — за этим и нужна карта).
type fakeIngest struct{ mediaDir string }

func (f fakeIngest) Process(_ context.Context, srcPath, kind string) (model.Asset, error) {
	b := make([]byte, 4)
	rand.Read(b)
	id := "a_" + hex.EncodeToString(b)
	rel := filepath.Join("lib", id+filepath.Ext(srcPath))
	dst := filepath.Join(f.mediaDir, rel)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return model.Asset{}, err
	}
	in, err := os.Open(srcPath)
	if err != nil {
		return model.Asset{}, err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return model.Asset{}, err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return model.Asset{}, err
	}
	if kind == "" {
		kind = "video"
	}
	return model.Asset{ID: id, Kind: model.AssetKind(kind), Path: rel, CreatedAt: time.Now().UTC()}, nil
}

// mediaFile пишет файл content в srcDir/rel и возвращает его sha256+размер.
func mediaFile(t *testing.T, srcDir, rel string, content []byte) (string, int64) {
	t.Helper()
	p := filepath.Join(srcDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, content, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:]), int64(len(content))
}

type fixture struct {
	st       *store.Store
	syncer   *Syncer
	mediaDir string
	hubURL   string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "src")     // «файл-сервер hub»
	mediaDir := filepath.Join(dir, "media") // библиотека плеера
	os.MkdirAll(srcDir, 0o755)
	os.MkdirAll(mediaDir, 0o755)

	// Range-совместимый файл-сервер hub: /media/<path>.
	fs := http.StripPrefix("/media/", http.FileServer(http.Dir(srcDir)))
	srv := httptest.NewServer(fs)
	t.Cleanup(srv.Close)

	st, err := store.Open(filepath.Join(dir, "player.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	tr := transfer.New(transfer.Config{MediaDir: mediaDir, MaxActive: 8, AllowPrivate: true},
		st, fakeIngest{mediaDir: mediaDir}, log, nil)
	tr.Start(context.Background())

	sy := New(Config{Store: st, Transfers: tr, HubURL: srv.URL, MediaDir: mediaDir, Logger: log})
	return &fixture{st: st, syncer: sy, mediaDir: mediaDir, hubURL: srv.URL + "|" + srcDir}
}

// srcDir возвращает каталог файл-сервера (закодирован в hubURL для теста).
func (f *fixture) srcDir() string {
	i := len(f.hubURL) - 1
	for ; i >= 0 && f.hubURL[i] != '|'; i-- {
	}
	return f.hubURL[i+1:]
}

func planWith(media []hubagent.PlanMedia, day0 []hubagent.PlanItem) hubagent.Plan {
	days := make([]hubagent.PlanDay, 8)
	for i := range days {
		items := []hubagent.PlanItem{}
		if i == 0 {
			items = day0
		}
		days[i] = hubagent.PlanDay{
			Date:     time.Now().AddDate(0, 0, i).Format("2006-01-02"),
			Playlist: hubagent.PlanPlaylist{ID: "hub-ad", Loop: true, Items: items},
		}
	}
	return hubagent.Plan{PlayerID: "p5", Revision: "r", HorizonDays: 8, Days: days, Media: media}
}

func waitReady(t *testing.T, st *store.Store, sha string, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		ts, _ := st.ListTransfers()
		for _, tr := range ts {
			if tr.SHA256 != sha {
				continue
			}
			if tr.Status == model.TransferReady {
				return
			}
			if tr.Status == model.TransferFailed {
				t.Fatalf("transfer failed: %s", tr.Reason)
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("transfer for %s not ready within %v", sha, d)
}

func TestDownloadMapsAndReady(t *testing.T) {
	f := newFixture(t)
	content := []byte("hello-creative-promo-bytes-1234567890")
	sha, size := mediaFile(t, f.srcDir(), "lib/promo.mp4", content)

	media := []hubagent.PlanMedia{{SHA256: sha, Size: size, Kind: "video", Name: "promo.mp4", Path: "lib/promo.mp4"}}
	plan := planWith(media, []hubagent.PlanItem{{AssetSha: sha, DurSec: 10, Fit: "cover"}})

	// 1-й проход — анонс докачки.
	f.syncer.Reconcile(plan)
	waitReady(t, f.st, sha, 5*time.Second)
	// 2-й проход — harvest готовой передачи в карту.
	f.syncer.Reconcile(plan)

	id, ok := f.syncer.ResolveSlot(sha)
	if !ok || id == "" {
		t.Fatalf("ResolveSlot miss for %s", sha)
	}
	if _, err := f.st.GetAsset(id); err != nil {
		t.Fatalf("ingested asset missing: %v", err)
	}
	if r, tot := f.syncer.MediaReady(); r != 1 || tot != 1 {
		t.Fatalf("MediaReady=%d/%d, want 1/1", r, tot)
	}
	today := plan.Days[0].Date
	if !f.syncer.DayReady(today) {
		t.Fatalf("DayReady(%s) false after download", today)
	}
	// Пустой день готов тривиально.
	if !f.syncer.DayReady(plan.Days[1].Date) {
		t.Fatal("empty day should be ready")
	}
	// Ready-передача собрана в карту и запись удалена.
	if ts, _ := f.st.ListTransfers(); len(ts) != 0 {
		t.Fatalf("harvested transfer row not cleaned: %+v", ts)
	}

	// Повторная реконсиляция не докачивает готовое.
	f.syncer.Reconcile(plan)
	if ts, _ := f.st.ListTransfers(); len(ts) != 0 {
		t.Fatalf("re-download of ready media: %+v", ts)
	}
}

func TestDedupInflight(t *testing.T) {
	f := newFixture(t)
	sha := hex.EncodeToString(sha256.New().Sum(make([]byte, 0))) // валидный 64-hex
	// Симулируем уже активную передачу на этот sha.
	if err := f.st.CreateTransfer(model.Transfer{
		ID: "tr_x", Name: "x.mp4", Size: 10, SHA256: sha, ChunkSize: 1 << 20,
		Mode: model.TransferModePull, Status: model.TransferDownloading,
	}); err != nil {
		t.Fatal(err)
	}
	media := []hubagent.PlanMedia{{SHA256: sha, Size: 10, Kind: "video", Name: "x.mp4", Path: "lib/x.mp4"}}
	f.syncer.Reconcile(planWith(media, nil))
	// Новой передачи не появилось — дедуп по sha.
	ts, _ := f.st.ListTransfers()
	if len(ts) != 1 {
		t.Fatalf("inflight dedup broken: %d transfers", len(ts))
	}
}

func TestGCEvictsOutOfWindowKeepsLocal(t *testing.T) {
	f := newFixture(t)
	// hub-ассет с файлом, привязан картой.
	sha, size := mediaFile(t, f.mediaDir, "lib/hub.mp4", []byte("hub-managed-bytes"))
	if err := f.st.CreateAsset(model.Asset{ID: "hubA", Kind: "video", Name: "hub.mp4", Path: "lib/hub.mp4"}); err != nil {
		t.Fatal(err)
	}
	if err := f.st.SaveHubAsset(sha, "hubA", "hub.mp4", size); err != nil {
		t.Fatal(err)
	}
	// Локальный ассет (вне карты) — GC не должен трогать.
	if _, s2 := mediaFile(t, f.mediaDir, "lib/local.mp4", []byte("local-lib-bytes")); s2 == 0 {
		t.Fatal("seed local")
	}
	if err := f.st.CreateAsset(model.Asset{ID: "localA", Kind: "video", Name: "local.mp4", Path: "lib/local.mp4"}); err != nil {
		t.Fatal(err)
	}

	// План без hub-ассета в окне → GC его выселяет.
	f.syncer.Reconcile(planWith(nil, nil))

	if _, ok, _ := f.st.HubAssetID(sha); ok {
		t.Fatal("hub_assets entry must be removed by GC")
	}
	if _, err := f.st.GetAsset("hubA"); err == nil {
		t.Fatal("evicted hub asset must be deleted")
	}
	if _, err := os.Stat(filepath.Join(f.mediaDir, "lib", "hub.mp4")); !os.IsNotExist(err) {
		t.Fatal("evicted hub file must be removed")
	}
	// Локальный ассет и файл целы.
	if _, err := f.st.GetAsset("localA"); err != nil {
		t.Fatal("local asset must survive GC")
	}
	if _, err := os.Stat(filepath.Join(f.mediaDir, "lib", "local.mp4")); err != nil {
		t.Fatal("local file must survive GC")
	}
}

func TestGCKeepsFileIfPlaylistReferenced(t *testing.T) {
	f := newFixture(t)
	sha, size := mediaFile(t, f.mediaDir, "lib/ref.mp4", []byte("referenced-bytes"))
	if err := f.st.CreateAsset(model.Asset{ID: "refA", Kind: "video", Name: "ref.mp4", Path: "lib/ref.mp4"}); err != nil {
		t.Fatal(err)
	}
	if err := f.st.SaveHubAsset(sha, "refA", "ref.mp4", size); err != nil {
		t.Fatal(err)
	}
	// Ассет привязан к сохранённому плейлисту.
	if err := f.st.SavePlaylist(model.Playlist{ID: "hub-ad", Loop: true,
		Items: []model.PlaylistItem{{AssetID: "refA", DurSec: 10}}}); err != nil {
		t.Fatal(err)
	}

	f.syncer.Reconcile(planWith(nil, nil))

	// Запись карты снята, но файл+ассет сохранены (привязан к плейлисту).
	if _, ok, _ := f.st.HubAssetID(sha); ok {
		t.Fatal("map entry must be dropped")
	}
	if _, err := f.st.GetAsset("refA"); err != nil {
		t.Fatal("referenced asset must be kept")
	}
	if _, err := os.Stat(filepath.Join(f.mediaDir, "lib", "ref.mp4")); err != nil {
		t.Fatal("referenced file must be kept")
	}
}

// TestMissingLocalFileReDownloads: файл удалён с диска мимо плеера (ручная чистка/
// сбой ФС), а запись в БД и карта целы. Плеер обязан считать медиа НЕ готовым во
// всех отчётах (иначе рендер ловит 404 навсегда, а hub видит ложное «ready») и
// перекачать файл на следующей реконсиляции. Регресс на «система не докачивает».
func TestMissingLocalFileReDownloads(t *testing.T) {
	f := newFixture(t)
	content := []byte("promo-bytes-that-will-be-deleted-on-disk")
	sha, size := mediaFile(t, f.srcDir(), "lib/promo.mp4", content)

	media := []hubagent.PlanMedia{{SHA256: sha, Size: size, Kind: "video", Name: "promo.mp4", Path: "lib/promo.mp4"}}
	plan := planWith(media, []hubagent.PlanItem{{AssetSha: sha, DurSec: 10, Fit: "cover"}})

	// Докачали и собрали в карту — медиа готово, файл на диске.
	f.syncer.Reconcile(plan)
	waitReady(t, f.st, sha, 5*time.Second)
	f.syncer.Reconcile(plan)

	id, ok := f.syncer.ResolveSlot(sha)
	if !ok {
		t.Fatal("precondition: media must be ready after download")
	}
	a, err := f.st.GetAsset(id)
	if err != nil {
		t.Fatalf("get asset: %v", err)
	}

	// Удаляем файл с диска мимо плеера (запись в БД и карта остаются).
	if err := os.Remove(filepath.Join(f.mediaDir, filepath.FromSlash(a.Path))); err != nil {
		t.Fatalf("remove media file: %v", err)
	}

	// Теперь медиа НЕ готово во всех гейтах готовности.
	if _, stillOK := f.syncer.ResolveSlot(sha); stillOK {
		t.Fatal("ResolveSlot must miss when file is gone from disk")
	}
	if r, tot := f.syncer.MediaReady(); r != 0 || tot != 1 {
		t.Fatalf("MediaReady=%d/%d, want 0/1 after file delete", r, tot)
	}
	if f.syncer.DayReady(plan.Days[0].Date) {
		t.Fatal("DayReady must be false when a slot file is gone")
	}
	ws := f.syncer.WindowStatus() // отчёт в hub (7.7): sha должен уйти в not-ready
	if ws.Ready != 0 || len(ws.NotReady) != 1 || ws.NotReady[0].SHA != sha {
		t.Fatalf("WindowStatus must report the sha not-ready, got %+v", ws)
	}

	// Реконсиляция должна ПЕРЕКАЧАТЬ пропавший файл (hub его ещё раздаёт).
	f.syncer.Reconcile(plan)
	waitReady(t, f.st, sha, 5*time.Second)
	f.syncer.Reconcile(plan)

	id2, ok := f.syncer.ResolveSlot(sha)
	if !ok {
		t.Fatal("media must be ready again after re-download")
	}
	a2, err := f.st.GetAsset(id2)
	if err != nil {
		t.Fatalf("get re-downloaded asset: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.mediaDir, filepath.FromSlash(a2.Path))); err != nil {
		t.Fatalf("re-downloaded file must be back on disk: %v", err)
	}
}
