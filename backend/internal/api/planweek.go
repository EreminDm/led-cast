package api

import (
	"net/http"

	"ledcast/internal/hubagent"
	"ledcast/internal/model"
	"ledcast/internal/transfer"
)

// planweek — сводка недельного плана плеера со статусом загрузки каждого слота
// (spec_10 §5). Данные локальные: план из hub-агента (CurrentPlan), готовность —
// из карты hub_assets (как ResolveSlot, 7.5), прогресс — из активных передач
// (spec_3) по SHA256. Push/одиночный режим (нет агента) → available:false.

// Состояния слота (spec_10 §3).
const (
	slotFree        = "free"        // позиция без слота
	slotReady       = "ready"       // ассеты скачаны и в медиатеке
	slotDownloading = "downloading" // идёт докачка байтов (проценты)
	slotVerifying   = "verifying"   // байты получены, идёт проверка sha/ингест (ffmpeg)
	slotPending     = "pending"     // нужен, но не готов и передачи нет (очередь)
	slotFailed      = "failed"      // передача упала (ретраится бэкоффом)
)

type planWeekResp struct {
	Available     bool          `json:"available"`
	Timezone      string        `json:"timezone,omitempty"`
	Today         string        `json:"today,omitempty"`
	Revision      string        `json:"revision,omitempty"`
	GeneratedAt   string        `json:"generatedAt,omitempty"`
	Media         planWeekMedia `json:"media"`
	DiskFreeBytes int64         `json:"diskFreeBytes,omitempty"` // свободно на ФС медиатеки (spec_10 §9-I3)
	Days          []planWeekDay `json:"days"`
}

type planWeekMedia struct {
	Ready      int     `json:"ready"`      // готовых уникальных файлов
	Total      int     `json:"total"`      // всего уникальных файлов окна
	BytesReady int64   `json:"bytesReady"` // скачано байт (готовые + принятое активных передач)
	BytesTotal int64   `json:"bytesTotal"` // всего байт окна
	Percent    float64 `json:"percent"`    // байтовый прогресс
}

type planWeekDay struct {
	Date     string         `json:"date"`
	IsToday  bool           `json:"isToday"`
	OnAir    bool           `json:"onAir"`
	DayReady bool           `json:"dayReady"` // все занятые слоты готовы (гейт активации 7.6)
	Capacity int            `json:"capacity"` // ёмкость (adSlots); 0 → сетка неизвестна (старый бандл)
	Filled   int            `json:"filled"`
	Slots    []planWeekSlot `json:"slots"`
}

type planWeekSlot struct {
	Pos     int              `json:"pos"`
	State   string           `json:"state"`
	Percent float64          `json:"percent,omitempty"`
	Content *planWeekContent `json:"content,omitempty"`
}

type planWeekContent struct {
	AssetSha       string           `json:"assetSha"`
	Name           string           `json:"name"`
	Kind           string           `json:"kind"`
	SizeBytes      int64            `json:"sizeBytes"`
	DurSec         int              `json:"durSec"`
	Width          int              `json:"width"`
	Height         int              `json:"height"`
	CreativeID     string           `json:"creativeId,omitempty"`
	PartnerID      string           `json:"partnerId,omitempty"`
	ContractSlotID string           `json:"contractSlotId,omitempty"`
	Overlay        *planWeekOverlay `json:"overlay,omitempty"`
}

type planWeekOverlay struct {
	AssetSha string  `json:"assetSha"`
	Name     string  `json:"name"`
	State    string  `json:"state"`
	Percent  float64 `json:"percent,omitempty"`
}

