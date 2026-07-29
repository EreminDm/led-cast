package api

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"ledcasthub/internal/model"
	"ledcasthub/internal/notify"
	"ledcasthub/internal/plan"
	"ledcasthub/internal/store"
)

// listCampaigns — GET /api/campaigns: список всех кампаний с креативами и целями.
func (s *server) listCampaigns(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	cs, err := sc.ListCampaigns()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list campaigns failed")
		return
	}
	writeJSON(w, http.StatusOK, cs)
}

// getCampaign — GET /api/campaigns/{id}: одна кампания целиком (с креативом и целями).
func (s *server) getCampaign(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	c, err := sc.GetCampaign(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "campaign not found", nil)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// saveCampaign — POST /api/campaigns: создать/обновить кампанию.
// Гейт конфликтов слотов (spec_6 §5) добавляется в T6.3.
func (s *server) saveCampaign(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	var c model.Campaign
	if err := decodeJSON(r, &c); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "bad json: "+err.Error(), nil)
		return
	}
	s.persistCampaign(w, sc, c)
}

// saveCampaignID — PUT /api/campaigns/{id}: id из пути авторитетнее тела.
func (s *server) saveCampaignID(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	var c model.Campaign
	if err := decodeJSON(r, &c); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "bad json: "+err.Error(), nil)
		return
	}
	c.ID = chi.URLParam(r, "id")
	s.persistCampaign(w, sc, c)
}

// persistCampaign — общий путь создания/обновления: принудительный статус системы
// → гейт принадлежности контента → гейт конфликтов → сохранение → авто-раздача.
func (s *server) persistCampaign(w http.ResponseWriter, sc *store.Scoped, c model.Campaign) {
	if msg := validateCampaign(&c); msg != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, "INVALID_CAMPAIGN", msg, nil)
		return
	}
	// Статусом управляет система (spec_6 §4.2): новая кампания всегда
	// scheduled; scheduled → active выставляет успешная раздача (§8).
	// Через API статус не меняется — при апдейте сохраняется текущий.
	if existing, err := sc.GetCampaign(c.ID); err == nil {
		c.Status = existing.Status
	} else {
		c.Status = model.CampaignScheduled
	}
	// Креатив v2 (spec_13 §4/§12): нормализация + структурная проверка — ТОЛЬКО при
	// сохранении. Dry-run /validate креатив не требует, чтобы предпросмотр слотов
	// работал на незаполненной форме (иначе авто-раскладка не подсветится зелёным).
	model.NormalizeCreative(c.Creative)
	if msg := model.ValidateCreative(c.Creative); msg != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, "INVALID_CAMPAIGN", msg, nil)
		return
	}
	// Гейт принадлежности контента (spec_6 §5.5): ролики креатива обязаны
	// принадлежать партнёру кампании — серверная гарантия инварианта UI.
	if code, msg, extra := s.checkCreativeOwnership(sc, c); code != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, code, msg, extra)
		return
	}
	// Гейт конфликтов слотов (spec_6 §5) — только для бронирующих статусов;
	// draft слоты не резервирует.
	if c.Status == model.CampaignScheduled || c.Status == model.CampaignActive {
		report, assigned, unknown, err := s.gateCampaign(sc, c)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "conflict check failed: "+err.Error())
			return
		}
		if len(unknown) > 0 {
			writeAPIError(w, http.StatusUnprocessableEntity, "UNKNOWN_PLAYER",
				"targeted players not in registry", map[string]any{"players": unknown})
			return
		}
		if !report.OK {
			writeAPIError(w, http.StatusConflict, "SLOT_CONFLICT",
				"targeted players have no free ad slot for the whole campaign period",
				map[string]any{"ok": report.OK, "players": report.Players})
			return
		}
		c.Targets = assigned // назначенные позиции из движка
	}
	if err := sc.SaveCampaign(c); err != nil {
		// id занят кампанией чужого клиента → «нет такой» (spec_18 §6.4).
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "campaign not found", nil)
			return
		}
		writeError(w, http.StatusInternalServerError, "save campaign failed: "+err.Error())
		return
	}
	saved, _ := sc.GetCampaign(c.ID)
	affected := distinctPlayers(saved.Targets)
	s.triggerResync(sc, affected)                          // spec_6 §8: on-change push (--auto-sync)
	s.nudgePull(sc, affected, notify.ReasonCampaignChange) // spec_7.3 §5: pull-плееры
	writeJSON(w, http.StatusOK, saved)
}

// validateHandler — POST /api/campaigns/validate: dry-run гейта (spec_6 §5.3).
// Возвращает поплеерный отчёт с предлагаемыми позициями, без записи.
func (s *server) validateHandler(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	var c model.Campaign
	if err := decodeJSON(r, &c); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "bad json: "+err.Error(), nil)
		return
	}
	if msg := validateCampaign(&c); msg != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, "INVALID_CAMPAIGN", msg, nil)
		return
	}
	report, _, unknown, err := s.gateCampaign(sc, c)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "conflict check failed: "+err.Error())
		return
	}
	if len(unknown) > 0 {
		writeAPIError(w, http.StatusUnprocessableEntity, "UNKNOWN_PLAYER",
			"targeted players not in registry", map[string]any{"players": unknown})
		return
	}
	writeJSON(w, http.StatusOK, report)
}

