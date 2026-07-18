package model

import "testing"

// tod — хелпер: версия с time_of_day-виджетом из окон.
func todWidget(slots ...TimeSlot) *Widget {
	return &Widget{Type: WidgetTimeOfDay, TimeOfDay: &TimeOfDayWidget{Slots: slots}}
}

// TestValidateWidget — spec_15 §3: валидация окон time_of_day.
func TestValidateWidget(t *testing.T) {
	base := func(w *Widget) *Creative {
		return &Creative{Base: []CreativeVersion{{AssetID: "base", Widget: w}}}
	}
	cases := []struct {
		name   string
		cr     *Creative
		wantOK bool
	}{
		{"no widget ok", base(nil), true},
		{"morning+day ok", base(todWidget(
			TimeSlot{FromMin: 360, ToMin: 720, AssetID: "r1"},
			TimeSlot{FromMin: 720, ToMin: 1080, AssetID: "r2"}, // 12:00 стык — не пересечение ([from,to))
		)), true},
		{"overnight ok", base(todWidget(
			TimeSlot{FromMin: 1320, ToMin: 360, AssetID: "night"}, // 22:00–06:00 через полночь
			TimeSlot{FromMin: 600, ToMin: 720, AssetID: "day"},
		)), true},
		{"overlap fails", base(todWidget(
			TimeSlot{FromMin: 360, ToMin: 720, AssetID: "r1"},
			TimeSlot{FromMin: 700, ToMin: 800, AssetID: "r2"},
		)), false},
		{"overnight overlaps morning", base(todWidget(
			TimeSlot{FromMin: 1320, ToMin: 400, AssetID: "night"}, // …до 06:40
			TimeSlot{FromMin: 360, ToMin: 720, AssetID: "day"},    // с 06:00 — пересечение 06:00..06:40
		)), false},
		{"empty slots fails", base(todWidget()), false},
		{"empty assetid fails", base(todWidget(
			TimeSlot{FromMin: 360, ToMin: 720, AssetID: ""},
		)), false},
		{"from==to fails", base(todWidget(
			TimeSlot{FromMin: 600, ToMin: 600, AssetID: "r"},
		)), false},
		{"out of range fails", base(todWidget(
			TimeSlot{FromMin: 0, ToMin: 1440, AssetID: "r"}, // 1440 вне [0,1440)
		)), false},
		{"unknown type fails", base(&Widget{Type: "temperature"}), false},
	}
	for _, c := range cases {
		if got := ValidateCreative(c.cr); (got == "") != c.wantOK {
			t.Errorf("%s: ValidateCreative=%q wantOK=%v", c.name, got, c.wantOK)
		}
	}
}

// TestValidateWidgetMaxSlots — превышение лимита окон (spec_15 §3, §10).
func TestValidateWidgetMaxSlots(t *testing.T) {
	var slots []TimeSlot
	for i := 0; i <= WidgetMaxTimeSlots; i++ { // на одно больше лимита
		slots = append(slots, TimeSlot{FromMin: i, ToMin: i + 1, AssetID: "r"})
	}
	cr := &Creative{Base: []CreativeVersion{{AssetID: "base", Widget: todWidget(slots...)}}}
	if ValidateCreative(cr) == "" {
		t.Fatalf("ожидали ошибку при %d окнах (лимит %d)", len(slots), WidgetMaxTimeSlots)
	}
}

// TestSelectAssetID — spec_15 §3: правило выбора ролика по локальному времени.
func TestSelectAssetID(t *testing.T) {
	w := &TimeOfDayWidget{Slots: []TimeSlot{
		{FromMin: 360, ToMin: 720, AssetID: "r1"},  // 06:00–12:00
		{FromMin: 720, ToMin: 1080, AssetID: "r2"}, // 12:00–18:00
	}}
	cases := []struct {
		min  int
		want string
	}{
		{300, ""},   // 05:00 — вне окон → база
		{360, "r1"}, // 06:00 — включительно
		{450, "r1"}, // 07:30
		{719, "r1"}, // 11:59
		{720, "r2"}, // 12:00 — конец первого окна исключён, начало второго
		{790, "r2"}, // 13:10
		{1080, ""},  // 18:00 — конец второго окна исключён → база
		{1140, ""},  // 19:00 → база
	}
	for _, c := range cases {
		if got := w.SelectAssetID(c.min); got != c.want {
			t.Errorf("SelectAssetID(%d)=%q want %q", c.min, got, c.want)
		}
	}
	if (*TimeOfDayWidget)(nil).SelectAssetID(500) != "" {
		t.Error("nil widget должен вернуть \"\"")
	}
}