func (s *server) getPlanWeek(w http.ResponseWriter, _ *http.Request) {
	if s.d.Plan == nil {
		writeJSON(w, http.StatusOK, planWeekResp{Available: false}) // push/одиночный режим
		return
	}
	plan, ok := s.d.Plan.CurrentPlan()
	tz := ""
	if s.d.HubClock != nil {
		tz = s.d.HubClock.HubTZ()
	}
	resp := planWeekResp{Available: true, Timezone: tz, Today: s.d.Plan.HubToday()}
	if s.d.MediaDir != "" {
		if free, ferr := transfer.FreeBytes(s.d.MediaDir); ferr == nil {
			resp.DiskFreeBytes = free
		}
	}
	if !ok {
		resp.Days = []planWeekDay{} // агент есть, план ещё не забран
		writeJSON(w, http.StatusOK, resp)
		return
	}
	resp.Revision, resp.GeneratedAt = plan.Revision, plan.GeneratedAt

	media := mediaIndex(plan)          // sha → манифест
	tx := s.transfersBySha()           // sha → активная/последняя передача
	ready := map[string]bool{}         // мемо готовности по sha
	isReady := func(sha string) bool { // как ResolveSlot (7.5), с кэшем
		if sha == "" {
			return true
		}
		if v, seen := ready[sha]; seen {
			return v
		}
		v := s.assetReady(sha)
		ready[sha] = v
		return v
	}

	// Агрегат по окну (байтовый прогресс) — по уникальным sha манифеста.
	var mediaAgg planWeekMedia
	for _, m := range plan.Media {
		mediaAgg.Total++
		mediaAgg.BytesTotal += m.Size
		if isReady(m.SHA256) {
			mediaAgg.Ready++
			mediaAgg.BytesReady += m.Size
		} else if t, in := tx[m.SHA256]; in && t.Received > 0 {
			mediaAgg.BytesReady += minInt64(t.Received, m.Size)
		}
	}
	mediaAgg.Percent = pct(mediaAgg.BytesReady, mediaAgg.BytesTotal)
	if mediaAgg.Ready < mediaAgg.Total && mediaAgg.Percent > 99 {
		mediaAgg.Percent = 99 // байты почти все, но не всё готово (идёт обработка) — не 100%
	}
	resp.Media = mediaAgg

	for _, d := range plan.Days {
		day := planWeekDay{
			Date:     d.Date,
			IsToday:  d.Date == resp.Today,
			Capacity: d.Playlist.AdSlots,
			DayReady: true,
			Slots:    []planWeekSlot{},
		}
		day.OnAir = day.IsToday // MVP: играет план текущего дня hub (точный «active» — позже)

		byPos, seq := placeItems(d.Playlist.Items, day.Capacity)
		capacity := day.Capacity
		if capacity <= 0 { // старый бандл без ёмкости → плоский список занятых
			capacity = len(seq)
		}
		for pos := 1; pos <= capacity; pos++ {
			it, filled := byPos[pos]
			if !filled {
				day.Slots = append(day.Slots, planWeekSlot{Pos: pos, State: slotFree})
				continue
			}
			day.Filled++
			slot := s.buildSlot(pos, it, media, tx, isReady)
			if slot.State != slotReady {
				day.DayReady = false
			}
			day.Slots = append(day.Slots, slot)
		}
		if day.Filled == 0 {
			day.DayReady = false // пустой день не «готов» (нечего играть)
		}
		resp.Days = append(resp.Days, day)
	}
	writeJSON(w, http.StatusOK, resp)
}

// syncNow — POST /api/plan/sync (spec_10): форс-реконсиляция media-sync (докачать
// недостающее / ретрай упавших) вместо ожидания поллинга или суточного тика.
func (s *server) syncNow(w http.ResponseWriter, _ *http.Request) {
	if s.d.Syncer == nil {
		writeError(w, http.StatusServiceUnavailable, "media-sync недоступен (push/одиночный режим)")
		return
	}
	s.d.Syncer.Kick()
	writeJSON(w, http.StatusOK, map[string]string{"status": "kicked"})
}

// buildSlot собирает занятый слот: контент из манифеста + состояние по готовности/
// передаче основного ассета и оверлея (слот ready только если готовы оба).
func (s *server) buildSlot(pos int, it hubagent.PlanItem, media map[string]hubagent.PlanMedia, tx map[string]model.Transfer, isReady func(string) bool) planWeekSlot {
	m := media[it.AssetSha]
	c := &planWeekContent{
		AssetSha: it.AssetSha, Name: m.Name, Kind: m.Kind, SizeBytes: m.Size,
		DurSec: m.DurSec, Width: m.Width, Height: m.Height,
		CreativeID: it.CreativeID, PartnerID: it.PartnerID, ContractSlotID: it.ContractSlotID,
	}
	state, pctv := assetState(it.AssetSha, isReady, tx)
	if it.OverlaySha != "" {
		om := media[it.OverlaySha]
		oState, oPct := assetState(it.OverlaySha, isReady, tx)
		c.Overlay = &planWeekOverlay{AssetSha: it.OverlaySha, Name: om.Name, State: oState, Percent: oPct}
		state, pctv = worseState(state, pctv, oState, oPct) // слот = худшее из двух
	}
	return planWeekSlot{Pos: pos, State: state, Percent: pctv, Content: c}
}

