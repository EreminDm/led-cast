// Package media — медиатека hub (spec_6 §7). Креативы хранятся «как есть»
// (без перекодирования): ffprobe для метаданных, sha256 для верификации при
// push (spec_3), thumbnail для планнера. Нормализацию делает плеер при приёме.
package media

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"ledcasthub/internal/model"
)

// Config — параметры медиатеки.
type Config struct {
	FFmpeg   string
	FFprobe  string
	MediaDir string // корень hub-media
	Timeout  time.Duration
}

// Library ингестит и хранит креативы.
type Library struct {
	cfg Config
}

// New создаёт Library с дефолтами для путей к ffmpeg/ffprobe и таймаута.
func New(cfg Config) *Library {
	if cfg.FFmpeg == "" {
		cfg.FFmpeg = "ffmpeg"
	}
	if cfg.FFprobe == "" {
		cfg.FFprobe = "ffprobe"
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 5 * time.Minute
	}
	return &Library{cfg: cfg}
}

// libDir возвращает абсолютный путь к директории хранения файлов медиатеки.
func (l *Library) libDir() string { return filepath.Join(l.cfg.MediaDir, "lib") }

// Ingest сохраняет staged-файл в медиатеку: probe → copy → sha256 → thumbnail.
// name — оригинальное имя файла; kindHint переопределяет авто-детект (может быть "").
func (l *Library) Ingest(ctx context.Context, srcPath, name, kindHint string) (model.Asset, error) {
	ctx, cancel := context.WithTimeout(ctx, l.cfg.Timeout)
	defer cancel()

	pr, err := l.probe(ctx, srcPath)
	if err != nil {
		return model.Asset{}, fmt.Errorf("probe: %w", err)
	}
	kind := resolveKind(kindHint, pr)
	if err := os.MkdirAll(l.libDir(), 0o755); err != nil {
		return model.Asset{}, err
	}

	id := newID()
	ext := pickExt(name, srcPath)
	rel := filepath.Join("lib", id+ext)
	dst := filepath.Join(l.cfg.MediaDir, rel)
	if err := copyFile(srcPath, dst); err != nil {
		return model.Asset{}, fmt.Errorf("store file: %w", err)
	}

	sum, size, err := fileSHA256(dst)
	if err != nil {
		return model.Asset{}, fmt.Errorf("hash: %w", err)
	}

	dur := pr.Duration
	if kind == string(kindImage) {
		dur = 0
	}
	// Длительность показа (spec_6 §4.5): видео — своя длина, картинка — дефолт.
	durSec := int(math.Round(dur))
	if kind == string(kindImage) {
		durSec = model.DefaultImageDurSec
	} else if durSec < 1 {
		durSec = 1
	}
	seek := 0.0
	if dur > 0 {
		seek = math.Min(1.0, dur/2)
	}
	relThumb := filepath.Join("lib", id+".thumb.jpg")
	if err := l.makeThumbnail(ctx, dst, filepath.Join(l.cfg.MediaDir, relThumb), kind, seek); err != nil {
		relThumb = "" // превью не критично
	}

	return model.Asset{
		ID:        id,
		Kind:      kind,
		Name:      name,
		Path:      filepath.ToSlash(rel),
		Thumb:     filepath.ToSlash(relThumb),
		SHA256:    sum,
		Size:      size,
		Width:     pr.Width,
		Height:    pr.Height,
		DurationS: dur,
		DurSec:    durSec,
		CreatedAt: time.Now().UTC(),
	}, nil
}

// Remove удаляет файлы ассета (файл + thumbnail) с диска.
func (l *Library) Remove(a model.Asset) {
	if a.Path != "" {
		os.Remove(filepath.Join(l.cfg.MediaDir, filepath.FromSlash(a.Path)))
	}
	if a.Thumb != "" {
		os.Remove(filepath.Join(l.cfg.MediaDir, filepath.FromSlash(a.Thumb)))
	}
}

// --- ffprobe / ffmpeg ---

type probeResult struct {
	CodecName string
	PixFmt    string
	Width     int
	Height    int
	Duration  float64
	HasAlpha  bool
	IsVideo   bool
}