// gateCampaign прогоняет кампанию через движок конфликтов (spec_6 §5): собирает
// ёмкости целевых плееров и существующие брони, возвращает отчёт + назначенные
// позиции (для сохранения) + список неизвестных плееров.
func (s *server) gateCampaign(sc *store.Scoped, c model.Campaign) (plan.Report, []model.CampaignTarget, []string, error) {
	players := distinctPlayers(c.Targets)
	adSlots := map[string]int{}
	var unknown []string
	for _, pid := range players {
		p, err := sc.GetPlayer(pid)
		if err != nil {
			unknown = append(unknown, pid)
			continue
		}
		capacity := p.AdSlots
		if capacity <= 0 {
			capacity = model.DefaultAdSlots
		}
		adSlots[pid] = capacity
	}
	if len(unknown) > 0 {
		return plan.Report{}, nil, unknown, nil
	}
	bookings, err := sc.BookingsForPlayers(players, c.ID, c.StartDate, c.EndDate)
	if err != nil {
		return plan.Report{}, nil, nil, err
	}
	report := plan.Evaluate(plan.Candidate{
		CampaignID: c.ID,
		StartDate:  c.StartDate,
		EndDate:    c.EndDate,
		Targets:    c.Targets,
	}, adSlots, bookings)
	return report, flattenAssigned(report), nil, nil
}

// checkCreativeOwnership — гейт spec_6 §5.5: базовый и оверлей-ролики креатива
// принадлежат партнёру кампании. "" = ок, иначе (code, message, extra).
func (s *server) checkCreativeOwnership(sc *store.Scoped, c model.Campaign) (string, string, map[string]any) {
	if c.Creative == nil {
		return "", "", nil
	}
	for _, assetID := range c.Creative.CreativeAssetIDs() {
		a, err := sc.GetAsset(assetID)
		if err != nil {
			return "UNKNOWN_ASSET", "asset not found: " + assetID,
				map[string]any{"assetId": assetID}
		}
		if a.PartnerID == "" || a.PartnerID != c.PartnerID {
			return "ASSET_PARTNER_MISMATCH",
				fmt.Sprintf("ролик %q принадлежит партнёру %q, а кампания — партнёру %q",
					a.Name, a.PartnerID, c.PartnerID),
				map[string]any{"assetId": assetID, "assetPartnerId": a.PartnerID, "campaignPartnerId": c.PartnerID}
		}
	}
	return "", "", nil
}

// distinctPlayers выбирает уникальные playerID из списка целей кампании.
func distinctPlayers(ts []model.CampaignTarget) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range ts {
		if !seen[t.PlayerID] {
			seen[t.PlayerID] = true
			out = append(out, t.PlayerID)
		}
	}
	return out
}

// flattenAssigned разворачивает поплеерный отчёт в плоский список CampaignTarget.
func flattenAssigned(r plan.Report) []model.CampaignTarget {
	out := []model.CampaignTarget{}
	for _, pp := range r.Players {
		for _, ds := range pp.Assigned {
			out = append(out, model.CampaignTarget{PlayerID: pp.PlayerID, SlotPos: ds.SlotPos, Date: ds.Date})
		}
	}
	return out
}

// deleteCampaign — DELETE /api/campaigns/{id}: удаляет кампанию и освобождает
// посуточные брони. Completed-кампании защищены от удаления (COMPLETED_IMMUTABLE).
func (s *server) deleteCampaign(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	// Собрать затронутые плееры до удаления — их плейлисты надо пересобрать.
	var affected []string
	if c, err := sc.GetCampaign(id); err == nil {
		if c.Status == model.CampaignCompleted {
			writeAPIError(w, http.StatusUnprocessableEntity, "COMPLETED_IMMUTABLE", "completed campaigns cannot be deleted", nil)
			return
		}
		affected = distinctPlayers(c.Targets)
	}
	if err := sc.DeleteCampaign(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "campaign not found", nil)
			return
		}
		writeError(w, http.StatusInternalServerError, "delete campaign failed")
		return
	}
	s.triggerResync(sc, affected)                          // spec_6 §8: on-change push (--auto-sync)
	s.nudgePull(sc, affected, notify.ReasonCampaignChange) // spec_7.3 §5: pull-плееры
	w.WriteHeader(http.StatusNoContent)
}

// validateCampaign нормализует и проверяет кампанию; "" = ок, иначе текст ошибки.
func validateCampaign(c *model.Campaign) string {
	if c.Name == "" {
		return "campaign name required"
	}
	start, err := parseDate(c.StartDate)
	if err != nil {
		return "invalid startDate (want YYYY-MM-DD)"
	}
	end, err := parseDate(c.EndDate)
	if err != nil {
		return "invalid endDate (want YYYY-MM-DD)"
	}
	if end.Before(start) {
		return "endDate before startDate"
	}
	if c.ID == "" {
		c.ID = "cmp_" + randHex(6)
	}
	if c.SlotsPerPlayer <= 0 {
		c.SlotsPerPlayer = 1
	}
	if c.Status == "" {
		c.Status = model.CampaignScheduled
	}
	if c.Targets == nil {
		c.Targets = []model.CampaignTarget{}
	}
	return ""
}

// parseDate парсит строку "YYYY-MM-DD" в time.Time.
func parseDate(s string) (time.Time, error) {
	return time.Parse("2006-01-02", s)
}

// randHex генерирует n случайных байт, возвращает их hex-представление.
func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
