package api

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"ledcasthub/internal/licensedclient"
	"ledcasthub/internal/model"
	"ledcasthub/internal/notify"
	"ledcasthub/internal/playerapi"
	"ledcasthub/internal/store"
)

// listPlayers — GET /api/players: список всех плееров реестра, отсортированных по имени.
func (s *server) listPlayers(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	ps, err := sc.ListPlayers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list players failed")
		return
	}
	writeJSON(w, http.StatusOK, redactPlayers(r, ps))
}

// getPlayer — GET /api/players/{id}: один плеер по id.
func (s *server) getPlayer(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	p, err := sc.GetPlayer(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "player not found", nil)
		return
	}
	writeJSON(w, http.StatusOK, redactPlayer(r, p))
}

// redactPlayer вычищает секреты экрана из ответа по роли (spec_18 §8).
//
// Делается ЗДЕСЬ, а не в SPA: скрытие поля на фронте — подсказка пользователю, а
// не защита. Оператор кампаний, открывший DevTools, увидел бы всё.
//
// PullToken не упомянут: у него json:"-", он не сериализуется никогда и уезжает
// только в провижн-бандле, который сам под ролью admin.
func redactPlayer(r *http.Request, p model.Player) model.Player {
	if id, ok := identityFrom(r); ok && id.User.Role == model.RoleAdmin {
		return p
	}
	p.APIToken = ""   // bearer самого плеера (push-режим) — секрет
	p.LicenseKey = "" // не секрет по spec_17 §5, но и не дело оператора кампаний
	return p
}

func redactPlayers(r *http.Request, ps []model.Player) []model.Player {
	out := make([]model.Player, len(ps))
	for i, p := range ps {
		out[i] = redactPlayer(r, p)
	}
	return out
}

// savePlayer — POST /api/players: создать/обновить (upsert по id).
func (s *server) savePlayer(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	var p model.Player
	if err := decodeJSON(r, &p); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "bad json: "+err.Error(), nil)
		return
	}
	s.upsertPlayer(w, sc, p)
}

// savePlayerID — PUT /api/players/{id}: id из пути авторитетнее тела.
func (s *server) savePlayerID(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	var p model.Player
	if err := decodeJSON(r, &p); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "bad json: "+err.Error(), nil)
		return
	}
	p.ID = chi.URLParam(r, "id")
	s.upsertPlayer(w, sc, p)
}

