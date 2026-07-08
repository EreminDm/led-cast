// Package transfer — торрент-подобная удалённая загрузка медиа (spec_3).
// Отвечает за доставку байт до staging и их целостность; нормализацию и
// регистрацию ассета делает ingest-пайплайн (§7).
package transfer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ledcast/internal/model"
	"ledcast/internal/store"
)

// Ingestor — хвост пайплайна (§7): из staged-файла делает нормализованный Asset.
// Реализуется *ingest.Ingestor; интерфейс — чтобы менеджер был тестируем без ffmpeg.
type Ingestor interface {
	Process(ctx context.Context, srcPath, declaredKind string) (model.Asset, error)
}

const (
	miB             = 1 << 20
	minChunkSize    = 1 * miB
	maxChunkSize    = 64 * miB
	defaultChunk    = 8 * miB
	pullRetries     = 4
	pullHTTPTimeout = 60 * time.Second
)

// Config — параметры менеджера передач.
type Config struct {
	MediaDir     string
	MaxBytes     int64 // лимит размера одной передачи
	MaxActive    int   // лимит одновременных передач
	Concurrency  int   // параллельных чанков в pull
	AllowPrivate bool  // разрешить pull с приватных/loopback адресов (доверенная сеть)
}

// AnnounceInput — нормализованный вход анонса (из API-слоя).
type AnnounceInput struct {
	Name      string
	Size      int64
	SHA256    string
	ChunkSize int64
	Kind      string
	SourceURL string
	Headers   map[string]string
	Chunks    map[int]string // idx → sha256 (манифест, опц.)
}

// Fault — ошибка с HTTP-статусом и машинным кодом для API-слоя.
type Fault struct {
	Status int
	Code   string
	Msg    string
	Extra  map[string]any
}

func (f *Fault) Error() string { return f.Code + ": " + f.Msg }

func fault(status int, code, msg string) *Fault { return &Fault{Status: status, Code: code, Msg: msg} }

// Manager оркестрирует жизненный цикл передач.
type Manager struct {
	cfg  Config
	st   *store.Store
	ing  Ingestor
	log  *slog.Logger
	hc   *http.Client
	root context.Context

	mu        sync.Mutex
	cancels   map[string]context.CancelFunc // активные передачи → отмена
	headers   map[string]map[string]string  // pull-заголовки (только в памяти)
	verifying map[string]bool               // защита от двойного запуска верификации
	onAsset   func(model.Asset)
}

// New создаёт менеджер с дефолтами.
func New(cfg Config, st *store.Store, ing Ingestor, log *slog.Logger, onAsset func(model.Asset)) *Manager {
	if cfg.MaxBytes <= 0 {
		cfg.MaxBytes = 2 << 30
	}
	if cfg.MaxActive <= 0 {
		cfg.MaxActive = 3
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 4
	}
	return &Manager{
		cfg:       cfg,
		st:        st,
		ing:       ing,
		log:       log,
		hc:        &http.Client{Timeout: pullHTTPTimeout},
		cancels:   map[string]context.CancelFunc{},
		headers:   map[string]map[string]string{},
		verifying: map[string]bool{},
		onAsset:   onAsset,
	}
}

// Start привязывает базовый контекст и возобновляет незавершённые pull-передачи.
func (m *Manager) Start(ctx context.Context) {
	m.root = ctx
	if err := os.MkdirAll(m.stagingDir(), 0o755); err != nil {
		m.log.Warn("transfers staging mkdir failed", "err", err)
	}
	resumable, err := m.st.ResumableTransfers()
	if err != nil {
		m.log.Warn("resume transfers failed", "err", err)
		return
	}
	for _, t := range resumable {
		if t.Mode == model.TransferModePull {
			m.log.Info("resuming pull transfer", "id", t.ID, "received", t.Received, "size", t.Size)
			m.launchPull(t)
		}
		// push — ждём, пока удалённая сторона до-зальёт чанки (заголовки/манифест в БД).
	}
}

func (m *Manager) stagingDir() string        { return filepath.Join(m.cfg.MediaDir, ".transfers") }
func (m *Manager) partPath(id string) string { return filepath.Join(m.stagingDir(), id+".part") }

func chunksTotal(size, chunk int64) int {
	if chunk <= 0 {
		return 0
	}
	return int((size + chunk - 1) / chunk)
}