// TestSelectAssetIDOvernight — окно через полночь (spec_15 §3).
func TestSelectAssetIDOvernight(t *testing.T) {
	w := &TimeOfDayWidget{Slots: []TimeSlot{
		{FromMin: 1320, ToMin: 360, AssetID: "night"}, // 22:00–06:00
	}}
	cases := []struct {
		min  int
		want string
	}{
		{1319, ""},      // 21:59 → база
		{1320, "night"}, // 22:00
		{1439, "night"}, // 23:59
		{0, "night"},    // 00:00
		{359, "night"},  // 05:59
		{360, ""},       // 06:00 → база
		{720, ""},       // 12:00 → база
	}
	for _, c := range cases {
		if got := w.SelectAssetID(c.min); got != c.want {
			t.Errorf("overnight SelectAssetID(%d)=%q want %q", c.min, got, c.want)
		}
	}
}

// TestCreativeAssetIDsWithWidget — spec_15 §4: ассеты окон виджета попадают в набор
// для гейта партнёра и доставки; дедуп сохраняется.
func TestCreativeAssetIDsWithWidget(t *testing.T) {
	cr := &Creative{Base: []CreativeVersion{
		{AssetID: "base_ru", Widget: todWidget(
			TimeSlot{FromMin: 360, ToMin: 720, AssetID: "morning_ru"},
			TimeSlot{FromMin: 720, ToMin: 1080, AssetID: "base_ru"}, // дубль базы
		)},
		{AssetID: "base_kz"},
	}}
	got := cr.CreativeAssetIDs()
	want := []string{"base_ru", "morning_ru", "base_kz"}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

// tempWidget — версия с температурным виджетом из порогов (citySource=screen).
func tempWidget(ths ...TempThreshold) *Widget {
	return &Widget{Type: WidgetTemperature, Temperature: &TemperatureWidget{CitySource: CitySourceScreen, Thresholds: ths}}
}

// TestValidateTemperature — spec_14 §3: валидация порогов температурного виджета.
func TestValidateTemperature(t *testing.T) {
	base := func(w *Widget) *Creative { return &Creative{Base: []CreativeVersion{{AssetID: "base", Widget: w}}} }
	cases := []struct {
		name   string
		cr     *Creative
		wantOK bool
	}{
		{"two thresholds ok", base(tempWidget(
			TempThreshold{AtOrAboveC: 20, AssetID: "r2"},
			TempThreshold{AtOrAboveC: 25, AssetID: "r3"},
		)), true},
		{"fixed needs city", base(&Widget{Type: WidgetTemperature, Temperature: &TemperatureWidget{
			CitySource: CitySourceFixed, Thresholds: []TempThreshold{{AtOrAboveC: 20, AssetID: "r"}},
		}}), false},
		{"fixed with city ok", base(&Widget{Type: WidgetTemperature, Temperature: &TemperatureWidget{
			CitySource: CitySourceFixed, FixedCity: "Алматы", Thresholds: []TempThreshold{{AtOrAboveC: 20, AssetID: "r"}},
		}}), true},
		{"bad citySource", base(&Widget{Type: WidgetTemperature, Temperature: &TemperatureWidget{
			CitySource: "gps", Thresholds: []TempThreshold{{AtOrAboveC: 20, AssetID: "r"}},
		}}), false},
		{"no thresholds", base(tempWidget()), false},
		{"not ascending", base(tempWidget(
			TempThreshold{AtOrAboveC: 25, AssetID: "a"},
			TempThreshold{AtOrAboveC: 20, AssetID: "b"},
		)), false},
		{"equal thresholds", base(tempWidget(
			TempThreshold{AtOrAboveC: 20, AssetID: "a"},
			TempThreshold{AtOrAboveC: 20, AssetID: "b"},
		)), false},
		{"empty assetid", base(tempWidget(TempThreshold{AtOrAboveC: 20, AssetID: ""})), false},
		{"too many", base(tempWidget(
			TempThreshold{AtOrAboveC: 1, AssetID: "a"}, TempThreshold{AtOrAboveC: 2, AssetID: "b"},
			TempThreshold{AtOrAboveC: 3, AssetID: "c"}, TempThreshold{AtOrAboveC: 4, AssetID: "d"},
			TempThreshold{AtOrAboveC: 5, AssetID: "e"}, TempThreshold{AtOrAboveC: 6, AssetID: "f"},
		)), false},
		{"negative hysteresis", base(&Widget{Type: WidgetTemperature, Temperature: &TemperatureWidget{
			CitySource: CitySourceScreen, HysteresisC: -1, Thresholds: []TempThreshold{{AtOrAboveC: 20, AssetID: "r"}},
		}}), false},
	}
	for _, c := range cases {
		if got := ValidateCreative(c.cr); (got == "") != c.wantOK {
			t.Errorf("%s: ValidateCreative=%q wantOK=%v", c.name, got, c.wantOK)
		}
	}
}

// TestSelectThreshold — spec_14 §3: выбор ролика по t° (максимальный порог ≤ t°).
func TestSelectThreshold(t *testing.T) {
	w := &TemperatureWidget{Thresholds: []TempThreshold{
		{AtOrAboveC: 20, AssetID: "r2"},
		{AtOrAboveC: 25, AssetID: "r3"},
	}}
	cases := []struct {
		temp float64
		want string
	}{
		{18, ""},   // ниже первого порога → база
		{20, "r2"}, // ровно порог включительно
		{22, "r2"},
		{25, "r3"}, // второй порог
		{30, "r3"},
	}
	for _, c := range cases {
		if got := w.SelectAssetID(c.temp); got != c.want {
			t.Errorf("SelectAssetID(%.0f)=%q want %q", c.temp, got, c.want)
		}
	}
	if (*TemperatureWidget)(nil).SelectAssetID(22) != "" {
		t.Error("nil widget → \"\"")
	}
	if got := (&TemperatureWidget{}).EffectiveStaleAfterMin(); got != DefaultStaleAfterMin {
		t.Errorf("EffectiveStaleAfterMin default = %d want %d", got, DefaultStaleAfterMin)
	}
	if got := (&TemperatureWidget{StaleAfterMin: 30}).EffectiveStaleAfterMin(); got != 30 {
		t.Errorf("EffectiveStaleAfterMin = %d want 30", got)
	}
}

// TestCreativeAssetIDsTemperature — spec_14 §4: ассеты порогов попадают в набор.
func TestCreativeAssetIDsTemperature(t *testing.T) {
	cr := &Creative{Base: []CreativeVersion{
		{AssetID: "base_ru", Widget: tempWidget(
			TempThreshold{AtOrAboveC: 20, AssetID: "warm_ru"},
			TempThreshold{AtOrAboveC: 25, AssetID: "base_ru"}, // дубль базы
		)},
	}}
	got := cr.CreativeAssetIDs()
	want := []string{"base_ru", "warm_ru"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %v want %v", got, want)
	}
}

// TestWidgetRegistry — реестр содержит time_of_day и temperature (spec_14 §2/§15 §8).
func TestWidgetRegistry(t *testing.T) {
	reg := WidgetRegistry()
	if len(reg) == 0 {
		t.Fatal("реестр пуст")
	}
	if !WidgetTypeKnown(WidgetTimeOfDay) || !WidgetTypeKnown(WidgetTemperature) {
		t.Error("time_of_day и temperature должны быть известны реестру")
	}
	// Копия, а не ссылка на внутренний слайс.
	reg[0].Title = "mutated"
	if WidgetRegistry()[0].Title == "mutated" {
		t.Error("WidgetRegistry вернул ссылку на внутренний слайс")
	}
}