// probe вызывает ffprobe и возвращает метаданные первого видео/изображения-потока.
func (l *Library) probe(ctx context.Context, path string) (probeResult, error) {
	out, err := run(ctx, l.cfg.FFprobe, "-v", "error", "-of", "json", "-show_streams", "-show_format", path)
	if err != nil {
		return probeResult{}, err
	}
	var parsed struct {
		Streams []struct {
			CodecType string `json:"codec_type"`
			CodecName string `json:"codec_name"`
			PixFmt    string `json:"pix_fmt"`
			Width     int    `json:"width"`
			Height    int    `json:"height"`
			Duration  string `json:"duration"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return probeResult{}, err
	}
	var pr probeResult
	for _, s := range parsed.Streams {
		if s.CodecType == "video" {
			pr.IsVideo = true
			pr.CodecName = s.CodecName
			pr.PixFmt = s.PixFmt
			pr.Width = s.Width
			pr.Height = s.Height
			pr.HasAlpha = pixFmtHasAlpha(s.PixFmt)
			if d, e := strconv.ParseFloat(s.Duration, 64); e == nil {
				pr.Duration = d
			}
			break
		}
	}
	if pr.Duration == 0 {
		if d, e := strconv.ParseFloat(parsed.Format.Duration, 64); e == nil {
			pr.Duration = d
		}
	}
	if !pr.IsVideo {
		return pr, fmt.Errorf("no video/image stream found")
	}
	return pr, nil
}

// makeThumbnail извлекает один кадр из src на позиции seek секунд и сохраняет
// в dst с масштабированием до ширины 320px.
func (l *Library) makeThumbnail(ctx context.Context, src, dst, kind string, seek float64) error {
	args := []string{"-nostdin", "-y"}
	if (kind == string(kindVideo) || kind == string(kindAlphaVideo)) && seek > 0 {
		args = append(args, "-ss", strconv.FormatFloat(seek, 'f', 2, 64))
	}
	args = append(args, "-i", src, "-frames:v", "1",
		"-vf", "scale=320:-1:force_original_aspect_ratio=decrease", dst)
	_, err := run(ctx, l.cfg.FFmpeg, args...)
	return err
}

// --- helpers ---

// Kinds ассета по ffprobe (совпадают со строками плеера).
type assetKind string

const (
	kindVideo      assetKind = "video"
	kindImage      assetKind = "image"
	kindAlphaVideo assetKind = "alpha_video"
)

// resolveKind определяет тип ассета из подсказки hint и ffprobe-результата.
// Явная hint из {video, image, alpha_video} имеет приоритет над авто-детектом.
func resolveKind(hint string, pr probeResult) string {
	switch assetKind(hint) {
	case kindVideo, kindImage, kindAlphaVideo:
		return hint
	}
	if pr.Duration <= 0.05 && isImageCodec(pr.CodecName) {
		return string(kindImage)
	}
	if pr.HasAlpha {
		return string(kindAlphaVideo)
	}
	return string(kindVideo)
}

// isImageCodec возвращает true для кодеков, характерных для статичных изображений.
func isImageCodec(c string) bool {
	switch c {
	case "mjpeg", "png", "bmp", "gif", "webp", "tiff", "apng":
		return true
	}
	return false
}

// pixFmtHasAlpha возвращает true, если пиксельный формат содержит альфа-канал.
func pixFmtHasAlpha(p string) bool {
	return strings.Contains(p, "a") && (strings.Contains(p, "yuva") ||
		strings.Contains(p, "rgba") || strings.Contains(p, "argb") ||
		strings.Contains(p, "bgra") || strings.Contains(p, "abgr") ||
		strings.HasPrefix(p, "ya"))
}

// pickExt определяет расширение файла из имени, затем из пути источника; иначе ".bin".
func pickExt(name, src string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if ext == "" {
		ext = strings.ToLower(filepath.Ext(src))
	}
	if ext == "" {
		ext = ".bin"
	}
	return ext
}

// copyFile копирует src → dst с fsync для гарантии записи на диск.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Sync()
}

// fileSHA256 возвращает hex-SHA256 и размер файла в байтах.
func fileSHA256(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// run запускает внешнюю команду с контекстом и возвращает объединённый вывод (stdout+stderr).
func run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("%s: %w: %s", filepath.Base(name), err, lastLines(out, 3))
	}
	return out, nil
}

// lastLines возвращает последние n строк из вывода команды (для диагностики в сообщениях об ошибке).
func lastLines(b []byte, n int) string {
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

// newID генерирует уникальный идентификатор ассета: "as_" + 8 случайных байт в hex.
func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "as_" + hex.EncodeToString(b)
}