// Announce валидирует и создаёт передачу; для pull сразу запускает воркер.
func (m *Manager) Announce(in AnnounceInput) (model.Transfer, *Fault) {
	if strings.TrimSpace(in.Name) == "" {
		return model.Transfer{}, fault(http.StatusBadRequest, "BAD_REQUEST", "name required")
	}
	if in.Size <= 0 {
		return model.Transfer{}, fault(http.StatusBadRequest, "BAD_REQUEST", "size must be > 0")
	}
	if !validSHA256(in.SHA256) {
		return model.Transfer{}, fault(http.StatusBadRequest, "BAD_REQUEST", "sha256 must be 64 hex chars")
	}
	if in.Size > m.cfg.MaxBytes {
		return model.Transfer{}, fault(http.StatusRequestEntityTooLarge, "TOO_LARGE",
			fmt.Sprintf("size %d exceeds limit %d", in.Size, m.cfg.MaxBytes))
	}
	chunk := clampChunk(in.ChunkSize)

	mode := model.TransferModePush
	if in.SourceURL != "" {
		mode = model.TransferModePull
		if f := m.checkSource(in.SourceURL); f != nil {
			return model.Transfer{}, f
		}
	}

	// Лимиты: число активных + свободное место.
	if n, err := m.st.CountActiveTransfers(); err == nil && n >= m.cfg.MaxActive {
		return model.Transfer{}, fault(http.StatusTooManyRequests, "TOO_MANY_TRANSFERS",
			fmt.Sprintf("active transfers limit reached (%d)", m.cfg.MaxActive))
	}
	if f := m.checkDisk(in.Size); f != nil {
		return model.Transfer{}, f
	}

	id := newTransferID()
	// staging sparse-файл нужного размера.
	if err := os.MkdirAll(m.stagingDir(), 0o755); err != nil {
		return model.Transfer{}, fault(http.StatusInternalServerError, "STAGING_ERROR", err.Error())
	}
	f, err := os.Create(m.partPath(id))
	if err != nil {
		return model.Transfer{}, fault(http.StatusInternalServerError, "STAGING_ERROR", err.Error())
	}
	if err := f.Truncate(in.Size); err != nil {
		f.Close()
		os.Remove(m.partPath(id))
		return model.Transfer{}, fault(http.StatusInternalServerError, "STAGING_ERROR", err.Error())
	}
	f.Close()

	t := model.Transfer{
		ID: id, Name: in.Name, Size: in.Size, SHA256: strings.ToLower(in.SHA256),
		ChunkSize: chunk, Mode: mode, SourceURL: in.SourceURL, Kind: in.Kind,
		Status: model.TransferAnnounced,
	}
	if err := m.st.CreateTransfer(t); err != nil {
		os.Remove(m.partPath(id))
		return model.Transfer{}, fault(http.StatusInternalServerError, "STORE_ERROR", err.Error())
	}
	if len(in.Chunks) > 0 {
		_ = m.st.PresetChunkHashes(id, in.Chunks)
	}

	if mode == model.TransferModePull {
		m.mu.Lock()
		if in.Headers != nil {
			m.headers[id] = in.Headers
		}
		m.mu.Unlock()
		m.launchPull(t)
	}
	stored, _ := m.st.GetTransfer(id)
	return stored, nil
}

// ReceiveChunk принимает push-чанк: пишет в staging по смещению, отмечает приём,
// при опциональном хеше — сверяет. Возвращает обновлённую передачу.
func (m *Manager) ReceiveChunk(id string, idx int, chunkSHA string, body io.Reader) (model.Transfer, *Fault) {
	t, err := m.st.GetTransfer(id)
	if err != nil {
		return model.Transfer{}, fault(http.StatusNotFound, "NOT_FOUND", "transfer not found")
	}
	if t.Mode != model.TransferModePush {
		return model.Transfer{}, fault(http.StatusConflict, "WRONG_MODE", "transfer is pull-mode")
	}
	switch t.Status {
	case model.TransferAnnounced, model.TransferDownloading:
	default:
		return model.Transfer{}, fault(http.StatusConflict, "WRONG_STATE", "transfer not accepting chunks: "+t.Status)
	}
	total := chunksTotal(t.Size, t.ChunkSize)
	if idx < 0 || idx >= total {
		return model.Transfer{}, fault(http.StatusBadRequest, "BAD_CHUNK", fmt.Sprintf("idx out of range [0,%d)", total))
	}
	offset := int64(idx) * t.ChunkSize
	want := t.ChunkSize
	if rem := t.Size - offset; rem < want {
		want = rem
	}

	buf, err := io.ReadAll(io.LimitReader(body, want+1))
	if err != nil {
		return model.Transfer{}, fault(http.StatusBadRequest, "READ_ERROR", err.Error())
	}
	if int64(len(buf)) != want {
		return model.Transfer{}, fault(http.StatusBadRequest, "BAD_CHUNK",
			fmt.Sprintf("chunk %d size %d, expected %d", idx, len(buf), want))
	}

	// Сверка хеша чанка: из заголовка или из манифеста.
	expSHA := chunkSHA
	if expSHA == "" {
		if _, hashes, e := m.st.ChunkState(id); e == nil {
			expSHA = hashes[idx]
		}
	}
	if expSHA != "" {
		sum := sha256.Sum256(buf)
		if !strings.EqualFold(hex.EncodeToString(sum[:]), expSHA) {
			return model.Transfer{}, fault(http.StatusUnprocessableEntity, "CHUNK_HASH_MISMATCH",
				fmt.Sprintf("chunk %d hash mismatch", idx))
		}
	}

	if err := writeAt(m.partPath(id), offset, buf); err != nil {
		return model.Transfer{}, fault(http.StatusInternalServerError, "STAGING_ERROR", err.Error())
	}
	if _, err := m.st.MarkChunkReceived(id, idx, want); err != nil {
		return model.Transfer{}, fault(http.StatusInternalServerError, "STORE_ERROR", err.Error())
	}
	if t.Status == model.TransferAnnounced {
		_ = m.st.SetTransferStatus(id, model.TransferDownloading, "")
	}

	// Все чанки на месте → запустить верификацию.
	done, _, _ := m.st.ChunkState(id)
	if len(done) >= total {
		m.maybeVerify(id)
	}
	out, _ := m.st.GetTransfer(id)
	return out, nil
}

