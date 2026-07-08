package plan

import (
	"testing"

	"ledcasthub/internal/model"
)

func targets(players ...string) []model.CampaignTarget {
	out := make([]model.CampaignTarget, len(players))
	for i, p := range players {
		out[i] = model.CampaignTarget{PlayerID: p} // slotPos=0, date="" → авто
	}
	return out
}

// book — посуточные брони позиции pos на player в [start,end].
func book(campaign, partner, partnerName, player string, pos int, start, end string) []Booking {
	var out []Booking
	for _, day := range DateRange(start, end) {
		out = append(out, Booking{CampaignID: campaign, PartnerID: partner, PartnerName: partnerName,
			PlayerID: player, SlotPos: pos, Day: day})
	}
	return out
}

func slots(pp PlayerPlan) map[string]int {
	m := map[string]int{}
	for _, ds := range pp.Assigned {
		m[ds.Date] = ds.SlotPos
	}
	return m
}

// Посуточное авто: Pepsi держит #1 на p5 только 10–12.07 — Fanta (10–13.07)
// получает #2 в занятые дни и #1 в свободный день 13.07. Обе кампании ок.
func TestAutoAssignPerDay(t *testing.T) {
	existing := book("pepsi", "pepsi", "Pepsi", "p5", 1, "2026-07-10", "2026-07-12")
	cand := Candidate{CampaignID: "fanta", StartDate: "2026-07-10", EndDate: "2026-07-13", Targets: targets("p2", "p5")}
	r := Evaluate(cand, nil, existing)
	if !r.OK {
		t.Fatalf("expected OK, got %+v", r)
	}
	for _, pp := range r.Players {
		got := slots(pp)
		if pp.PlayerID == "p5" {
			want := map[string]int{"2026-07-10": 2, "2026-07-11": 2, "2026-07-12": 2, "2026-07-13": 1}
			for d, pos := range want {
				if got[d] != pos {
					t.Fatalf("p5 %s: want #%d, got #%d (%+v)", d, pos, got[d], pp.Assigned)
				}
			}
		} else if got["2026-07-10"] != 1 || len(pp.Assigned) != 4 {
			t.Fatalf("p2 should get #1 all 4 days, got %+v", pp.Assigned)
		}
	}
}

// «Кейс среды»: в один день периода все позиции заняты → конфликт «no free
// slot» именно на этот день, кампания не проходит.
func TestFullDayConflict(t *testing.T) {
	adSlots := map[string]int{"p5": 2}
	existing := append(
		book("a", "a", "", "p5", 1, "2026-07-16", "2026-07-16"),
		book("b", "b", "", "p5", 2, "2026-07-16", "2026-07-16")...)
	cand := Candidate{CampaignID: "c", StartDate: "2026-07-15", EndDate: "2026-07-17", Targets: targets("p5")}
	r := Evaluate(cand, adSlots, existing)
	if r.OK {
		t.Fatal("expected conflict: 2026-07-16 fully booked")
	}
	pp := r.Players[0]
	if pp.Free != 0 || len(pp.Conflicts) != 1 || pp.Conflicts[0].Date != "2026-07-16" || pp.Conflicts[0].Reason != "no free slot" {
		t.Fatalf("expected single 'no free slot' conflict on 07-16, got free=%d %+v", pp.Free, pp.Conflicts)
	}
}

// Явный спор за одну позицию в пересекающиеся даты → конфликты по дням
// пересечения с указанием, кто занял (spec_6 критерий §11.3).
func TestExplicitSamePositionConflict(t *testing.T) {
	existing := book("pepsi", "pepsi", "Pepsi", "p5", 1, "2026-07-01", "2026-07-31")
	cand := Candidate{
		CampaignID: "fanta", StartDate: "2026-07-10", EndDate: "2026-07-12",
		Targets: []model.CampaignTarget{{PlayerID: "p5", SlotPos: 1}}, // явно #1 на все дни
	}
	r := Evaluate(cand, nil, existing)
	if r.OK {
		t.Fatal("expected SLOT_CONFLICT on explicit same position")
	}
	c := r.Players[0].Conflicts
	if len(c) != 3 || c[0].SlotPos != 1 || c[0].PartnerName != "Pepsi" || c[0].Date != "2026-07-10" {
		t.Fatalf("expected 3 daily conflicts citing Pepsi @#1, got %+v", c)
	}
}

// Кейс пользователя: #1 занят только 1-й день — вручную #2 на этот день и #1
// на остальные → всё ок.
func TestManualPerDayMix(t *testing.T) {
	existing := book("x", "x", "", "p1", 1, "2026-07-01", "2026-07-01")
	cand := Candidate{
		CampaignID: "y", StartDate: "2026-07-01", EndDate: "2026-07-04",
		Targets: []model.CampaignTarget{
			{PlayerID: "p1", SlotPos: 2, Date: "2026-07-01"},
			{PlayerID: "p1", SlotPos: 1, Date: "2026-07-02"},
			{PlayerID: "p1", SlotPos: 1, Date: "2026-07-03"},
			{PlayerID: "p1", SlotPos: 1, Date: "2026-07-04"},
		},
	}
	r := Evaluate(cand, nil, existing)
	if !r.OK {
		t.Fatalf("expected OK, got %+v", r.Players[0].Conflicts)
	}
	got := slots(r.Players[0])
	if got["2026-07-01"] != 2 || got["2026-07-02"] != 1 || got["2026-07-04"] != 1 {
		t.Fatalf("expected #2 on day1 and #1 after, got %+v", r.Players[0].Assigned)
	}
}

// Покрытие: день периода без выбранной позиции (и без авто) → конфликт.
func TestCoverageEveryDay(t *testing.T) {
	cand := Candidate{
		CampaignID: "y", StartDate: "2026-07-01", EndDate: "2026-07-03",
		Targets: []model.CampaignTarget{{PlayerID: "p1", SlotPos: 1, Date: "2026-07-01"}},
	}
	r := Evaluate(cand, nil, nil)
	if r.OK {
		t.Fatal("expected coverage conflict: days 02-03 have no slot")
	}
	c := r.Players[0].Conflicts
	if len(c) != 2 || c[0].Reason != "no slot chosen" || c[0].Date != "2026-07-02" {
		t.Fatalf("expected 'no slot chosen' on 07-02..03, got %+v", c)
	}
}

// Непересекающиеся даты → конфликта нет.
func TestNonOverlappingDatesNoConflict(t *testing.T) {
	existing := book("pepsi", "pepsi", "", "p5", 1, "2026-07-01", "2026-07-31")
	cand := Candidate{
		CampaignID: "fanta", StartDate: "2026-08-01", EndDate: "2026-08-03",
		Targets: []model.CampaignTarget{{PlayerID: "p5", SlotPos: 1}},
	}
	r := Evaluate(cand, nil, existing)
	if !r.OK || len(r.Players[0].Assigned) != 3 {
		t.Fatalf("expected OK with #1 on 3 days, got %+v", r.Players[0])
	}
}

// Редактирование кампании не конфликтует сама с собой (self исключается).
func TestSelfExclusion(t *testing.T) {
	existing := book("pepsi", "pepsi", "", "p5", 1, "2026-07-01", "2026-07-31")
	cand := Candidate{
		CampaignID: "pepsi", StartDate: "2026-07-01", EndDate: "2026-07-31",
		Targets: []model.CampaignTarget{{PlayerID: "p5", SlotPos: 1}},
	}
	r := Evaluate(cand, nil, existing)
	if !r.OK {
		t.Fatalf("editing self should not conflict, got %+v", r)
	}
}
