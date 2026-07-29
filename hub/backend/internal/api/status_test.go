package api

import (
	"encoding/json"
	"testing"

	"ledcasthub/internal/model"
)

// TestCampaignStatusLifecycle — статусом управляет система (spec_6 §4.2):
// создание всегда scheduled (что бы ни прислал клиент), апдейт статус не меняет.
func TestCampaignStatusLifecycle(t *testing.T) {
	h, st := newTestEnv(t)
	if rr := do(t, h, "POST", "/api/players", "", `{"id":"p1","name":"Экран 1","adSlots":14}`); rr.Code != 200 {
		t.Fatalf("player: %d %s", rr.Code, rr.Body)
	}

	// Клиент требует active — сервер создаёт scheduled.
	rr := do(t, h, "POST", "/api/campaigns", "", `{"id":"cmp-s","name":"S","startDate":"2026-07-10","endDate":"2026-07-11","status":"active","targets":[{"playerId":"p1"}]}`)
	var c model.Campaign
	if err := json.Unmarshal(rr.Body.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	if rr.Code != 200 || c.Status != model.CampaignScheduled {
		t.Fatalf("expected scheduled on create, got %d %q", rr.Code, c.Status)
	}

	// Система перевела в active (раздача) — апдейт кампании статус не сбрасывает.
	if err := scopedOf(st).MarkCampaignsActive([]string{"cmp-s"}); err != nil {
		t.Fatal(err)
	}
	rr = do(t, h, "PUT", "/api/campaigns/cmp-s", "", `{"id":"cmp-s","name":"S2","startDate":"2026-07-10","endDate":"2026-07-11","status":"draft","targets":[{"playerId":"p1"}]}`)
	if err := json.Unmarshal(rr.Body.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	if rr.Code != 200 || c.Status != model.CampaignActive || c.Name != "S2" {
		t.Fatalf("expected status preserved (active) after update, got %d %q %q", rr.Code, c.Status, c.Name)
	}

	// MarkCampaignsActive не трогает не-scheduled (идемпотентность/чужие статусы).
	if err := scopedOf(st).SetCampaignStatus("cmp-s", model.CampaignCanceled); err != nil {
		t.Fatal(err)
	}
	if err := scopedOf(st).MarkCampaignsActive([]string{"cmp-s"}); err != nil {
		t.Fatal(err)
	}
	got, _ := scopedOf(st).GetCampaign("cmp-s")
	if got.Status != model.CampaignCanceled {
		t.Fatalf("canceled must stay canceled, got %q", got.Status)
	}
}

// TestCampaignCompleted — active кампания с истёкшим endDate → completed при суточном ролловере.
func TestCampaignCompleted(t *testing.T) {
	_, st := newTestEnv(t)

	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}

	// Создаём кампанию с endDate в прошлом и сразу ставим active (обходим API-слой напрямую).
	must(scopedOf(st).SaveCampaign(model.Campaign{
		ID: "cmp-exp", Name: "Expired", StartDate: "2026-06-01", EndDate: "2026-06-30",
		Status:  model.CampaignScheduled,
		Targets: []model.CampaignTarget{{PlayerID: "ghost", SlotPos: 1, Date: "2026-06-01"}},
	}))
	must(scopedOf(st).MarkCampaignsActive([]string{"cmp-exp"}))

	c, err := scopedOf(st).GetCampaign("cmp-exp")
	must(err)
	if c.Status != model.CampaignActive {
		t.Fatalf("precondition: expected active, got %q", c.Status)
	}

	// Суточный ролловер с датой после endDate.
	must(scopedOf(st).MarkCampaignsCompleted("2026-07-01"))

	c, err = scopedOf(st).GetCampaign("cmp-exp")
	must(err)
	if c.Status != model.CampaignCompleted {
		t.Fatalf("expected completed after rollover, got %q", c.Status)
	}

	// scheduled с истёкшим endDate тоже → completed (не может выйти в эфир).
	must(scopedOf(st).SetCampaignStatus("cmp-exp", model.CampaignScheduled))
	must(scopedOf(st).MarkCampaignsCompleted("2026-07-02"))
	c, _ = scopedOf(st).GetCampaign("cmp-exp")
	if c.Status != model.CampaignCompleted {
		t.Fatalf("expired scheduled must become completed, got %q", c.Status)
	}

	// canceled не трогает.
	must(scopedOf(st).SetCampaignStatus("cmp-exp", model.CampaignCanceled))
	must(scopedOf(st).MarkCampaignsCompleted("2026-07-03"))
	c, _ = scopedOf(st).GetCampaign("cmp-exp")
	if c.Status != model.CampaignCanceled {
		t.Fatalf("canceled must stay canceled, got %q", c.Status)
	}
}