// assetState — состояние одного ассета: ready (карта hub_assets) → иначе по передаче
// (downloading %/failed/pending).
func assetState(sha string, isReady func(string) bool, tx map[string]model.Transfer) (string, float64) {
	if isReady(sha) {
		return slotReady, 0
	}
	if t, ok := tx[sha]; ok {
		switch t.Status {
		case model.TransferFailed:
			return slotFailed, 0
		case model.TransferVerifying, model.TransferIngesting:
			return slotVerifying, 0 // байты есть, идёт проверка/ингест — не «downloading 100%»
		case model.TransferDownloading:
			if t.Size > 0 && t.Received >= t.Size {
				return slotVerifying, 0 // все байты получены, финализация
			}
			return slotDownloading, pct(t.Received, t.Size)
		}
	}
	return slotPending, 0 // нужен, но не готов и активной передачи нет
}

// worseState выбирает «худшее» состояние пары (для слота с оверлеем): failed >
// pending > downloading > ready. Процент — от загружающегося.
func worseState(aState string, aPct float64, bState string, bPct float64) (string, float64) {
	rank := map[string]int{slotReady: 0, slotVerifying: 1, slotDownloading: 2, slotPending: 3, slotFailed: 4}
	if rank[bState] > rank[aState] {
		aState, aPct = bState, bPct
	}
	if aState == slotDownloading {
		return aState, minFloat(aPct, bPct) // консервативно — минимум прогресса
	}
	return aState, 0
}

// placeItems раскладывает items по позициям 1..capacity через slotPos. Возвращает
// карту pos→item и последовательный список (для фолбэка без ёмкости). Элементы с
// slotPos вне 1..capacity (или ==0, старый бандл) добираются в свободные позиции.
func placeItems(items []hubagent.PlanItem, capacity int) (map[int]hubagent.PlanItem, []hubagent.PlanItem) {
	byPos := make(map[int]hubagent.PlanItem, len(items))
	seq := make([]hubagent.PlanItem, 0, len(items))
	var leftover []hubagent.PlanItem
	for _, it := range items {
		seq = append(seq, it)
		if capacity > 0 && it.SlotPos >= 1 && it.SlotPos <= capacity {
			byPos[it.SlotPos] = it
		} else {
			leftover = append(leftover, it)
		}
	}
	if capacity <= 0 { // нет сетки → плоский список: позиция = порядок
		for i, it := range seq {
			byPos[i+1] = it
		}
		return byPos, seq
	}
	pos := 1 // добить безпозиционные в первые свободные ячейки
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
	return byPos, seq
}

// assetReady — sha готов: есть в карте hub_assets и локальный ассет существует
// (зеркалит mediasync.ResolveSlot, 7.5). Пустой sha (нет оверлея) → «готов».
func (s *server) assetReady(sha string) bool {
	if sha == "" {
		return true
	}
	id, ok, err := s.d.Store.HubAssetID(sha)
	if err != nil || !ok {
		return false
	}
	if _, e := s.d.Store.GetAsset(id); e != nil {
		return false
	}
	return true
}

// transfersBySha индексирует передачи по SHA256; при нескольких на один sha
// предпочитает активную (идёт/верификация/ингест), иначе последнюю встреченную.
func (s *server) transfersBySha() map[string]model.Transfer {
	out := map[string]model.Transfer{}
	ts, err := s.d.Store.ListTransfers()
	if err != nil {
		return out
	}
	active := func(st string) bool {
		return st == model.TransferDownloading || st == model.TransferVerifying || st == model.TransferIngesting
	}
	for _, t := range ts {
		if t.SHA256 == "" {
			continue
		}
		cur, ok := out[t.SHA256]
		if !ok || (active(t.Status) && !active(cur.Status)) {
			out[t.SHA256] = t
		}
	}
	return out
}

func mediaIndex(p hubagent.Plan) map[string]hubagent.PlanMedia {
	out := make(map[string]hubagent.PlanMedia, len(p.Media))
	for _, m := range p.Media {
		out[m.SHA256] = m
	}
	return out
}

func pct(received, size int64) float64 {
	if size <= 0 {
		return 0
	}
	return round1(float64(received) / float64(size) * 100)
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