// Cancel останавливает передачу и чистит staging (удаляет запись).
func (m *Manager) Cancel(id string) *Fault {
	if _, err := m.st.GetTransfer(id); err != nil {
		return fault(http.StatusNotFound, "NOT_FOUND", "transfer not found")
	}
	m.mu.Lock()
	if cancel, ok := m.cancels[id]; ok {
		cancel()
		delete(m.cancels, id)
	}
	delete(m.headers, id)
	m.mu.Unlock()

	os.Remove(m.partPath(id))
	if err := m.st.DeleteTransfer(id); err != nil {
		return fault(http.StatusInternalServerError, "STORE_ERROR", err.Error())
	}
	return nil
}

// --- pull ---

func (m *Manager) launchPull(t model.Transfer) {
	base := m.root
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	m.mu.Lock()
	m.cancels[t.ID] = cancel
	m.mu.Unlock()
	go m.runPull(ctx, t)
}

func (m *Manager) runPull(ctx context.Context, t model.Transfer) {
	defer func() {
		m.mu.Lock()
		delete(m.cancels, t.ID)
		m.mu.Unlock()
	}()

	_ = m.st.SetTransferStatus(t.ID, model.TransferDownloading, "")
	total := chunksTotal(t.Size, t.ChunkSize)
	done, manifest, err := m.st.ChunkState(t.ID)
	if err != nil {
		m.failTransfer(t.ID, "source_error")
		return
	}

	m.mu.Lock()
	hdrs := m.headers[t.ID]
	m.mu.Unlock()

	sem := make(chan struct{}, m.cfg.Concurrency)
	var wg sync.WaitGroup
	var failed bool
	var fmu sync.Mutex

	for idx := 0; idx < total; idx++ {
		if done[idx] {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case sem <- struct{}{}:
		}
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			defer func() { <-sem }()
			if err := m.fetchChunk(ctx, t, idx, hdrs, manifest[idx]); err != nil {
				fmu.Lock()
				failed = true
				fmu.Unlock()
				if ctx.Err() == nil {
					m.log.Warn("pull chunk failed", "id", t.ID, "idx", idx, "err", err)
				}
				return
			}
		}(idx)
	}
	wg.Wait()

	if ctx.Err() != nil {
		return // отменено
	}
	if failed {
		m.failTransfer(t.ID, "source_error")
		return
	}
	m.maybeVerify(t.ID)
}

func (m *Manager) fetchChunk(ctx context.Context, t model.Transfer, idx int, hdrs map[string]string, manifestSHA string) error {
	offset := int64(idx) * t.ChunkSize
	want := t.ChunkSize
	if rem := t.Size - offset; rem < want {
		want = rem
	}
	var lastErr error
	for attempt := 0; attempt < pullRetries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(200*(1<<attempt)) * time.Millisecond):
			}
		}
		buf, err := m.rangeGet(ctx, t.SourceURL, hdrs, offset, want, total(t))
		if err != nil {
			lastErr = err
			continue
		}
		if manifestSHA != "" {
			sum := sha256.Sum256(buf)
			if !strings.EqualFold(hex.EncodeToString(sum[:]), manifestSHA) {
				lastErr = fmt.Errorf("chunk %d manifest hash mismatch", idx)
				continue
			}
		}
		if err := writeAt(m.partPath(t.ID), offset, buf); err != nil {
			return err
		}
		_, err = m.st.MarkChunkReceived(t.ID, idx, want)
		return err
	}
	return lastErr
}

func total(t model.Transfer) int { return chunksTotal(t.Size, t.ChunkSize) }

