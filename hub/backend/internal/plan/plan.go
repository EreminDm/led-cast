// Package plan — движок позиционных слотов и конфликтов кампаний (spec_6 §5,
// ревизия 2: посуточные брони). Чистая логика: без БД и HTTP — вход (кандидат +
// ёмкости + занятые (позиция, день)), выход — поплеерный отчёт с назначениями
// по дням либо конфликтами.
package plan

import (
	"sort"
	"time"

	"ledcasthub/internal/model"
)

// Booking — занятая позиция на конкретный день (из scheduled/active кампаний).
type Booking struct {
	CampaignID  string
	PartnerID   string
	PartnerName string
	PlayerID    string
	SlotPos     int
	Day         string // YYYY-MM-DD
}

// Candidate — оцениваемая кампания. Семантика Targets (spec_6 §5.2):
//
//	slotPos=0, date=""  — авто: на каждый день младшая свободная позиция;
//	slotPos=N, date=""  — явная позиция на все дни периода;
//	slotPos=N, date=D   — явная позиция на конкретный день.
//
// День без явного выбора и без авто-цели — конфликт «no slot chosen»
// (каждый день периода обязан иметь позицию на каждом целевом экране).
type Candidate struct {
	CampaignID string // исключается из конфликтов (self, при редактировании)
	StartDate  string
	EndDate    string
	Targets    []model.CampaignTarget
}

// Conflict — почему (позиция, день) недоступна.
type Conflict struct {
	CampaignID  string `json:"campaignId,omitempty"`
	PartnerID   string `json:"partnerId,omitempty"`
	PartnerName string `json:"partnerName,omitempty"`
	SlotPos     int    `json:"slotPos,omitempty"`
	Date        string `json:"date,omitempty"`
	Reason      string `json:"reason,omitempty"` // occupied | out of range | no free slot | no slot chosen
}

// DaySlot — назначение: позиция на день.
type DaySlot struct {
	Date    string `json:"date"`
	SlotPos int    `json:"slotPos"`
}

// PlayerPlan — результат по одному экрану.
type PlayerPlan struct {
	PlayerID  string     `json:"playerId"`
	OK        bool       `json:"ok"`
	Assigned  []DaySlot  `json:"assigned"` // назначения по дням (если ok)
	Free      int        `json:"free"`     // минимум свободных позиций среди дней периода
	Conflicts []Conflict `json:"conflicts"`
}

// Report — итог по всем целевым экранам.
type Report struct {
	OK      bool         `json:"ok"`
	Players []PlayerPlan `json:"players"`
}

// maxDays — предохранитель от абсурдных периодов.
const maxDays = 366

// DateRange перечисляет дни [start,end] включительно (максимум maxDays).
// Невалидные даты или end<start → пусто.
func DateRange(start, end string) []string {
	s, err1 := parseDate(start)
	e, err2 := parseDate(end)
	if err1 != nil || err2 != nil || e.Before(s) {
		return nil
	}
	var out []string
	for d := s; !d.After(e) && len(out) < maxDays; d = d.AddDate(0, 0, 1) {
		out = append(out, d.Format("2006-01-02"))
	}
	return out
}