// upsertPlayer нормализует плеер, проверяет уникальность имени и адреса и сохраняет.
// Реестр hub — единая точка истины: два плеера не могут иметь одинаковый baseUrl или имя.
func (s *server) upsertPlayer(w http.ResponseWriter, sc *store.Scoped, p model.Player) {
	if p.ID == "" || p.Name == "" {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "player id and name required", nil)
		return
	}
	if p.AdSlots < 0 || p.AdSlots > 100 {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "adSlots out of range", nil)
		return
	}
	if p.Mode == "" {
		p.Mode = model.PlayerModePush
	}
	if p.Mode != model.PlayerModePush && p.Mode != model.PlayerModePull {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "mode must be push or pull", nil)
		return
	}
	// Subject-safe id обязателен для pull: id уходит в subject ledcast.pl.<id>
	// (spec_7.3 §3). Для push ограничение мягче — id остаётся как есть.
	if p.Mode == model.PlayerModePull && !notify.ValidPlayerID(p.ID) {
		writeAPIError(w, http.StatusUnprocessableEntity, "BAD_PLAYER_ID",
			"id плеера должен подходить под ^[A-Za-z0-9_-]+$ (subject-safe для NATS)", nil)
		return
	}
	// Квота экранов (spec_18 §9.5): в реестре не больше экранов, чем активных
	// лицензий у клиента. Проверяется ТОЛЬКО на создании — существующие экраны
	// не трогаем, даже если квота потом упала.
	if _, err := sc.GetPlayer(p.ID); err != nil {
		if msg, over := s.quotaExceeded(sc); over {
			writeAPIError(w, http.StatusConflict, "SCREEN_QUOTA_EXCEEDED", msg, nil)
			return
		}
	}
	// Экран (spec_8): разрешение задаётся парой (оба 0 = не задано), в разумных
	// пределах; блоки нормализуем к известному набору. Экран задан, а блоки пусты
	// → берём все.
	if (p.Width == 0) != (p.Height == 0) {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "width и height задаются вместе", nil)
		return
	}
	if p.Width < 0 || p.Height < 0 || p.Width > 10000 || p.Height > 10000 {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "разрешение вне диапазона 1..10000", nil)
		return
	}
	if !model.ValidOrientation(p.Orientation) {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "orientation: vertical | horizontal | пусто", nil)
		return
	}
	p.Blocks = model.NormalizeScreen(p.Blocks)
	if p.Width > 0 && len(p.Blocks) == 0 {
		p.Blocks = model.DefaultScreenBlocks()
	}
	// Реестр hub — единая точка истины по парку: адрес и имя экрана уникальны
	// (два разных id не могут смотреть на один плеер или называться одинаково).
	others, err := sc.ListPlayers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list players failed")
		return
	}
	for _, o := range others {
		if o.ID == p.ID {
			continue
		}
		if p.BaseURL != "" && normBaseURL(o.BaseURL) == normBaseURL(p.BaseURL) {
			writeAPIError(w, http.StatusConflict, "DUPLICATE_BASE_URL",
				fmt.Sprintf("экран с таким адресом уже существует: %q (id=%s)", o.Name, o.ID), nil)
			return
		}
		if strings.EqualFold(strings.TrimSpace(o.Name), strings.TrimSpace(p.Name)) {
			writeAPIError(w, http.StatusConflict, "DUPLICATE_NAME",
				fmt.Sprintf("экран с таким именем уже существует (id=%s)", o.ID), nil)
			return
		}
	}
	// Сохранить created_at и pull-токен, если плеер уже есть (upsert перезаписывает
	// pull_token значением из p — иначе токен затёрся бы при каждом сохранении из
	// админки, где он не приходит с клиента: json:"-", spec_7.9 §3.1).
	if existing, err := sc.GetPlayer(p.ID); err == nil {
		p.CreatedAt = existing.CreatedAt
		p.PullToken = existing.PullToken
		if p.Status == "" {
			p.Status = existing.Status
		}
		if p.LastSeenAt == nil {
			p.LastSeenAt = existing.LastSeenAt
		}
	}
	// pull-плеер получает крипто-стойкий токен при создании / переключении в pull.
	ensurePullToken(&p)
	if err := sc.SavePlayer(p); err != nil {
		// sql.ErrNoRows от savePlayer означает «такой id занят ЧУЖИМ экраном»
		// (WHERE на DO UPDATE не сработал). Наружу это обязано выглядеть как
		// «нет такого», а не как внутренняя ошибка: 500 подсказал бы, что id
		// существует (spec_18 §6.4).
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "player not found", nil)
			return
		}
		writeError(w, http.StatusInternalServerError, "save player failed: "+err.Error())
		return
	}
	saved, _ := sc.GetPlayer(p.ID)
	writeJSON(w, http.StatusOK, saved)
}

