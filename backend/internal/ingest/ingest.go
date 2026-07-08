// Package ingest — пайплайн загрузки медиа (§7):
// upload(staging) → ffprobe(validate) → нормализация → thumbnail → Asset.
// Кодек приводим к гарантированно играбельному в Chromium на входе (§7).
package ingest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"ledcast/internal/model"
)

// Config — параметры ingest.
type Config struct {
	FFmpeg   string // путь к ffmpeg (по умолчанию из PATH)
	FFprobe  string // путь к ffprobe
	MediaDir string // корень библиотеки ассетов
	MaxDim   int    // ограничение длинной стороны при нормализации (px)
	Timeout  time.Duration
}

// Ingestor выполняет пайплайн.
type Ingestor struct {
	cfg Config
}

// New создаёт Ingestor с дефолтами.
func New(cfg Config) *Ingestor {
	if cfg.FFmpeg == "" {
		cfg.FFmpeg = "ffmpeg"
	}
	if cfg.FFprobe == "" {
		cfg.FFprobe = "ffprobe"
	}
	if cfg.MaxDim == 0 {
		cfg.MaxDim = 1920
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 5 * time.Minute
	}
	return &Ingestor{cfg: cfg}
}

// libDir — где лежат нормализованные файлы.
func (in *Ingestor) libDir() string { return filepath.Join(in.cfg.MediaDir, "lib") }

// Process прогоняет staged-файл через пайплайн и возвращает запись Asset.
// declaredKind может быть пустым — тогда тип определяется по ffprobe.
func (in *Ingestor) Process(ctx context.Context, srcPath, declaredKind string) (model.Asset, error) {
	ctx, cancel := context.WithTimeout(ctx, in.cfg.Timeout)
	defer cancel()

	pr, err := in.probe(ctx, srcPath)
	if err != nil {
		return model.Asset{}, fmt.Errorf("probe: %w", err)
	}
	kind := resolveKind(declaredKind, pr)
	if err := os.MkdirAll(in.libDir(), 0o755); err != nil {
		return model.Asset{}, err
	}

	id := newID()
	var (
		relPath string
		outW    = pr.Width
		outH    = pr.Height
		dur     = pr.Duration
	)

	switch kind {
	case model.AssetAlphaVideo:
		relPath = filepath.Join("lib", id+".webm")
		if err := in.encodeAlphaVideo(ctx, srcPath, filepath.Join(in.cfg.MediaDir, relPath)); err != nil {
			return model.Asset{}, fmt.Errorf("alpha encode: %w", err)
		}
	case model.AssetVideo:
		relPath = filepath.Join("lib", id+".mp4")
		if err := in.encodeH264(ctx, srcPath, filepath.Join(in.cfg.MediaDir, relPath), pr); err != nil {
			return model.Asset{}, fmt.Errorf("h264 encode: %w", err)
		}
	case model.AssetImage:
		ext := normalizeImageExt(srcPath)
		relPath = filepath.Join("lib", id+ext)
		if err := in.normalizeImage(ctx, srcPath, filepath.Join(in.cfg.MediaDir, relPath), pr); err != nil {
			return model.Asset{}, fmt.Errorf("image normalize: %w", err)
		}
		dur = 0
	default:
		return model.Asset{}, fmt.Errorf("unsupported kind: %s", kind)
	}

	// Финальные размеры/длительность по результату.
	if final, err := in.probe(ctx, filepath.Join(in.cfg.MediaDir, relPath)); err == nil {
		if final.Width > 0 {
			outW, outH = final.Width, final.Height
		}
		if final.Duration > 0 {
			dur = final.Duration
		}
	}

	// Thumbnail. Для видео берём кадр в безопасной точке (с учётом длины).
	seek := 0.0
	if dur > 0 {
		seek = math.Min(1.0, dur/2)
	}
	relThumb := filepath.Join("lib", id+".thumb.jpg")
	if err := in.makeThumbnail(ctx, filepath.Join(in.cfg.MediaDir, relPath), filepath.Join(in.cfg.MediaDir, relThumb), kind, seek); err != nil {
		relThumb = "" // не критично — ассет валиден и без превью
	}

	return model.Asset{
		ID:        id,
		Kind:      kind,
		Path:      filepath.ToSlash(relPath),
		Thumb:     filepath.ToSlash(relThumb),
		Width:     outW,
		Height:    outH,
		DurationS: dur,
		CreatedAt: time.Now().UTC(),
	}, nil
}

// --- ffprobe ---

type probeResult struct {
	CodecType string
	CodecName string
	PixFmt    string
	Width     int
	Height    int
	Duration  float64
	HasAlpha  bool
}

