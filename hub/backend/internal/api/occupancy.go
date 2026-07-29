package api

import (
	"net/http"
	"strings"
)

// slotBooking — кто держит позицию в конкретный день (посуточная модель).
type slotBooking struct {
	SlotPos     int    `json:"slotPos"`
	Date        string `json:"date"` // YYYY-MM-DD
	CampaignID  string `json:"campaignId"`
	PartnerID   string `json:"partnerId"`
	PartnerName string `json:"partnerName"`
}

// playerOccupancy — занятость рекламного блока одного экрана на период.
type playerOccupancy struct {
	PlayerID string        `json:"playerId"`
	Name     string        `json:"name"`
	AdSlots  int           `json:"adSlots"`
	Occupied []slotBooking `json:"occupied"`
}

// occupancy — GET /api/occupancy?players=p1,p2&start=&end=[&exclude=cmp]:
// брони позиций scheduled/active кампаний, пересекающиеся с периодом, по
// каждому запрошенному экрану (матрица планнера, spec_6 §9.2). exclude —
// редактируемая кампания (её собственные брони не считаются занятостью).
func (s *server) occupancy(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	var players []string
	for _, p := range strings.Split(q.Get("players"), ",") {
		if p = strings.TrimSpace(p); p != "" {
			players = append(players, p)
		}
	}
	if len(players) == 0 {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "players required (comma-separated ids)", nil)
		return
	}
	start, end := q.Get("start"), q.Get("end")
	if _, err := parseDate(start); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid start (want YYYY-MM-DD)", nil)
		return
	}
	if _, err := parseDate(end); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid end (want YYYY-MM-DD)", nil)
		return
	}
	if end < start {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "end before start", nil)
		return
	}

	bookings, err := sc.BookingsForPlayers(players, q.Get("exclude"), start, end)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "load bookings failed: "+err.Error())
		return
	}
	byPlayer := map[string][]slotBooking{}
	for _, b := range bookings {
		byPlayer[b.PlayerID] = append(byPlayer[b.PlayerID], slotBooking{
			SlotPos: b.SlotPos, Date: b.Day, CampaignID: b.CampaignID,
			PartnerID: b.PartnerID, PartnerName: b.PartnerName,
		})
	}

	out := make([]playerOccupancy, 0, len(players))
	for _, pid := range players {
		po := playerOccupancy{PlayerID: pid, Occupied: byPlayer[pid]}
		if po.Occupied == nil {
			po.Occupied = []slotBooking{}
		}
		if p, err := sc.GetPlayer(pid); err == nil {
			po.Name = p.Name
			po.AdSlots = p.AdSlots
		}
		if po.AdSlots <= 0 {
			po.AdSlots = 14
		}
		out = append(out, po)
	}
	writeJSON(w, http.StatusOK, out)
}
