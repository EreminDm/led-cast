package api

import (
	"net/http"
	"os"
	"path/filepath"

	"github.com/go-chi/chi/v5"

	"ledcasthub/internal/model"
	"ledcasthub/internal/notify"
)

// provisionBundle — конфиг pull-плеера (spec_7.9 §4.1): оператор переносит его в
// флаги/конфиг плеера (--hub-url/--hub-token/--hub-nats-url/--hub-nats-creds).
// Содержит секреты (pullToken, natsCreds) — отдаётся только под админ-токеном
// (requireAdmin).
type provisionBundle struct {
	PlayerID  string `json:"playerId"`
	Mode      string `json:"mode"`
	HubURL    string `json:"hubUrl"`              // публичный URL hub (settings.publicBaseUrl)
	PullToken string `json:"pullToken"`           // per-player секрет: bearer к /plan, /report, /media
	NATSURL   string `json:"natsUrl"`             // публичный URL брокера (--nats-public-url)
	Subject   string `json:"subject"`             // ledcast.pl.<id> — плеер подписан только на него
	NATSCreds string `json:"natsCreds,omitempty"` // содержимое <id>.creds, если hub им управляет
	// LicenseKey — ключ лицензии экрана (spec_17 §11.2) → LEDCAST_LICENSE_KEY
	// в /etc/ledcast/hub.env. Не секрет (§5), но едет тем же путём, что и
	// остальная конфигурация, чтобы оператор переносил всё за один раз.
	LicenseKey string `json:"licenseKey,omitempty"`
}

// buildProvision собирает конфиг-бандл из настроек, флагов и (опц.) creds-файла.
func (s *server) buildProvision(p model.Player) provisionBundle {
	cfg, _ := s.d.Store.GetSettings()
	b := provisionBundle{
		PlayerID:   p.ID,
		Mode:       p.Mode,
		HubURL:     cfg.PublicBaseURL,
		PullToken:  p.PullToken,
		NATSURL:    s.d.NATSPublicURL,
		Subject:    notify.SubjectFor(p.ID),
		LicenseKey: p.LicenseKey,
	}
	// Per-player NATS-creds (nkey/JWT: sub своего subject, publish запрещён) —
	// deploy-выбор (spec_7.9 §4). Если hub хранит их файлами <id>.creds, отдаём
	// содержимое в бандле; иначе оператор провижинит их вне hub (nsc).
	if s.d.NATSCredsDir != "" {
		if data, err := os.ReadFile(filepath.Join(s.d.NATSCredsDir, p.ID+".creds")); err == nil {
			b.NATSCreds = string(data)
		}
	}
	return b
}

// getProvision — GET /api/players/{id}/provision (spec_7.9 §4.1): конфиг-бандл
// pull-плеера для переноса в его конфиг. Только для pull-плееров.
func (s *server) getProvision(w http.ResponseWriter, r *http.Request) {
	p, ok := s.provisionPlayer(w, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.buildProvision(p))
}

// rotateToken — POST /api/players/{id}/rotate-token (spec_7.9 §3.1): выдаёт новый
// pull-токен, старый немедленно инвалидируется (плеер надо переконфигурировать).
// Возвращает свежий конфиг-бандл.
func (s *server) rotateToken(w http.ResponseWriter, r *http.Request) {
	p, ok := s.provisionPlayer(w, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	p.PullToken = genToken()
	if err := s.d.Store.SetPullToken(p.ID, p.PullToken); err != nil {
		writeError(w, http.StatusInternalServerError, "rotate token failed")
		return
	}
	writeJSON(w, http.StatusOK, s.buildProvision(p))
}

// provisionPlayer загружает pull-плеера и лениво выдаёт токен, если его ещё нет
// (плеер, созданный до 7.9-миграции). Пишет ошибку в w и возвращает ok=false.
func (s *server) provisionPlayer(w http.ResponseWriter, id string) (model.Player, bool) {
	p, err := s.d.Store.GetPlayer(id)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "player not found", nil)
		return p, false
	}
	if p.Mode != model.PlayerModePull {
		writeAPIError(w, http.StatusConflict, "NOT_PULL", "provisioning only for pull-mode players", nil)
		return p, false
	}
	if p.PullToken == "" {
		p.PullToken = genToken()
		if err := s.d.Store.SetPullToken(id, p.PullToken); err != nil {
			writeError(w, http.StatusInternalServerError, "issue token failed")
			return p, false
		}
	}
	return p, true
}
