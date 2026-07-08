package api

import (
	"encoding/json"
	"testing"
)

// TestOccupancy — занятость позиций на период: пересечение дат, exclude
// собственной кампании, пустой результат вне периода.
func TestOccupancy(t *testing.T) {
	h := newTestHandler(t, "")
	if rr := do(t, h, "POST", "/api/players", "", `{"id":"p1","name":"Экран 1","adSlots":14}`); rr.Code != 200 {
		t.Fatalf("player: %d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "POST", "/api/campaigns", "", `{"id":"cmp-a","name":"A","startDate":"2026-07-10","endDate":"2026-07-20","status":"scheduled","targets":[{"playerId":"p1"}]}`); rr.Code != 200 {
		t.Fatalf("campaign: %d %s", rr.Code, rr.Body)
	}

	get := func(qs string) []playerOccupancy {
		t.Helper()
		rr := do(t, h, "GET", "/api/occupancy?"+qs, "", "")
		if rr.Code != 200 {
			t.Fatalf("occupancy %s: %d %s", qs, rr.Code, rr.Body)
		}
		var out []playerOccupancy
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// Пересекающийся период → посуточные брони #1 за дни пересечения (15..20 июля).
	occ := get("players=p1&start=2026-07-15&end=2026-07-25")
	if len(occ) != 1 || len(occ[0].Occupied) != 6 {
		t.Fatalf("expected 6 daily bookings of slot 1, got %+v", occ)
	}
	if occ[0].Occupied[0].SlotPos != 1 || occ[0].Occupied[0].Date == "" {
		t.Fatalf("expected per-day slot 1 bookings, got %+v", occ[0].Occupied[0])
	}
	// Вне периода → пусто.
	if occ := get("players=p1&start=2026-08-01&end=2026-08-05"); len(occ[0].Occupied) != 0 {
		t.Fatalf("expected empty outside period, got %+v", occ)
	}
	// Собственная кампания исключается (редактирование).
	if occ := get("players=p1&start=2026-07-15&end=2026-07-25&exclude=cmp-a"); len(occ[0].Occupied) != 0 {
		t.Fatalf("expected empty with exclude, got %+v", occ)
	}
	// Ошибки параметров.
	if rr := do(t, h, "GET", "/api/occupancy?start=2026-07-01&end=2026-07-02", "", ""); rr.Code != 400 {
		t.Fatalf("no players: expected 400, got %d", rr.Code)
	}
	if rr := do(t, h, "GET", "/api/occupancy?players=p1&start=2026-07-05&end=2026-07-01", "", ""); rr.Code != 400 {
		t.Fatalf("end<start: expected 400, got %d", rr.Code)
	}
}
