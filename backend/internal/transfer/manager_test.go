package transfer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"ledcast/internal/model"
	"ledcast/internal/store"
)

// fakeIngestor имитирует §7-хвост без ffmpeg: считает, что staged-файл валиден.
type fakeIngestor struct {
	n    int64
	fail bool
}

func (f *fakeIngestor) Process(_ context.Context, srcPath, kind string) (model.Asset, error) {
	if f.fail {
		return model.Asset{}, fmt.Errorf("forced ingest failure")
	}
	id := fmt.Sprintf("as_fake_%d", atomic.AddInt64(&f.n, 1))
	return model.Asset{ID: id, Kind: model.AssetImage, Path: "lib/" + id + filepath.Ext(srcPath)}, nil
}

func newMgr(t *testing.T, ing Ingestor) (*Manager, *store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("store open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	media := filepath.Join(dir, "media")
	os.MkdirAll(media, 0o755)
	m := New(Config{MediaDir: media, AllowPrivate: true, Concurrency: 3}, st, ing,
		slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	m.Start(context.Background())
	return m, st, media
}

// makeContent — детерминированные данные размером n.
func makeContent(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*31 + 7)
	}
	return b
}

func sha(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func waitStatus(t *testing.T, st *store.Store, id, want string) model.Transfer {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tr, err := st.GetTransfer(id)
		if err == nil && tr.Status == want {
			return tr
		}
		if err == nil && (tr.Status == model.TransferFailed && want != model.TransferFailed) {
			t.Fatalf("transfer failed early: reason=%s (wanted %s)", tr.Reason, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
	tr, _ := st.GetTransfer(id)
	t.Fatalf("timeout waiting for status %q; last=%q reason=%q", want, tr.Status, tr.Reason)
	return model.Transfer{}
}

func TestPushTransfer(t *testing.T) {
	ing := &fakeIngestor{}
	m, st, _ := newMgr(t, ing)

	content := makeContent(int(2.5 * miB))
	chunk := int64(miB)
	tr, f := m.Announce(AnnounceInput{Name: "x.png", Size: int64(len(content)), SHA256: sha(content), ChunkSize: chunk})
	if f != nil {
		t.Fatalf("announce: %v", f)
	}
	if tr.Mode != model.TransferModePush {
		t.Fatalf("expected push mode, got %s", tr.Mode)
	}
	total := chunksTotal(tr.Size, tr.ChunkSize)
	if total != 3 {
		t.Fatalf("expected 3 chunks, got %d", total)
	}
	for idx := 0; idx < total; idx++ {
		off := int64(idx) * chunk
		end := off + chunk
		if end > int64(len(content)) {
			end = int64(len(content))
		}
		if _, f := m.ReceiveChunk(tr.ID, idx, "", bytes.NewReader(content[off:end])); f != nil {
			t.Fatalf("chunk %d: %v", idx, f)
		}
	}
	ready := waitStatus(t, st, tr.ID, model.TransferReady)
	if ready.AssetID == "" {
		t.Fatalf("ready transfer has no assetId")
	}
	if _, err := st.GetAsset(ready.AssetID); err != nil {
		t.Fatalf("asset not registered: %v", err)
	}
}

func TestPushBadHash(t *testing.T) {
	m, st, _ := newMgr(t, &fakeIngestor{})
	content := makeContent(int(1.5 * miB))
	wrong := sha(makeContent(10)) // заведомо не тот хеш
	tr, f := m.Announce(AnnounceInput{Name: "x.bin", Size: int64(len(content)), SHA256: wrong, ChunkSize: miB})
	if f != nil {
		t.Fatalf("announce: %v", f)
	}
	total := chunksTotal(tr.Size, tr.ChunkSize)
	for idx := 0; idx < total; idx++ {
		off := int64(idx) * miB
		end := off + miB
		if end > int64(len(content)) {
			end = int64(len(content))
		}
		m.ReceiveChunk(tr.ID, idx, "", bytes.NewReader(content[off:end]))
	}
	failed := waitStatus(t, st, tr.ID, model.TransferFailed)
	if failed.Reason != "hash_mismatch" {
		t.Fatalf("expected hash_mismatch, got %q", failed.Reason)
	}
	// staging должен быть вычищен
	if _, err := os.Stat(m.partPath(tr.ID)); !os.IsNotExist(err) {
		t.Fatalf("staging not cleaned after failure")
	}
}

func TestPullTransfer(t *testing.T) {
	ing := &fakeIngestor{}
	m, st, _ := newMgr(t, ing)

	content := makeContent(int(3 * miB))
	srcDir := t.TempDir()
	os.WriteFile(filepath.Join(srcDir, "file.png"), content, 0o644)
	srv := httptest.NewServer(http.FileServer(http.Dir(srcDir))) // FileServer поддерживает Range
	defer srv.Close()

	tr, f := m.Announce(AnnounceInput{
		Name: "file.png", Size: int64(len(content)), SHA256: sha(content),
		ChunkSize: miB, SourceURL: srv.URL + "/file.png",
	})
	if f != nil {
		t.Fatalf("announce: %v", f)
	}
	if tr.Mode != model.TransferModePull {
		t.Fatalf("expected pull mode, got %s", tr.Mode)
	}
	ready := waitStatus(t, st, tr.ID, model.TransferReady)
	if ready.AssetID == "" {
		t.Fatalf("pull ready but no asset")
	}
	if ready.Received != ready.Size {
		t.Fatalf("received %d != size %d", ready.Received, ready.Size)
	}
}

// TestPullResume: одна часть уже скачана; новый менеджер при Start докачивает
// только недостающие чанки (spec_3 §6.3, критерий приёмки #3).
func TestPullResume(t *testing.T) {
	ing := &fakeIngestor{}
	m, st, media := newMgr(t, ing)

	content := makeContent(int(3 * miB))
	chunk := int64(miB)

	// Источник с подсчётом запрошенных диапазонов.
	srcDir := t.TempDir()
	os.WriteFile(filepath.Join(srcDir, "f.png"), content, 0o644)
	var mu struct {
		ranges []string
	}
	var lock = make(chan struct{}, 1)
	lock <- struct{}{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-lock
		mu.ranges = append(mu.ranges, r.Header.Get("Range"))
		lock <- struct{}{}
		http.ServeFile(w, r, filepath.Join(srcDir, "f.png"))
	}))
	defer srv.Close()

	// Пред-состояние: запись в БД (downloading), чанк 0 уже на диске и отмечен.
	id := "tr_resume"
	if err := st.CreateTransfer(model.Transfer{
		ID: id, Name: "f.png", Size: int64(len(content)), SHA256: sha(content),
		ChunkSize: chunk, Mode: model.TransferModePull, SourceURL: srv.URL + "/f.png",
		Status: model.TransferDownloading,
	}); err != nil {
		t.Fatal(err)
	}
	part := m.partPath(id)
	f, _ := os.Create(part)
	f.Truncate(int64(len(content)))
	f.WriteAt(content[:chunk], 0)
	f.Close()
	if _, err := st.MarkChunkReceived(id, 0, chunk); err != nil {
		t.Fatal(err)
	}

	// Новый менеджер (имитация рестарта) с тем же store/media → возобновляет.
	m2 := New(Config{MediaDir: media, AllowPrivate: true, Concurrency: 2}, st, ing,
		slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	m2.Start(context.Background())

	ready := waitStatus(t, st, id, model.TransferReady)
	if ready.AssetID == "" {
		t.Fatalf("resume: no asset")
	}
	// Чанк 0 (Range bytes=0-1048575) НЕ должен запрашиваться повторно.
	<-lock
	got := append([]string(nil), mu.ranges...)
	lock <- struct{}{}
	for _, rng := range got {
		if rng == "bytes=0-1048575" {
			t.Fatalf("resume refetched already-present chunk 0: %v", got)
		}
	}
	if len(got) != 2 { // только чанки 1 и 2
		t.Fatalf("expected 2 ranges fetched on resume, got %d: %v", len(got), got)
	}
}

func TestAnnounceValidation(t *testing.T) {
	m, _, _ := newMgr(t, &fakeIngestor{})
	cases := []AnnounceInput{
		{Name: "", Size: 10, SHA256: sha(makeContent(10))}, // нет имени
		{Name: "a", Size: 0, SHA256: sha(makeContent(10))}, // size 0
		{Name: "a", Size: 10, SHA256: "nothex"},            // плохой sha
	}
	for i, c := range cases {
		if _, f := m.Announce(c); f == nil {
			t.Fatalf("case %d: expected fault, got nil", i)
		}
	}
}