// deletePlayer — DELETE /api/players/{id}: удалить плеер из реестра.
func (s *server) deletePlayer(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	if err := sc.DeletePlayer(chi.URLParam(r, "id")); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "player not found", nil)
			return
		}
		writeError(w, http.StatusInternalServerError, "delete player failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// playerZones — POST /api/players/zones: живой список зон плеера по baseUrl.
// Источник истины — БД плеера (его GET /api/zones, spec_4 §3.1): hub ничего не
// кэширует, форма реестра всегда видит актуальные зоны. POST — чтобы apiToken
// не попадал в URL и чтобы работало для ещё не сохранённого плеера.
func (s *server) playerZones(w http.ResponseWriter, r *http.Request) {
	var req struct {
		BaseURL  string `json:"baseUrl"`
		APIToken string `json:"apiToken"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "bad json: "+err.Error(), nil)
		return
	}
	if req.BaseURL == "" {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "baseUrl required", nil)
		return
	}
	zones, err := playerapi.New(req.BaseURL, req.APIToken).GetZones(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, "PLAYER_UNREACHABLE", "get zones: "+err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, zones)
}

// pingPlayer — POST /api/players/{id}/ping: проверить доступность плеера сейчас
// и обновить статус (spec_6 §4.1).
func (s *server) pingPlayer(w http.ResponseWriter, r *http.Request) {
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
	status, seen := pingResult(r, p)
	if err := sc.SetPlayerStatus(id, status, seen); err != nil {
		writeError(w, http.StatusInternalServerError, "update status failed")
		return
	}
	updated, _ := sc.GetPlayer(id)
	writeJSON(w, http.StatusOK, updated)
}

// playerPlaylist — GET /api/players/{id}/playlist?date=YYYY-MM-DD: собранный
// рекламный плейлист плеера на день (spec_6 §6). date по умолчанию — сегодня.
func (s *server) playerPlaylist(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	if _, err := sc.GetPlayer(id); err != nil {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "player not found", nil)
		return
	}
	date := r.URL.Query().Get("date")
	if date == "" {
		date = s.d.Clock.Today()
	} else if _, err := time.Parse("2006-01-02", date); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid date (want YYYY-MM-DD)", nil)
		return
	}
	pl, err := sc.CompilePlaylist(id, date)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "compile failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, pl)
}

// playerPlan — GET /api/players/{id}/plan?from=YYYY-MM-DD: недельный бандл плана
// плеера (spec_7.2 §4) для pull-раздачи. from по умолчанию — дата hub; горизонт —
// из настроек. Медиа адресуются по sha256, serverTime — из hubclock (7.1).
func (s *server) playerPlan(w http.ResponseWriter, r *http.Request) {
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
	// Гейт лицензии (spec_17 §8.1). 409 ложится точно в существующее поведение
	// плеера: tryFetch логирует ошибку и НЕ трогает текущий план — экран
	// продолжает играть последнее, что применил, ротация дня работает, ничего
	// не чернеет. Поэтому «заморозка» почти не потребовала кода на плеере.
	if reason, blocked := licenseBlocked(p); blocked {
		writeAPIError(w, http.StatusConflict, "LICENSE_BLOCKED",
			licensedclient.HumanReason(reason), map[string]any{"reason": reason})
		return
	}
	cfg, err := s.d.Store.GetSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "read settings failed")
		return
	}
	from := r.URL.Query().Get("from")
	if from == "" {
		from = s.d.Clock.Today()
	} else if _, err := time.Parse("2006-01-02", from); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid from (want YYYY-MM-DD)", nil)
		return
	}
	bundle, err := sc.CompileBundle(id, from, cfg.PlanHorizonDays, cfg.PublicBaseURL)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "compile bundle failed: "+err.Error())
		return
	}
	// Кэш по revision (spec_7.9 §5): ревизия — контент-адрес плана, поэтому она же
	// ETag. Плеер (или CDN) с тем же If-None-Match получает 304 без тела —
	// одинаковый бандл не гоняется на каждый поллинг парка.
	etag := `"` + bundle.Revision + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache") // всегда ревалидировать по ETag, не отдавать из кэша вслепую
	if match := r.Header.Get("If-None-Match"); match == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	bundle.ServerTime = serverTime(s.d.Clock)
	bundle.GeneratedAt = s.d.Clock.Now().Format(time.RFC3339)
	writeJSON(w, http.StatusOK, bundle)
}

// genPlayerID — GET /api/players/gen-id?from=<name>: subject-safe id-slug из имени
// экрана с гарантией уникальности по реестру (spec_7.3 §3.1). Помощник формы:
// оператор не подбирает допустимый id вручную.
func (s *server) genPlayerID(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	base := slugify(r.URL.Query().Get("from"))
	if base == "" {
		base = "screen-" + shortRand()
	}
	players, err := sc.ListPlayers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list players failed")
		return
	}
	taken := make(map[string]bool, len(players))
	for _, p := range players {
		taken[p.ID] = true
	}
	id := base
	for i := 2; taken[id]; i++ {
		id = fmt.Sprintf("%s-%d", base, i)
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id})
}

