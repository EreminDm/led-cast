package model

// Реестр типов виджетов (spec_14 §2) — единый источник правды и для валидации на
// бэке, и для страницы-каталога «Виджеты» в админке (spec_15 §8). При добавлении
// нового типа виджета правим здесь и в union Widget (model.go) — каталог обновляется
// автоматически.

// WidgetTypeInfo — карточка типа виджета для каталога админки (spec_15 §8).
type WidgetTypeInfo struct {
	Type    WidgetType `json:"type"`
	Title   string     `json:"title"`   // заголовок карточки
	Summary string     `json:"summary"` // короткое описание для списка
	HowTo   string     `json:"howTo"`   // как подключить/как работает (страница описания)
	MaxN    int        `json:"maxN"`    // лимит слотов/порогов (0 = нет)
}

// widgetRegistry — зарегистрированные типы виджетов в порядке показа в каталоге.
var widgetRegistry = []WidgetTypeInfo{
	{
		Type:    WidgetTimeOfDay,
		Title:   "Ротация по времени",
		Summary: "Разное видео в разное время суток экрана; вне окон — базовый ролик версии.",
		HowTo: "На строке версии базового ролика нажмите «+ Виджет» и заполните окна " +
			"«с HH:MM до HH:MM → ролик». Окна не пересекаются; вне всех окон играет " +
			"базовый ролик версии. Время — местное для каждого экрана. Всё в одном слоте.",
		MaxN: WidgetMaxTimeSlots,
	},
	{
		Type:    WidgetTemperature,
		Title:   "Температурный",
		Summary: "Разное видео по уличной t° в городе экрана; ниже первого порога — базовый ролик версии.",
		HowTo: "На строке версии базового ролика нажмите «+ Виджет», выберите источник " +
			"города (по экрану / фиксированный) и заполните пороги «t° ≥ X° → ролик» " +
			"(до 5, по возрастанию). Ниже первого порога и когда t° неизвестна играет " +
			"базовый ролик версии. Температуру плеер тянет у хаба; работает офлайн.",
		MaxN: WidgetMaxThresholds,
	},
}

// WidgetRegistry возвращает копию реестра типов виджетов для каталога (spec_15 §8).
func WidgetRegistry() []WidgetTypeInfo {
	out := make([]WidgetTypeInfo, len(widgetRegistry))
	copy(out, widgetRegistry)
	return out
}

// WidgetTypeKnown сообщает, зарегистрирован ли тип виджета (для валидации запроса).
func WidgetTypeKnown(t WidgetType) bool {
	for _, w := range widgetRegistry {
		if w.Type == t {
			return true
		}
	}
	return false
}