func (in *Ingestor) probe(ctx context.Context, path string) (probeResult, error) {
	out, err := run(ctx, in.cfg.FFprobe, "-v", "error", "-of", "json",
		"-show_streams", "-show_format", path)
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
			pr.CodecType = s.CodecType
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
	if pr.CodecType == "" {
		return pr, fmt.Errorf("no video/image stream found")
	}
	return pr, nil
}

// --- ffmpeg энкодеры ---

func (in *Ingestor) encodeH264(ctx context.Context, src, dst string, pr probeResult) error {
	args := []string{"-nostdin", "-y", "-i", src,
		"-c:v", "libx264", "-profile:v", "high", "-pix_fmt", "yuv420p", "-preset", "veryfast", "-crf", "20"}
	if vf := in.scaleFilter(pr); vf != "" {
		args = append(args, "-vf", vf)
	}
	args = append(args, "-c:a", "aac", "-b:a", "128k", "-movflags", "+faststart", dst)
	_, err := run(ctx, in.cfg.FFmpeg, args...)
	return err
}

func (in *Ingestor) encodeAlphaVideo(ctx context.Context, src, dst string) error {
	// VP9 + alpha (§5.4, §7): yuva420p, нативно композитится в Chromium.
	_, err := run(ctx, in.cfg.FFmpeg, "-nostdin", "-y", "-i", src,
		"-c:v", "libvpx-vp9", "-pix_fmt", "yuva420p", "-b:v", "0", "-crf", "30",
		"-an", dst)
	return err
}

func (in *Ingestor) normalizeImage(ctx context.Context, src, dst string, pr probeResult) error {
	args := []string{"-nostdin", "-y", "-i", src}
	if vf := in.scaleFilter(pr); vf != "" {
		args = append(args, "-vf", vf)
	}
	args = append(args, dst)
	_, err := run(ctx, in.cfg.FFmpeg, args...)
	return err
}

func (in *Ingestor) makeThumbnail(ctx context.Context, src, dst string, kind model.AssetKind, seek float64) error {
	args := []string{"-nostdin", "-y"}
	if (kind == model.AssetVideo || kind == model.AssetAlphaVideo) && seek > 0 {
		args = append(args, "-ss", strconv.FormatFloat(seek, 'f', 2, 64))
	}
	args = append(args, "-i", src, "-frames:v", "1",
		"-vf", "scale=320:-1:force_original_aspect_ratio=decrease", dst)
	_, err := run(ctx, in.cfg.FFmpeg, args...)
	return err
}

// scaleFilter возвращает -vf scale для даунскейла, если длинная сторона > MaxDim.
func (in *Ingestor) scaleFilter(pr probeResult) string {
	long := pr.Width
	if pr.Height > long {
		long = pr.Height
	}
	if long <= in.cfg.MaxDim || long == 0 {
		return ""
	}
	// уменьшаем по длинной стороне, чётные размеры (для yuv420p)
	if pr.Width >= pr.Height {
		return fmt.Sprintf("scale=%d:-2", in.cfg.MaxDim)
	}
	return fmt.Sprintf("scale=-2:%d", in.cfg.MaxDim)
}

// --- helpers ---

func run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("%s: %w: %s", filepath.Base(name), err, lastLines(out, 3))
	}
	return out, nil
}

func lastLines(b []byte, n int) string {
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

func resolveKind(declared string, pr probeResult) model.AssetKind {
	switch model.AssetKind(declared) {
	case model.AssetVideo, model.AssetImage, model.AssetAlphaVideo:
		return model.AssetKind(declared)
	}
	// авто-детект: статика (длительность ~0 и типичный image-кодек) → image
	if pr.Duration <= 0.05 && isImageCodec(pr.CodecName) {
		return model.AssetImage
	}
	if pr.HasAlpha {
		return model.AssetAlphaVideo
	}
	return model.AssetVideo
}

func isImageCodec(c string) bool {
	switch c {
	case "mjpeg", "png", "bmp", "gif", "webp", "tiff", "apng":
		return true
	}
	return false
}

func pixFmtHasAlpha(p string) bool {
	return strings.Contains(p, "a") && (strings.Contains(p, "yuva") ||
		strings.Contains(p, "rgba") || strings.Contains(p, "argb") ||
		strings.Contains(p, "bgra") || strings.Contains(p, "abgr") ||
		strings.HasPrefix(p, "ya"))
}

func normalizeImageExt(src string) string {
	ext := strings.ToLower(filepath.Ext(src))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".svg":
		return ext
	}
	return ".png"
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "as_" + hex.EncodeToString(b)
}