// slugRunRe схлопывает любую последовательность не-[a-z0-9] в один дефис.
var slugRunRe = regexp.MustCompile(`[^a-z0-9]+`)

// translitRU — базовая транслитерация кириллицы для slug'а id (spec_7.3 §3.1).
var translitRU = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "e", 'ж': "zh",
	'з': "z", 'и': "i", 'й': "y", 'к': "k", 'л': "l", 'м': "m", 'н': "n", 'о': "o",
	'п': "p", 'р': "r", 'с': "s", 'т': "t", 'у': "u", 'ф': "f", 'х': "h", 'ц': "ts",
	'ч': "ch", 'ш': "sh", 'щ': "sch", 'ъ': "", 'ы': "y", 'ь': "", 'э': "e", 'ю': "yu",
	'я': "ya",
}

// slugify превращает имя в subject-safe slug: транслит → нижний регистр →
// не-[a-z0-9] в дефисы (схлопнуты) → обрезка по краям. Результат валиден под
// notify.ValidPlayerID (или пуст, если из имени ничего не осталось).
func slugify(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if t, ok := translitRU[r]; ok {
			b.WriteString(t)
		} else {
			b.WriteRune(r)
		}
	}
	return strings.Trim(slugRunRe.ReplaceAllString(b.String(), "-"), "-")
}

// shortRand — короткий псевдослучайный суффикс для фолбэка пустого имени.
func shortRand() string {
	const alpha = "abcdefghijklmnopqrstuvwxyz0123456789"
	n := time.Now().UnixNano()
	b := make([]byte, 4)
	for i := range b {
		b[i] = alpha[n%int64(len(alpha))]
		n /= int64(len(alpha))
	}
	return string(b)
}

// normBaseURL нормализует адрес для сравнения на дубли: регистр и хвостовые "/"
// не считаются отличием.
func normBaseURL(u string) string {
	return strings.ToLower(strings.TrimRight(strings.TrimSpace(u), "/"))
}

// pingResult пингует плеер и возвращает (status, lastSeen*).
func pingResult(r *http.Request, p model.Player) (string, *time.Time) {
	if p.BaseURL == "" {
		return model.PlayerUnknown, nil
	}
	if err := playerapi.New(p.BaseURL, p.APIToken).Ping(r.Context()); err != nil {
		return model.PlayerOffline, nil
	}
	now := time.Now().UTC()
	return model.PlayerOnline, &now
}

// quotaExceeded сообщает, исчерпана ли квота экранов клиента (spec_18 §9.5).
//
// Три граничных случая решены в пользу клиента, и это не мягкость, а инвариант
// «разграничение доступа не гасит работу»:
//
//	квота неизвестна (ни одной синхронизации) → НЕ ограничиваем. Иначе наша
//	  недоступность запрещает клиенту работать — наказывать его за нашу аварию
//	  нельзя;
//	квота упала ниже числа экранов (лицензию отозвали) → существующие экраны
//	  живут, блокируется только создание. Удалять чужие данные из-за отзыва мы
//	  не вправе, а экран без лицензии и так замораживается (spec_17 §8);
//	экран удалили и заводят заново → проходит: считаются строки в реестре, а не
//	  выпуски за всю историю.
func (s *server) quotaExceeded(sc *store.Scoped) (string, bool) {
	t, err := sc.Tenant()
	if err != nil || t.ScreenQuota == model.ScreenQuotaUnknown {
		return "", false
	}
	have, err := sc.CountPlayers()
	if err != nil || have < t.ScreenQuota {
		return "", false
	}
	return fmt.Sprintf(
		"Активных лицензий: %d, экранов заведено: %d. Чтобы добавить ещё один экран, обратитесь к поставщику.",
		t.ScreenQuota, have), true
}
