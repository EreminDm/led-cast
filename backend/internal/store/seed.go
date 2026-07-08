package store

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"ledcast/internal/model"
)

// Seed наполняет пустую БД дефолтной композицией, ad-плейлистом и sample-креативами.
// Идемпотентна: если композиции уже есть — выходит. mediaDir — куда писать seed-ассеты.
func (s *Store) Seed(mediaDir string) error {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM compositions`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}

	// 1) Sample-креативы (SVG) на диск + записи ассетов.
	seedDir := filepath.Join(mediaDir, "seed")
	if err := os.MkdirAll(seedDir, 0o755); err != nil {
		return err
	}
	creatives := []struct {
		id, label, bg string
	}{
		{"asset-c1", "CREATIVE 1", "#1d4ed8"},
		{"asset-c2", "CREATIVE 2", "#b91c1c"},
		{"asset-c3", "CREATIVE 3", "#15803d"},
	}
	now := time.Now().UTC()
	for _, c := range creatives {
		rel := filepath.Join("seed", c.id+".svg")
		if err := os.WriteFile(filepath.Join(mediaDir, rel), []byte(creativeSVG(c.label, c.bg)), 0o644); err != nil {
			return err
		}
		if err := s.CreateAsset(model.Asset{
			ID: c.id, Kind: model.AssetImage, Path: rel,
			Width: 800, Height: 1080, CreatedAt: now,
		}); err != nil {
			return err
		}
	}

	// 1b) Альфа-оверлей (полупрозрачный SVG-бейдж) для слоёв (§5.4).
	if err := os.WriteFile(filepath.Join(seedDir, "overlay.svg"), []byte(overlaySVG()), 0o644); err != nil {
		return err
	}
	if err := s.CreateAsset(model.Asset{
		ID: "asset-overlay", Kind: model.AssetImage, Path: filepath.Join("seed", "overlay.svg"),
		Width: 800, Height: 1080, CreatedAt: now,
	}); err != nil {
		return err
	}

	// 2) Ad-плейлист с ротацией креативов.
	if err := s.SavePlaylist(model.Playlist{
		ID:   "pl-ad",
		Loop: true,
		Items: []model.PlaylistItem{
			{AssetID: "asset-c1", DurSec: 5, Fit: "cover"},
			{AssetID: "asset-c2", DurSec: 5, Fit: "cover"},
			{AssetID: "asset-c3", DurSec: 5, Fit: "cover"},
		},
	}); err != nil {
		return err
	}

	// 3) Композиция + зоны + слои (совпадает с дефолтами renderer'а; canvas/геометрия — §13).
	// Вертикальная панель (портрет) 720×1280; три полноширотных блока сверху вниз:
	// info 20% (256) · social 20% (256) · ad 60% (768).
	if _, err := s.db.Exec(`INSERT INTO compositions (id, name, canvas_w, canvas_h)
		VALUES ('default', 'default', 720, 1280)`); err != nil {
		return err
	}
	zones := []struct {
		id, kind   string
		x, y, w, h int
		playlist   string
	}{
		{"zone-info", "info", 0, 0, 720, 256, ""},
		{"zone-social", "social", 0, 256, 720, 256, ""},
		{"zone-ad", "ad", 0, 512, 720, 768, "pl-ad"},
	}
	for _, z := range zones {
		var pl any
		if z.playlist != "" {
			pl = z.playlist
		}
		if _, err := s.db.Exec(`INSERT INTO zones (id, composition_id, kind, x, y, w, h, playlist_id)
			VALUES (?, 'default', ?, ?, ?, ?, ?, ?)`, z.id, z.kind, z.x, z.y, z.w, z.h, pl); err != nil {
			return err
		}
	}
	layers := []struct {
		id, kind, target string
		z                int
	}{
		{"layer-ad-overlay", "ad_overlay", "zone-ad", 50},
		{"layer-fullscreen", "fullscreen", "", 100},
	}
	for _, l := range layers {
		if _, err := s.db.Exec(`INSERT INTO layers
			(id, composition_id, kind, z, target, source, opacity, visible, enter_kind, enter_dur, exit_kind, exit_dur)
			VALUES (?, 'default', ?, ?, ?, '', 1, 0, 'fade', 400, 'fade', 400)`,
			l.id, l.kind, l.z, l.target); err != nil {
			return err
		}
	}

	// 4) Вторая композиция «promo» — полноэкранный ad (для дайпартинга, §8). Тот же портрет 720×1280.
	if _, err := s.db.Exec(`INSERT INTO compositions (id, name, canvas_w, canvas_h)
		VALUES ('promo', 'promo (fullscreen ad)', 720, 1280)`); err != nil {
		return err
	}
	if _, err := s.db.Exec(`INSERT INTO zones (id, composition_id, kind, x, y, w, h, playlist_id)
		VALUES ('zone-ad-promo', 'promo', 'ad', 0, 0, 720, 1280, 'pl-ad')`); err != nil {
		return err
	}
	promoLayers := []struct {
		id, kind, target string
		z                int
	}{
		{"layer-ad-overlay-promo", "ad_overlay", "zone-ad-promo", 50},
		{"layer-fullscreen-promo", "fullscreen", "", 100},
	}
	for _, l := range promoLayers {
		if _, err := s.db.Exec(`INSERT INTO layers
			(id, composition_id, kind, z, target, source, opacity, visible, enter_kind, enter_dur, exit_kind, exit_dur)
			VALUES (?, 'promo', ?, ?, ?, '', 1, 0, 'fade', 400, 'fade', 400)`,
			l.id, l.kind, l.z, l.target); err != nil {
			return err
		}
	}
	return nil
}

// overlaySVG — оверлей с альфой: прозрачный фон + полупрозрачный бейдж (демо PNG/alpha-пути).
func overlaySVG() string {
	return `<svg xmlns="http://www.w3.org/2000/svg" width="800" height="1080" viewBox="0 0 800 1080">
  <rect x="60" y="900" width="680" height="120" rx="24" fill="#000000" fill-opacity="0.55"/>
  <text x="400" y="975" fill="#ffd400" font-family="system-ui,sans-serif" font-size="52"
        font-weight="800" text-anchor="middle" dominant-baseline="middle">SPONSORED</text>
</svg>`
}

func creativeSVG(label, bg string) string {
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="800" height="1080" viewBox="0 0 800 1080">
  <rect width="800" height="1080" fill="%s"/>
  <text x="400" y="540" fill="#ffffff" font-family="system-ui,sans-serif" font-size="64"
        font-weight="700" text-anchor="middle" dominant-baseline="middle">%s</text>
</svg>`, bg, label)
}
