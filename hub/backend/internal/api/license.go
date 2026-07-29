package api

import (
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"ledcasthub/internal/licensedclient"
	"ledcasthub/internal/model"
)

// Лицензирование на стороне хаба (spec_17 §11.2).
//
// Хаб здесь — ретранслятор и кэш вердикта, не более. Он не может ни выдать
// аренду (её подписывает лицензионный сервис ключом, к которому у хаба нет
// доступа), ни отменить чужую — только придержать.

// serveLicense — POST /api/players/{id}/license.
//
// Живёт под тем же requirePlayerAuth, что /plan и /report: плеер предъявляет
// свой pull-токен, ничего нового провижинить не нужно.
func (s *server) serveLicense(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	p, err := sc.GetPlayer(id)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "player not found", nil)
		return
	}

	var hb licensedclient.Heartbeat
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&hb); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid body", nil)
		return
	}
	if hb.InstanceID == "" {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "instanceId required", nil)
		return
	}

	// Лицензирование выключено (нет LICENSED_URL) — отвечаем «ок» без аренды.
	// Так ведёт себя дев-среда и парк, поднятый до spec_17: плеер увидит
	// отсутствие аренды и, по своей же логике, работать не перестанет.
	if !s.d.Licensed.Enabled() {
		writeJSON(w, http.StatusOK, licensedclient.Response{Verdict: licensedclient.VerdictOK})
		return
	}

	// Ключ берём ИЗ РЕЕСТРА, а не из тела запроса, если он там задан: экран не
	// должен уметь предъявить чужой ключ, подменив тело. Если в реестре пусто —
	// принимаем присланный (первичная настройка, когда оператор вписал ключ в
	// hub.env раньше, чем в карточку экрана).
	if p.LicenseKey != "" {
		hb.LicenseKey = p.LicenseKey
	}
	hb.PlayerID = p.ID
	hb.IP = playerIP(r)

	resp, err := s.d.Licensed.Heartbeat(r.Context(), hb)
	if err != nil {
		// Сервис недоступен. Прежний вердикт в кэше не трогаем: экран
		// продолжит жить по нему и по своей действующей аренде.
		slog.Warn("licensed: хартбит не доставлен", "err", err, "player", id)
		writeAPIError(w, http.StatusServiceUnavailable, "LICENSED_UNAVAILABLE",
			"license service unreachable", nil)
		return
	}

	now := time.Now().UTC().Format(time.RFC3339)
	if err := s.d.Store.SetLicenseVerdict(p.ID, resp.Verdict, now, leaseExpiry(resp)); err != nil {
		slog.Error("licensed: сохранение вердикта", "err", err, "player", id)
	}
	if licensedclient.Blocking(resp.Verdict) {
		slog.Warn("licensed: экран заблокирован", "player", id,
			"verdict", resp.Verdict, "reason", licensedclient.HumanReason(resp.Verdict))
	}
	writeJSON(w, http.StatusOK, resp)
}

// playerIP — адрес экрана. RealIP-middleware уже нормализовал RemoteAddr по
// X-Forwarded-For, здесь остаётся отрезать порт.
func playerIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// leaseExpiry достаёт срок из выданной аренды, не разбирая её целиком.
func leaseExpiry(resp licensedclient.Response) string {
	if len(resp.Lease) == 0 {
		return ""
	}
	var l struct {
		ExpiresAt string `json:"expiresAt"`
	}
	if err := json.Unmarshal(resp.Lease, &l); err != nil {
		return ""
	}
	return l.ExpiresAt
}

// licenseBlocked — гейт для GET /plan (spec_17 §8.1).
//
// Возвращает причину, если экрану сейчас нельзя отдавать новые планы.
//
// Судим по КЭШУ, а не ходим в сервис: /plan опрашивается каждые 60 секунд всем
// парком, и синхронный вызов на каждый поллинг превратил бы лицензионный сервис
// в общую точку отказа раздачи. Кэш обновляется хартбитом раз в 5 минут — этого
// достаточно, потому что аренда всё равно живёт семь суток.
func licenseBlocked(p model.Player) (string, bool) {
	if !licensedclient.Blocking(p.LicenseState) {
		return "", false
	}
	return p.LicenseState, true
}
