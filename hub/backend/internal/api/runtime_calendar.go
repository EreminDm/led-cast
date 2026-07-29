package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"ledcasthub/internal/model"
)

// Состояния слота в модалке (spec_11 §5.2, зеркало spec_10 §3). unknown — плеер ещё
// не репортил, hub не знает готовность.
const (
	rtcFree        = "free"
	rtcReady       = "ready"
	rtcDownloading = "downloading"
	rtcVerifying   = "verifying" // байты есть, идёт проверка/ингест
	rtcPending     = "pending"
	rtcFailed      = "failed"
	rtcUnknown     = "unknown"
)

type rtCalResp struct {
	PlayerID        string     `json:"playerId"`
	Reported        bool       `json:"reported"` // был ли хоть один отчёт
	Online          bool       `json:"online"`
	ReportedAt      string     `json:"reportedAt,omitempty"`
	AgeSec          int        `json:"ageSec"`
	AppliedRevision string     `json:"appliedRevision,omitempty"`
	PlanRevision    string     `json:"planRevision,omitempty"`
	PlanStale       bool       `json:"planStale"` // плеер на старом плане (applied ≠ текущей ревизии)
	Timezone        string     `json:"timezone,omitempty"`
	Today           string     `json:"today"`
	Media           rtCalMedia `json:"media"`
	Days            []rtCalDay `json:"days"`
}

type rtCalMedia struct {
	Ready      int     `json:"ready"`
	Total      int     `json:"total"`
	BytesReady int64   `json:"bytesReady"`
	BytesTotal int64   `json:"bytesTotal"`
	Percent    float64 `json:"percent"`
}

type rtCalDay struct {
	Date     string      `json:"date"`
	IsToday  bool        `json:"isToday"`
	Capacity int         `json:"capacity"`
	Filled   int         `json:"filled"`
	Slots    []rtCalSlot `json:"slots"`
}

type rtCalSlot struct {
	Pos     int           `json:"pos"`
	State   string        `json:"state"`
	Percent float64       `json:"percent,omitempty"`
	Content *rtCalContent `json:"content,omitempty"`
}

type rtCalContent struct {
	AssetSha       string `json:"assetSha"`
	Name           string `json:"name"`
	Kind           string `json:"kind"`
	SizeBytes      int64  `json:"sizeBytes"`
	DurSec         int    `json:"durSec"`
	CreativeID     string `json:"creativeId,omitempty"`
	PartnerID      string `json:"partnerId,omitempty"`
	ContractSlotID string `json:"contractSlotId,omitempty"`
	HasOverlay     bool   `json:"hasOverlay,omitempty"`
}

// getPlayerRuntimeCalendar — GET /api/players/{id}/runtime/calendar (spec_11 §5.2):
// недельный план экрана (CompileBundle — план у hub) + статусы слотов из последнего
// отчёта плеера (notReady). Зеркало /api/plan/week плеера, собранное на hub.
func (s *server) getPlayerRuntimeCalendar(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	if _, err := sc.GetPlayer(id); err != nil {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "player not found", nil)
		return
	}
	cfg, err := s.d.Store.GetSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "settings failed")
		return
	}
	today := s.d.Clock.Today()
	bundle, err := sc.CompileBundle(id, today, cfg.PlanHorizonDays, cfg.PublicBaseURL)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "compile plan failed: "+err.Error())
		return
	}
	rt, hasRT, _ := sc.GetRuntime(id)
	nr := parseNotReady(rt.MediaDetail)

	resp := rtCalResp{
		PlayerID:        id,
		Reported:        hasRT,
		Today:           today,
		Timezone:        cfg.TZ,
		PlanRevision:    bundle.Revision,
		AppliedRevision: rt.AppliedRevision,
		Days:            []rtCalDay{},
	}
	if hasRT {
		age := s.d.Clock.Now().UTC().Sub(rt.ReportedAt)
		resp.Online = age <= s.pullOffline()
		resp.AgeSec = int(age.Seconds())
		resp.ReportedAt = rt.ReportedAt.UTC().Format(time.RFC3339)
		resp.PlanStale = rt.AppliedRevision != "" && rt.AppliedRevision != bundle.Revision
		bp := 0.0
		if rt.MediaBytesTotal > 0 {
			bp = float64(int(float64(rt.MediaBytesReady)/float64(rt.MediaBytesTotal)*1000+0.5)) / 10
		}
		if rt.MediaReady < rt.MediaTotal && bp > 99 {
			bp = 99 // байты почти все, но не всё готово (идёт обработка) — не 100%
		}
		resp.Media = rtCalMedia{
			Ready: rt.MediaReady, Total: rt.MediaTotal,
			BytesReady: rt.MediaBytesReady, BytesTotal: rt.MediaBytesTotal, Percent: bp,
		}
	}

	media := make(map[string]model.PlanMedia, len(bundle.Media))
	for _, m := range bundle.Media {
		media[m.SHA256] = m
	}
	for _, d := range bundle.Days {
		day := rtCalDay{Date: d.Date, IsToday: d.Date == today, Capacity: d.Playlist.AdSlots, Slots: []rtCalSlot{}}
		byPos, slots := placeSlots(d.Playlist.Items, d.Playlist.AdSlots)
		for pos := 1; pos <= slots; pos++ {
			it, filled := byPos[pos]
			if !filled {
				day.Slots = append(day.Slots, rtCalSlot{Pos: pos, State: rtcFree})
				continue
			}
			day.Filled++
			st, pctv := calSlotState(it.AssetSha, it.OverlaySha, hasRT, nr)
			m := media[it.AssetSha]
			day.Slots = append(day.Slots, rtCalSlot{
				Pos: pos, State: st, Percent: pctv,
				Content: &rtCalContent{
					AssetSha: it.AssetSha, Name: m.Name, Kind: m.Kind, SizeBytes: m.Size, DurSec: m.DurSec,
					CreativeID: it.CreativeID, PartnerID: it.PartnerID, ContractSlotID: it.ContractSlotID,
					HasOverlay: it.OverlaySha != "",
				},
			})
		}
		resp.Days = append(resp.Days, day)
	}
	writeJSON(w, http.StatusOK, resp)
}

