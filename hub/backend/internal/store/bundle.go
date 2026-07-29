package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"ledcasthub/internal/model"
)

// CompileBundle собирает план плеера на горизонт `[from .. from+horizonDays-1]`
// (spec_7.2 §4). Для каждого дня переиспользует CompilePlaylist, заменяет hub-id
// ассетов на контент-адрес (sha256), собирает дедуплицированный манифест медиа и
// считает стабильную revision (§4.2). Пустые дни включаются (items: []).
//
// serverTime/generatedAt заполняет вызывающий (у него hubclock) — в revision они
// не входят. publicBaseURL пуст → в манифесте только относительный path.
func (s *Store) compileBundle(tenant, playerID, from string, horizonDays int, publicBaseURL string) (model.PlanBundle, error) {
	if horizonDays < 1 {
		horizonDays = model.DefaultPlanHorizonDays
	}
	start, err := time.Parse("2006-01-02", from)
	if err != nil {
		return model.PlanBundle{}, err
	}
	baseURL := strings.TrimRight(strings.TrimSpace(publicBaseURL), "/")

	// Конфиг плеера — источник ёмкости слотов (spec_10) и разрешения экрана (spec_8).
	// Ошибка/нет плеера → adSlots=0 (плеер деградирует до плоского списка без сетки).
	pconf, pconfErr := s.getPlayer(tenant, playerID)
	adSlots := 0
	if pconfErr == nil {
		adSlots = pconf.AdSlots
	}

	// Таймзона экрана для time_of_day-виджета (spec_15 §6): своя у экрана (pconf.Timezone)
	// либо TZ парка (settings). Штампуется в план — плеер оценивает окна в ней, не
	// завися от часового пояса устройства. Пусто → плеер берёт свою локаль.
	screenTZ := strings.TrimSpace(pconf.Timezone)
	if screenTZ == "" {
		if st, err := s.GetSettings(); err == nil {
			screenTZ = st.TZ
		}
	}

	bundle := model.PlanBundle{
		PlayerID:    playerID,
		HorizonDays: horizonDays,
		Days:        make([]model.PlanDay, 0, horizonDays),
		Media:       []model.PlanMedia{},
	}

	// Кэш hub-ассетов на весь бандл: nil = ассета нет в медиатеке.
	assetCache := map[string]*model.Asset{}
	resolve := func(hubAssetID string) *model.Asset {
		if hubAssetID == "" {
			return nil
		}
		if a, ok := assetCache[hubAssetID]; ok {
			return a
		}
		a, err := s.getAsset(tenant, hubAssetID)
		if err != nil {
			assetCache[hubAssetID] = nil
			return nil
		}
		assetCache[hubAssetID] = &a
		return &a
	}

	// Манифест: одна запись на уникальный sha за весь горизонт.
	mediaSeen := map[string]bool{}
	addMedia := func(a *model.Asset) {
		if a == nil || a.SHA256 == "" || mediaSeen[a.SHA256] {
			return
		}
		mediaSeen[a.SHA256] = true
		m := model.PlanMedia{
			SHA256: a.SHA256, Size: a.Size, Kind: a.Kind, Name: a.Name,
			Path: a.Path, DurSec: a.DurSec, Width: a.Width, Height: a.Height,
		}
		if baseURL != "" {
			m.URL = baseURL + "/media/" + a.Path
		}
		bundle.Media = append(bundle.Media, m)
	}

	// resolveShas переводит hub asset IDs версий в sha256 (порядок ротации §5) и
	// добавляет их в манифест окна (spec_13 §8.2); отсутствующие в медиатеке пропускает.
	resolveShas := func(hubIDs []string) []string {
		if len(hubIDs) == 0 {
			return nil
		}
		out := make([]string, 0, len(hubIDs))
		for _, id := range hubIDs {
			if a := resolve(id); a != nil && a.SHA256 != "" {
				out = append(out, a.SHA256)
				addMedia(a)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	// resolveWidget переводит виджет версии (hub asset IDs в слотах) в контент-адресный
	// (spec_15 §5): ассеты окон → sha + добавление в манифест окна; окно с недоступным
	// ассетом выпадает (плеер в это время играет базу версии). Виджет без доступных
	// окон → nil (версия остаётся обычной).
	resolveWidget := func(w *model.Widget) *model.PlanWidget {
		if w == nil {
			return nil
		}
		switch w.Type {
		case model.WidgetTimeOfDay:
			if w.TimeOfDay == nil {
				return nil
			}
			var slots []model.PlanTimeSlot
			for _, s := range w.TimeOfDay.Slots {
				a := resolve(s.AssetID)
				if a == nil || a.SHA256 == "" {
					continue
				}
				addMedia(a)
				slots = append(slots, model.PlanTimeSlot{
					FromMin: s.FromMin, ToMin: s.ToMin, AssetSha: a.SHA256, Label: s.Label,
				})
			}
			if len(slots) == 0 {
				return nil
			}
			return &model.PlanWidget{Type: w.Type, TimeOfDay: &model.PlanTimeOfDayWidget{TZ: screenTZ, Slots: slots}}
		case model.WidgetTemperature:
			if w.Temperature == nil {
				return nil
			}
			var ths []model.PlanTempThreshold
			for _, t := range w.Temperature.Thresholds {
				a := resolve(t.AssetID)
				if a == nil || a.SHA256 == "" {
					continue
				}
				addMedia(a)
				ths = append(ths, model.PlanTempThreshold{AtOrAboveC: t.AtOrAboveC, AssetSha: a.SHA256, Label: t.Label})
			}
			if len(ths) == 0 {
				return nil
			}
			return &model.PlanWidget{Type: w.Type, Temperature: &model.PlanTemperatureWidget{
				CitySource:    w.Temperature.CitySource,
				FixedCity:     w.Temperature.FixedCity,
				Thresholds:    ths,
				StaleAfterMin: w.Temperature.EffectiveStaleAfterMin(),
				HysteresisC:   w.Temperature.HysteresisC,
			}}
		default:
			return nil // неизвестный/неподдержанный тип в план не попадает
		}
	}
	// resolveBaseVersions переводит версии базы в контент-адресные (spec_13 §8.2,
	// spec_15 §5): assetId→sha + добавление в манифест; версии без доступного sha
	// выпадают (фолбэк по подмножеству §9.5).
	resolveBaseVersions := func(vs []model.CompiledBaseVersion) []model.PlanBaseVersion {
		if len(vs) == 0 {
			return nil
		}
		out := make([]model.PlanBaseVersion, 0, len(vs))
		for _, v := range vs {
			a := resolve(v.AssetID)
			if a == nil || a.SHA256 == "" {
				continue
			}
			addMedia(a)
			out = append(out, model.PlanBaseVersion{AssetSha: a.SHA256, Widget: resolveWidget(v.Widget)})
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	// resolveAlpha переводит скомпилированные альфа-слои в контент-адресные
	// (версии по sha); слои без единой доступной версии выпадают (spec_13 §9.5).
	resolveAlpha := func(layers []model.CompiledAlpha) []model.PlanAlpha {
		if len(layers) == 0 {
			return nil
		}
		out := make([]model.PlanAlpha, 0, len(layers))
		for _, l := range layers {
			shas := resolveShas(l.Versions)
			if len(shas) == 0 {
				continue
			}
			out = append(out, model.PlanAlpha{Placement: l.Placement, Regions: l.Regions, Versions: shas})
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}

	for i := 0; i < horizonDays; i++ {
		date := start.AddDate(0, 0, i).Format("2006-01-02")
		pl, err := s.compilePlaylist(tenant, playerID, date)
		if err != nil {
			return model.PlanBundle{}, err
		}
		day := model.PlanDay{
			Date:     date,
			Playlist: model.PlanPlaylist{ID: pl.ID, Loop: pl.Loop, AdSlots: adSlots, Items: []model.PlanItem{}},
		}
		for _, it := range pl.Items {
			asset := resolve(it.AssetID)
			if asset == nil {
				continue // ассет пропал из медиатеки — слот в план не попадает
			}
			pi := model.PlanItem{
				AssetSha:       asset.SHA256,
				OverlayTarget:  it.OverlayTarget,
				DurSec:         it.DurSec,
				Fit:            it.Fit,
				CreativeID:     it.CreativeID,
				PartnerID:      it.PartnerID,
				ContractSlotID: it.ContractSlotID,
				SlotPos:        it.SlotPos,
			}
			addMedia(asset)
			if it.Overlay != "" {
				if ov := resolve(it.Overlay); ov != nil {
					pi.OverlaySha = ov.SHA256
					addMedia(ov)
				}
			}
			// v2 (spec_13 §8): версии базы + альфа-слои по sha; все sha уходят в
			// манифест окна (§8.2). Legacy assetSha/overlaySha выше — зеркало (§8.3).
			pi.BaseVersions = resolveBaseVersions(it.BaseVersions)
			pi.Alpha = resolveAlpha(it.Alpha)
			day.Playlist.Items = append(day.Playlist.Items, pi)
		}
		bundle.Days = append(bundle.Days, day)
	}

	// Стабильный порядок манифеста — по sha, независимо от порядка встречи по дням.
	sort.Slice(bundle.Media, func(i, j int) bool { return bundle.Media[i].SHA256 < bundle.Media[j].SHA256 })

	// Экран (spec_8): если у плеера задано разрешение — кладём его в бандл (плеер
	// построит композицию). Нет плеера/размера → screen остаётся nil (дефолт-режим).
	if pconfErr == nil && pconf.Width > 0 && pconf.Height > 0 {
		bundle.Screen = &model.PlanScreen{W: pconf.Width, H: pconf.Height, Orientation: pconf.Orientation, Blocks: pconf.Blocks}
	}

	rev, err := planRevision(bundle)
	if err != nil {
		return model.PlanBundle{}, err
	}
	bundle.Revision = rev
	return bundle, nil
}

// planRevision — sha256 канонического JSON контента плана (spec_7.2 §4.2): только
// days/media/horizonDays, без serverTime/generatedAt (иначе менялся бы каждый
// запрос). Тот же идентификатор уходит в nudge (7.3).
func planRevision(b model.PlanBundle) (string, error) {
	payload := struct {
		Days        []model.PlanDay   `json:"days"`
		Media       []model.PlanMedia `json:"media"`
		HorizonDays int               `json:"horizonDays"`
		Screen      *model.PlanScreen `json:"screen,omitempty"`
	}{b.Days, b.Media, b.HorizonDays, b.Screen}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