func (m *Manager) rangeGet(ctx context.Context, srcURL string, hdrs map[string]string, offset, length int64, totalChunks int) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srcURL, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range hdrs {
		req.Header.Set(k, v)
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, offset+length-1))
	resp, err := m.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusPartialContent:
		// ok
	case http.StatusOK:
		if totalChunks > 1 {
			return nil, fmt.Errorf("source ignored Range (200) but file is multi-chunk")
		}
	default:
		return nil, fmt.Errorf("source returned %d", resp.StatusCode)
	}
	buf, err := io.ReadAll(io.LimitReader(resp.Body, length+1))
	if err != nil {
		return nil, err
	}
	if int64(len(buf)) != length {
		return nil, fmt.Errorf("got %d bytes, expected %d", len(buf), length)
	}
	return buf, nil
}

// --- verify + ingest (общий хвост) ---

func (m *Manager) maybeVerify(id string) {
	m.mu.Lock()
	if m.verifying[id] {
		m.mu.Unlock()
		return
	}
	m.verifying[id] = true
	m.mu.Unlock()
	go m.verifyAndIngest(id)
}

func (m *Manager) verifyAndIngest(id string) {
	defer func() {
		m.mu.Lock()
		delete(m.verifying, id)
		m.mu.Unlock()
	}()

	t, err := m.st.GetTransfer(id)
	if err != nil {
		return
	}
	_ = m.st.SetTransferStatus(id, model.TransferVerifying, "")

	sum, err := fileSHA256(m.partPath(id))
	if err != nil {
		m.failTransfer(id, "source_error")
		return
	}
	if !strings.EqualFold(sum, t.SHA256) {
		m.log.Warn("transfer hash mismatch", "id", id, "want", t.SHA256, "got", sum)
		m.failTransfer(id, "hash_mismatch")
		return
	}

	_ = m.st.SetTransferStatus(id, model.TransferIngesting, "")
	// Переименовать .part в staging-файл с верным расширением для ingest.
	staged := filepath.Join(m.stagingDir(), id+ext(t.Name))
	if err := os.Rename(m.partPath(id), staged); err != nil {
		m.failTransfer(id, "ingest_error")
		return
	}
	defer os.Remove(staged)

	ctx := m.root
	if ctx == nil {
		ctx = context.Background()
	}
	asset, err := m.ing.Process(ctx, staged, t.Kind)
	if err != nil {
		m.log.Warn("transfer ingest failed", "id", id, "err", err)
		m.failTransfer(id, "ingest_error")
		return
	}
	asset.Name = t.Name // оригинальное имя файла для отчётности (spec_5 §5.4)
	if err := m.st.CreateAsset(asset); err != nil {
		m.failTransfer(id, "ingest_error")
		return
	}
	_ = m.st.SetTransferReady(id, asset.ID)
	m.log.Info("transfer ready", "id", id, "assetId", asset.ID, "name", t.Name)
	if m.onAsset != nil {
		m.onAsset(asset)
	}
}

func (m *Manager) failTransfer(id, reason string) {
	_ = m.st.SetTransferStatus(id, model.TransferFailed, reason)
	os.Remove(m.partPath(id))
}

// --- helpers ---

// checkSource — SSRF-защита: блокируем приватные/loopback адреса, если не разрешено.
func (m *Manager) checkSource(raw string) *Fault {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return fault(http.StatusBadRequest, "BAD_SOURCE", "source.url must be http(s)")
	}
	if m.cfg.AllowPrivate {
		return nil
	}
	host := u.Hostname()
	ips, err := net.LookupIP(host)
	if err != nil {
		return fault(http.StatusBadRequest, "BAD_SOURCE", "cannot resolve source host")
	}
	for _, ip := range ips {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
			return fault(http.StatusBadRequest, "BAD_SOURCE",
				"source host is private/loopback (enable --transfer-allow-private for trusted LAN)")
		}
	}
	return nil
}

func (m *Manager) checkDisk(size int64) *Fault {
	free, err := freeBytes(m.cfg.MediaDir)
	if err != nil || free < 0 {
		return nil // не смогли определить — пропускаем проверку
	}
	if free < size {
		return fault(http.StatusInsufficientStorage, "DISK_FULL",
			fmt.Sprintf("need %d bytes, only %d free", size, free))
	}
	return nil
}

func clampChunk(c int64) int64 {
	if c <= 0 {
		return defaultChunk
	}
	if c < minChunkSize {
		return minChunkSize
	}
	if c > maxChunkSize {
		return maxChunkSize
	}
	return c
}

func validSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func ext(name string) string {
	e := filepath.Ext(name)
	if len(e) > 8 { // защита от мусора в имени
		return ""
	}
	return e
}

func writeAt(path string, offset int64, b []byte) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteAt(b, offset)
	return err
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func newTransferID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "tr_" + hex.EncodeToString(b)
}

// ErrNotFound — для совместимости с errors.Is в API-слое при необходимости.
var ErrNotFound = errors.New("transfer not found")