type nrEntry struct {
	State   string
	Percent float64
}

// parseNotReady разбирает сырой JSON notReady[] из отчёта (spec_11 §3) в карту sha→
// состояние. Ошибка/пусто → пустая карта (всё в плане считается ready).
func parseNotReady(js string) map[string]nrEntry {
	out := map[string]nrEntry{}
	if js == "" {
		return out
	}
	var arr []struct {
		SHA     string  `json:"sha"`
		State   string  `json:"state"`
		Percent float64 `json:"percent"`
	}
	if json.Unmarshal([]byte(js), &arr) == nil {
		for _, a := range arr {
			out[a.SHA] = nrEntry{State: a.State, Percent: a.Percent}
		}
	}
	return out
}

// calSlotState — состояние слота по отчёту: не репортил → unknown; sha в notReady →
// его состояние; иначе ready. Оверлей учитывается как «худший» из двух.
func calSlotState(assetSha, overlaySha string, hasRT bool, nr map[string]nrEntry) (string, float64) {
	if !hasRT {
		return rtcUnknown, 0
	}
	st, pctv := calAssetState(assetSha, nr)
	if overlaySha != "" {
		os, op := calAssetState(overlaySha, nr)
		st, pctv = worseSlot(st, pctv, os, op)
	}
	return st, pctv
}

func calAssetState(sha string, nr map[string]nrEntry) (string, float64) {
	if e, bad := nr[sha]; bad {
		st := e.State
		switch st {
		case rtcDownloading, rtcFailed, rtcPending, rtcVerifying:
			// известное состояние из отчёта
		default:
			st = rtcPending
		}
		return st, e.Percent
	}
	return rtcReady, 0
}

func worseSlot(aState string, aPct float64, bState string, bPct float64) (string, float64) {
	rank := map[string]int{rtcReady: 0, rtcVerifying: 1, rtcDownloading: 2, rtcPending: 3, rtcFailed: 4}
	if rank[bState] > rank[aState] {
		return bState, bPct
	}
	if aState == rtcDownloading && bState == rtcDownloading && bPct < aPct {
		return aState, bPct
	}
	return aState, aPct
}

// placeSlots раскладывает items плана по позициям 1..capacity через slotPos (зеркало
// плеерного placeItems). Возвращает карту pos→item и эффективную ёмкость (при
// capacity==0 — плоский список по порядку).
func placeSlots(items []model.PlanItem, capacity int) (map[int]model.PlanItem, int) {
	byPos := make(map[int]model.PlanItem, len(items))
	var leftover []model.PlanItem
	for _, it := range items {
		if capacity > 0 && it.SlotPos >= 1 && it.SlotPos <= capacity {
			byPos[it.SlotPos] = it
		} else {
			leftover = append(leftover, it)
		}
	}
	if capacity <= 0 {
		for i, it := range items {
			byPos[i+1] = it
		}
		return byPos, len(items)
	}
	pos := 1
	for _, it := range leftover {
		for pos <= capacity {
			if _, taken := byPos[pos]; !taken {
				break
			}
			pos++
		}
		if pos > capacity {
			break
		}
		byPos[pos] = it
		pos++
	}
	return byPos, capacity
}