// Evaluate прогоняет кандидата против ёмкостей и занятых (позиция, день).
// adSlots[player] — вместимость; отсутствие/0 → model.DefaultAdSlots.
func Evaluate(cand Candidate, adSlots map[string]int, bookings []Booking) Report {
	days := DateRange(cand.StartDate, cand.EndDate)

	// Порядок целевых экранов + разбор целей.
	var players []string
	seen := map[string]bool{}
	explicitAll := map[string][]int{}            // позиция на все дни
	explicitDay := map[string]map[string][]int{} // позиция на день
	hasAuto := map[string]bool{}
	for _, t := range cand.Targets {
		if !seen[t.PlayerID] {
			seen[t.PlayerID] = true
			players = append(players, t.PlayerID)
		}
		switch {
		case t.SlotPos <= 0:
			hasAuto[t.PlayerID] = true
		case t.Date == "":
			explicitAll[t.PlayerID] = append(explicitAll[t.PlayerID], t.SlotPos)
		default:
			if explicitDay[t.PlayerID] == nil {
				explicitDay[t.PlayerID] = map[string][]int{}
			}
			explicitDay[t.PlayerID][t.Date] = append(explicitDay[t.PlayerID][t.Date], t.SlotPos)
		}
	}

	// Занятость: (player, day) → pos → бронь (self исключается).
	occ := map[string]map[string]map[int]Booking{}
	for _, b := range bookings {
		if b.CampaignID == cand.CampaignID {
			continue
		}
		if occ[b.PlayerID] == nil {
			occ[b.PlayerID] = map[string]map[int]Booking{}
		}
		if occ[b.PlayerID][b.Day] == nil {
			occ[b.PlayerID][b.Day] = map[int]Booking{}
		}
		if _, ok := occ[b.PlayerID][b.Day][b.SlotPos]; !ok {
			occ[b.PlayerID][b.Day][b.SlotPos] = b
		}
	}

	report := Report{OK: true, Players: []PlayerPlan{}}
	for _, pid := range players {
		capacity := adSlots[pid]
		if capacity <= 0 {
			capacity = model.DefaultAdSlots
		}
		pp := PlayerPlan{PlayerID: pid, OK: true, Assigned: []DaySlot{}, Conflicts: []Conflict{}, Free: capacity}

		for _, day := range days {
			dayOcc := occ[pid][day]
			if free := capacity - len(dayOcc); free < pp.Free {
				pp.Free = free
			}
			picks := dedupPositions(explicitAll[pid], explicitDay[pid][day])
			switch {
			case len(picks) > 0:
				for _, pos := range picks {
					switch {
					case pos < 1 || pos > capacity:
						pp.OK = false
						pp.Conflicts = append(pp.Conflicts, Conflict{SlotPos: pos, Date: day, Reason: "out of range"})
					default:
						if b, taken := dayOcc[pos]; taken {
							pp.OK = false
							pp.Conflicts = append(pp.Conflicts, conflictFrom(b, day))
						} else {
							pp.Assigned = append(pp.Assigned, DaySlot{Date: day, SlotPos: pos})
						}
					}
				}
			case hasAuto[pid]:
				// Авто: младшая свободная позиция этого дня.
				pos := lowestFree(capacity, dayOcc)
				if pos == 0 {
					pp.OK = false
					pp.Conflicts = append(pp.Conflicts, Conflict{Date: day, Reason: "no free slot"})
				} else {
					pp.Assigned = append(pp.Assigned, DaySlot{Date: day, SlotPos: pos})
				}
			default:
				// Покрытие: день без позиции недопустим.
				pp.OK = false
				pp.Conflicts = append(pp.Conflicts, Conflict{Date: day, Reason: "no slot chosen"})
			}
		}

		if !pp.OK {
			pp.Assigned = []DaySlot{} // не назначаем частично при провале
			report.OK = false
		}
		report.Players = append(report.Players, pp)
	}
	return report
}

// dedupPositions объединяет два среза позиций, устраняет дубли и возвращает отсортированный срез.
func dedupPositions(a, b []int) []int {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	seen := map[int]bool{}
	out := []int{}
	for _, pos := range append(append([]int{}, a...), b...) {
		if !seen[pos] {
			seen[pos] = true
			out = append(out, pos)
		}
	}
	sort.Ints(out)
	return out
}

// lowestFree ищет первую позицию [1..capacity], не занятую в occ.
func lowestFree(capacity int, occ map[int]Booking) int {
	for pos := 1; pos <= capacity; pos++ {
		if _, taken := occ[pos]; !taken {
			return pos
		}
	}
	return 0
}

// conflictFrom строит Conflict из занятой брони на конкретный день.
func conflictFrom(b Booking, day string) Conflict {
	return Conflict{
		CampaignID:  b.CampaignID,
		PartnerID:   b.PartnerID,
		PartnerName: b.PartnerName,
		SlotPos:     b.SlotPos,
		Date:        day,
		Reason:      "occupied",
	}
}

// parseDate парсит строку "YYYY-MM-DD" в time.Time.
func parseDate(s string) (time.Time, error) {
	return time.Parse("2006-01-02", s)
}
