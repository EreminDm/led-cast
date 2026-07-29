// Package model — доменные структуры hub (spec_6 §4). Control-plane над парком
// плееров: реестр экранов, кампании, брони позиций. Итоговый слот компилируется
// в JSON-контракт плеера (model.PlaylistItem у плеера) — см. пакет playerapi.
package model

import (
	"fmt"
	"time"
)

// Player — экран в реестре hub (spec_6 §4.1). id совпадает с player.json.id
// плеера (spec_5 §4) для сквозной привязки аналитики.
type Player struct {
	ID string `json:"id"`
	// TenantID — клиент-владелец (spec_18 §11.1). json:"-" намеренно: наружу
	// поле не уходит (клиент видит только своё, показывать нечего) и внутрь не
	// принимается — иначе клиент A, прислав чужой tenantId, положил бы объект в
	// чужой контур. decodeJSON работает с DisallowUnknownFields, так что
	// попытка его передать вернёт 400 сама собой (§6.2).
	TenantID string `json:"-"`
	Name     string `json:"name"`
	City     string `json:"city"`
	Timezone string `json:"timezone,omitempty"` // IANA-таймзона экрана для местного времени виджетов (spec_15 §6); пусто = TZ парка
	Mode     string `json:"mode"`               // push | pull (spec_7.2 §3.1); пусто = push
	BaseURL  string `json:"baseUrl"`            // адрес плеера для remote API, напр. http://10.0.0.5:8080 (только push)
	APIToken string `json:"apiToken,omitempty"` // bearer-токен плеера (spec_2 §6); секрет
	AdZoneID string `json:"adZoneId"`           // id рекламной зоны; пусто = автоопределение по kind==ad
	AdSlots  int    `json:"adSlots"`            // вместимость рекламного блока, по умолч. 14
	// Экран (spec_8/9): разрешение панели, ориентация раскладки и блоки с долями.
	// Уходят в план — плеер строит композицию. 0/0/пусто = не задано (плеер
	// оставляет свою дефолт-композицию); orientation/pct пусты → авто (spec_8 §6).
	Width       int           `json:"width"`
	Height      int           `json:"height"`
	Orientation string        `json:"orientation"` // vertical | horizontal | "" (авто по длинной стороне)
	Blocks      []ScreenBlock `json:"blocks"`
	Status      string        `json:"status"` // online | offline | unknown
	LastSeenAt  *time.Time    `json:"lastSeenAt,omitempty"`
	CreatedAt   time.Time     `json:"createdAt"`
	// PullToken — per-player секрет pull-плеера (spec_7.9 §3.1): аутентификация
	// GET /plan, POST /report и /media. Никогда не сериализуется в обычных
	// ответах API (json:"-"); отдаётся только через /provision и /rotate-token.
	// Генерируется сервером при создании pull-плеера; клиент его не задаёт.
	PullToken string `json:"-"`
	// LicenseKey — лицензионный ключ экрана (spec_17). Задаёт оператор; уезжает
	// в /provision и дальше в LEDCAST_LICENSE_KEY на самом экране. Не секрет
	// (spec_17 §5), поэтому сериализуется обычным образом.
	LicenseKey string `json:"licenseKey,omitempty"`
	// Ниже — КЭШ вердикта лицензионного сервиса, а не настройка. Обновляется,
	// когда hub ретранслирует хартбит плеера; читается гейтом на /plan, чтобы
	// не ходить в сервис на каждый поллинг парка.
	LicenseState     string `json:"licenseState,omitempty"`     // ok | conflict | revoked | … ; пусто = не проверялась
	LicenseCheckedAt string `json:"licenseCheckedAt,omitempty"` // RFC3339
	LicenseExpiresAt string `json:"licenseExpiresAt,omitempty"` // RFC3339, срок текущей аренды
}

// Статусы плеера по последнему пингу (spec_6 §4.1).
const (
	PlayerOnline  = "online"
	PlayerOffline = "offline"
	PlayerUnknown = "unknown"
)

// Режим раздачи плеера (spec_7.2 §3.1). push — hub сам ходит на плеер (spec_6 §8);
// pull — плеер за NAT сам забирает план (GET /plan) и медиа, hub на него не ходит.
const (
	PlayerModePush = "push"
	PlayerModePull = "pull"
)

// DefaultAdSlots — вместимость рекламного блока по умолчанию (spec_6 §1).
const DefaultAdSlots = 14

// Блоки экрана (spec_8) = зоны рендерера. Набор выбирается при создании плеера,
// уходит в план, плеер строит из них композицию (canvas + зоны).
const (
	BlockAd     = "ad"     // рекламный блок
	BlockInfo   = "info"   // время/дата
	BlockSocial = "social" // социальный блок
)

// Ориентация раскладки блоков (spec_9): vertical — сверху вниз, horizontal —
// слева направо. Пусто = авто по длинной стороне панели (spec_8 §6).
const (
	OrientVertical   = "vertical"
	OrientHorizontal = "horizontal"
)

// AllBlocks — набор по умолчанию (все блоки) в порядке раскладки сверху вниз.
var AllBlocks = []string{BlockInfo, BlockSocial, BlockAd}

// ScreenBlock — блок экрана с долей площади (spec_9). Pct — процент вдоль оси
// раскладки; 0 = не задано (плеер берёт авто-доли spec_8 §6).
type ScreenBlock struct {
	Kind string `json:"kind"`
	Pct  int    `json:"pct"`
}

// ValidBlock сообщает, известен ли блок (для валидации запроса создания плеера).
func ValidBlock(b string) bool {
	return b == BlockAd || b == BlockInfo || b == BlockSocial
}

// ValidOrientation — допустимая ориентация (пусто = авто).
func ValidOrientation(o string) bool {
	return o == "" || o == OrientVertical || o == OrientHorizontal
}

// DefaultScreenBlocks — все блоки без заданных долей (плеер разложит авто).
func DefaultScreenBlocks() []ScreenBlock {
	out := make([]ScreenBlock, len(AllBlocks))
	for i, k := range AllBlocks {
		out[i] = ScreenBlock{Kind: k}
	}
	return out
}

// NormalizeScreen оставляет известные блоки, убирает дубли (первый выигрывает),
// упорядочивает по AllBlocks и приводит суммарный Pct к 100 (последний добирает
// остаток). Все Pct = 0 → оставляем как есть (авто-раскладка на плеере).
func NormalizeScreen(in []ScreenBlock) []ScreenBlock {
	seen := make(map[string]bool, len(in))
	pct := make(map[string]int, len(in))
	for _, b := range in {
		if ValidBlock(b.Kind) && !seen[b.Kind] {
			seen[b.Kind] = true
			if b.Pct > 0 {
				pct[b.Kind] = b.Pct
			}
		}
	}
	var out []ScreenBlock
	for _, k := range AllBlocks {
		if seen[k] {
			out = append(out, ScreenBlock{Kind: k, Pct: pct[k]})
		}
	}
	sum := 0
	for _, b := range out {
		sum += b.Pct
	}
	if sum <= 0 || len(out) == 0 {
		return out // доли не заданы → авто
	}
	acc := 0
	for i := range out {
		if i == len(out)-1 {
			out[i].Pct = 100 - acc
		} else {
			out[i].Pct = out[i].Pct * 100 / sum
			acc += out[i].Pct
		}
	}
	return out
}

// Partner — рекламодатель (Pepsi, Fanta…). Ключ share of voice (spec_5/§4.2).
type Partner struct {
	ID string `json:"id"`
	// TenantID — клиент-владелец (spec_18 §11.1); см. Player.TenantID.
	TenantID string `json:"-"`
	Name     string `json:"name"`
}

// Asset — ролик в медиатеке hub (spec_6 §7), принадлежит партнёру (§4.5).
// Хранится «как есть» (без перекодирования): плеер нормализует при приёме.
type Asset struct {
	ID string `json:"id"`
	// TenantID — клиент-владелец (spec_18 §11.1); см. Player.TenantID.
	TenantID  string    `json:"-"`
	PartnerID string    `json:"partnerId"` // владелец ролика; '' только у legacy-ассетов
	Kind      string    `json:"kind"`      // video | image | alpha_video (по ffprobe)
	Name      string    `json:"name"`      // оригинальное имя файла
	Path      string    `json:"path"`      // относительный путь в hub-media, отдаётся /media/
	Thumb     string    `json:"thumb"`
	SHA256    string    `json:"sha256"` // хэш файла — для верификации при push (spec_3)
	Size      int64     `json:"size"`
	Width     int       `json:"width"`
	Height    int       `json:"height"`
	DurationS float64   `json:"durationS"`
	DurSec    int       `json:"durSec"` // сколько секунд играется: видео — своя длина, картинка — 5 (§4.5)
	CreatedAt time.Time `json:"createdAt"`
}

// DefaultImageDurSec — длительность показа картинки по умолчанию (spec_6 §4.5).
const DefaultImageDurSec = 5

// CreativeKind — тип креатива, совпадает с возможностями плеера (spec_6 §1, §4.3).
type CreativeKind string

const (
	CreativeStandard        CreativeKind = "standard"         // обычное видео без альфы
	CreativeAlphaOverlay    CreativeKind = "alpha_overlay"    // альфа поверх рекламной зоны
	CreativeAlphaFullscreen CreativeKind = "alpha_fullscreen" // альфа на весь экран
)

// Creative — креатив кампании (spec_6 §4.3, spec_13 §4). Один на кампанию; занимает
// ОДИН слот позиции. spec_13: базовый ролик — список версий Base (ротация по циклам,
// §5), поверх — альфа-слои Alpha (§6). Legacy-поля Kind/AssetID/OverlayAssetID —
// зеркало Base[0]/Alpha[0] (NormalizeCreative, §13) для компилятора плана до v2.
type Creative struct {
	ID             string       `json:"id"`
	CampaignID     string       `json:"campaignId"`
	Kind           CreativeKind `json:"kind"`           // legacy-зеркало Alpha[0] (spec_13 §13)
	AssetID        string       `json:"assetId"`        // legacy-зеркало Base[0].AssetID
	OverlayAssetID string       `json:"overlayAssetId"` // legacy-зеркало Alpha[0].Versions[0]
	DurSec         int          `json:"durSec"`         // длительность слота (0 = длина текущей базовой версии)
	Fit            string       `json:"fit"`            // cover | contain

	Base  []CreativeVersion `json:"base"`  // ≥1 версия базового ролика (ротация §5)
	Alpha []AlphaLayer      `json:"alpha"` // 0..K альфа-слоёв поверх базы, z-order по индексу
}

// CreativeVersion — одна версия элемента креатива (spec_13 §4): ассет партнёра +
// необязательный ярлык (напр. язык). Порядок в списке = порядок ротации (§5).
// Widget (spec_14/15 §2) — опциональный селектор конкретного ролика ВНУТРИ версии
// по внешнему сигналу; вешается на каждую версию отдельно. Пусто = играем AssetID.
type CreativeVersion struct {
	AssetID string  `json:"assetId"`
	Label   string  `json:"label,omitempty"`
	Widget  *Widget `json:"widget,omitempty"`
}

// WidgetType — тип виджета версии (spec_14 §2, реестр типов). Union Widget несёт
// типизированный конфиг под каждый тип.
type WidgetType string

const (
	WidgetTemperature WidgetType = "temperature" // spec_14: по порогам уличной t°
	WidgetTimeOfDay   WidgetType = "time_of_day" // spec_15: по времени суток экрана
)

// Widget — селектор ролика внутри версии по сигналу (spec_14/15 §2). Композитится с
// поцикловой ротацией spec_13: цикл выбирает версию, виджет версии — конкретный ролик.
// База виджета (вне сигнала/при неопределённости) = AssetID версии. В версии — один
// виджет (один тип из union).
type Widget struct {
	Type        WidgetType         `json:"type"`
	TimeOfDay   *TimeOfDayWidget   `json:"timeOfDay,omitempty"`   // при type=time_of_day (spec_15)
	Temperature *TemperatureWidget `json:"temperature,omitempty"` // при type=temperature (spec_14)
}

// Источник города для температурного виджета (spec_14 §3).
const (
	CitySourceScreen = "screen" // город экрана/конструкции показа (по умолчанию)
	CitySourceFixed  = "fixed"  // фиксированный город для всех экранов кампании
)

// WidgetMaxThresholds — лимит порогов температурного виджета (spec_14 §3): до 5
// порогов → до 6 роликов (база версии + 5).
const WidgetMaxThresholds = 5

// DefaultStaleAfterMin — возраст t°, старше которого считаем «неизвестной» → база
// версии (spec_14 §3). Применяется, когда StaleAfterMin не задан (0).
const DefaultStaleAfterMin = 60

// TemperatureWidget — «температурный» виджет (spec_14 §3): по порогам уличной t° в
// городе экрана выбираем ролик. База (ниже первого порога / t° неизвестна) = AssetID
// версии — отдельного поля нет. Пороги строго по возрастанию.
type TemperatureWidget struct {
	CitySource    string          `json:"citySource"`            // screen | fixed
	FixedCity     string          `json:"fixedCity,omitempty"`   // при citySource=fixed
	Thresholds    []TempThreshold `json:"thresholds"`            // 1..5, по возрастанию atOrAboveC
	StaleAfterMin int             `json:"staleAfterMin"`         // 0 → DefaultStaleAfterMin
	HysteresisC   float64         `json:"hysteresisC,omitempty"` // анти-дребезг на границе (§3), 0=выкл
}

// TempThreshold — один порог: при t° ≥ AtOrAboveC играет AssetID (spec_14 §3).
type TempThreshold struct {
	AtOrAboveC float64 `json:"atOrAboveC"`
	AssetID    string  `json:"assetId"`
	Label      string  `json:"label,omitempty"`
}

// SelectAssetID возвращает ассет ролика для температуры tempC (spec_14 §3, правило
// выбора без учёта staleness/гистерезиса — их применяет вызывающий рантайм): ролик
// максимального порога, у которого AtOrAboveC ≤ tempC; если таких нет (t° ниже
// первого порога) → "" (вызывающий играет AssetID версии — базу). nil виджет → "".
func (w *TemperatureWidget) SelectAssetID(tempC float64) string {
	if w == nil {
		return ""
	}
	best := ""
	bestAt := 0.0
	found := false
	for _, t := range w.Thresholds {
		if t.AssetID == "" || t.AtOrAboveC > tempC {
			continue
		}
		if !found || t.AtOrAboveC >= bestAt {
			best, bestAt, found = t.AssetID, t.AtOrAboveC, true
		}
	}
	return best
}

// EffectiveStaleAfterMin — StaleAfterMin с применённым дефолтом (spec_14 §3).
func (w *TemperatureWidget) EffectiveStaleAfterMin() int {
	if w == nil || w.StaleAfterMin <= 0 {
		return DefaultStaleAfterMin
	}
	return w.StaleAfterMin
}

// TimeOfDayWidget — «ротация по времени суток» (spec_15 §3): 1..K временных окон;
// вне всех окон играет AssetID версии (база). Время — локальное для экрана (§6).
type TimeOfDayWidget struct {
	Slots []TimeSlot `json:"slots"` // 1..K окон, не пересекаются (§3)
}

// TimeSlot — временное окно виджета (spec_15 §3): полуинтервал [FromMin, ToMin) в
// минутах от полуночи местного времени экрана. FromMin > ToMin → окно через полночь
// (активно при t ≥ FromMin ИЛИ t < ToMin). AssetID — ролик окна.
type TimeSlot struct {
	FromMin int    `json:"fromMin"`
	ToMin   int    `json:"toMin"`
	AssetID string `json:"assetId"`
	Label   string `json:"label,omitempty"`
}

// MinutesPerDay — минут в сутках; границы окон лежат в [0, MinutesPerDay).
const MinutesPerDay = 24 * 60

// contains сообщает, попадает ли минута now (0..MinutesPerDay) в окно [From, To) с
// учётом оборачивания через полночь (spec_15 §3). Нулевое окно (From==To) — пустое.
func (w TimeSlot) contains(now int) bool {
	if w.FromMin == w.ToMin {
		return false
	}
	if w.FromMin < w.ToMin {
		return now >= w.FromMin && now < w.ToMin
	}
	// окно оборачивается через полночь: [From, 1440) ∪ [0, To)
	return now >= w.FromMin || now < w.ToMin
}

// SelectAssetID возвращает ассет ролика для локального времени nowMin (spec_15 §3):
// первое окно, содержащее nowMin (окна не пересекаются → не более одного), иначе ""
// (вызывающий играет AssetID версии — базу). Пустой/nil виджет → "".
func (w *TimeOfDayWidget) SelectAssetID(nowMin int) string {
	if w == nil {
		return ""
	}
	for _, s := range w.Slots {
		if s.AssetID != "" && s.contains(nowMin) {
			return s.AssetID
		}
	}
	return ""
}

// AlphaPlacement — как расположен альфа-слой (spec_13 §6).
type AlphaPlacement string

const (
	AlphaFullscreen AlphaPlacement = "fullscreen" // на весь экран
	AlphaAdZone     AlphaPlacement = "adzone"     // поверх рекламной зоны (наследие overlay, spec_6 §4.3)
	AlphaRegions    AlphaPlacement = "regions"    // на заданные области-четырёхугольники (px панели)
)

// AlphaSource — источник файла альфа-слоя (spec_13 §7).
type AlphaSource string

const (
	AlphaSourceLocal AlphaSource = "local" // версии из медиатеки
	AlphaSourceAPI   AlphaSource = "api"   // интеграция по URL (spec_14; в компиляции пропускается)
)

// Point — точка в пикселях панели (Width×Height экрана, spec_8), от левого-верхнего угла.
type Point struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// Quad — четырёхугольник области альфы (spec_13 §6.2): 4 независимых угла в px панели;
// допускается скошенный/перспективный контур (гомография на плеере, §9.3).
type Quad struct {
	TL Point `json:"tl"`
	TR Point `json:"tr"`
	BR Point `json:"br"`
	BL Point `json:"bl"`
}

// AlphaLayer — альфа-слой поверх базового ролика (spec_13 §6); виден в ad-слоте
// своего креатива (§6.4). При placement=regions рисуется в каждой фигуре Regions.
type AlphaLayer struct {
	ID        string            `json:"id"`
	Placement AlphaPlacement    `json:"placement"`
	Regions   []Quad            `json:"regions,omitempty"` // при placement=regions: ≥1 фигура
	Source    AlphaSource       `json:"source"`
	Versions  []CreativeVersion `json:"versions,omitempty"` // при source=local: ≥1 версия (ротация §5)
	APIURL    string            `json:"apiUrl,omitempty"`   // при source=api (spec_14)
}

// NormalizeCreative приводит креатив к консистентному виду (spec_13 §4, §13):
// гарантирует ≥1 базовую версию (подъём legacy AssetID) и ЗЕРКАЛИТ v2 → legacy-поля
// (Kind/AssetID/OverlayAssetID), чтобы компилятор плана (store/compile.go) работал
// до перехода на v2 (§8). Идемпотентна.
func NormalizeCreative(cr *Creative) {
	if cr == nil {
		return
	}
	// Подъём legacy → v2, если v2-поля не заданы (§13): база из AssetID, альфа-слой
	// из overlay (legacy kind решает placement: fullscreen | adzone).
	if len(cr.Base) == 0 && cr.AssetID != "" {
		cr.Base = []CreativeVersion{{AssetID: cr.AssetID}}
	}
	if len(cr.Alpha) == 0 && cr.OverlayAssetID != "" {
		placement := AlphaAdZone
		if cr.Kind == CreativeAlphaFullscreen {
			placement = AlphaFullscreen
		}
		cr.Alpha = []AlphaLayer{{
			ID:        cr.ID + "-a0",
			Placement: placement,
			Source:    AlphaSourceLocal,
			Versions:  []CreativeVersion{{AssetID: cr.OverlayAssetID}},
		}}
	}
	if cr.Alpha == nil {
		cr.Alpha = []AlphaLayer{}
	}
	if cr.Fit == "" {
		cr.Fit = "cover"
	}
	// Зеркало v2 → legacy для компилятора плана (§8): Base[0] и первый рабочий
	// (local, с версией) альфа-слой.
	if len(cr.Base) > 0 {
		cr.AssetID = cr.Base[0].AssetID
	}
	cr.Kind = CreativeStandard
	cr.OverlayAssetID = ""
	for _, l := range cr.Alpha {
		if l.Source != AlphaSourceLocal || len(l.Versions) == 0 || l.Versions[0].AssetID == "" {
			continue
		}
		cr.OverlayAssetID = l.Versions[0].AssetID
		switch l.Placement {
		case AlphaFullscreen:
			cr.Kind = CreativeAlphaFullscreen
		case AlphaAdZone:
			cr.Kind = CreativeAlphaOverlay
		default: // regions — нет legacy-эквивалента; мост: fullscreen (геометрию даёт T13.4)
			cr.Kind = CreativeAlphaFullscreen
		}
		break
	}
}

// CreativeAssetIDs — все ассеты креатива (базовые версии + local-альфа-версии) для
// гейта принадлежности партнёру (spec_6 §5.5, spec_13 §12). Дедуп, порядок стабилен.
func (cr *Creative) CreativeAssetIDs() []string {
	if cr == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, v := range cr.Base {
		add(v.AssetID)
		// Ассеты виджета версии (spec_14 §4 / spec_15 §4): ролики порогов/окон
		// доставляются media-sync, чтобы переключение по сигналу было мгновенным.
		if v.Widget != nil {
			if v.Widget.TimeOfDay != nil {
				for _, s := range v.Widget.TimeOfDay.Slots {
					add(s.AssetID)
				}
			}
			if v.Widget.Temperature != nil {
				for _, t := range v.Widget.Temperature.Thresholds {
					add(t.AssetID)
				}
			}
		}
	}
	for _, l := range cr.Alpha {
		if l.Source != AlphaSourceLocal {
			continue
		}
		for _, v := range l.Versions {
			add(v.AssetID)
		}
	}
	return out
}

// ValidateCreative проверяет структурную корректность v2-креатива (spec_13 §12);
// "" = ок. Границы регионов (px в пределах панели) проверяет вызывающий с контекстом
// разрешения экрана.
func ValidateCreative(cr *Creative) string {
	if cr == nil {
		return ""
	}
	if len(cr.Base) == 0 {
		return "creative: нужна хотя бы одна базовая версия (base)"
	}
	for i, v := range cr.Base {
		if v.AssetID == "" {
			return "creative: пустой assetId в базовой версии"
		}
		if msg := validateWidget(v.Widget); msg != "" {
			return fmt.Sprintf("base[%d].%s", i, msg)
		}
	}
	for i, l := range cr.Alpha {
		switch l.Placement {
		case AlphaFullscreen, AlphaAdZone, AlphaRegions:
		default:
			return fmt.Sprintf("alpha[%d]: неизвестный placement %q", i, l.Placement)
		}
		if l.Placement == AlphaRegions && len(l.Regions) == 0 {
			return fmt.Sprintf("alpha[%d]: placement=regions требует хотя бы одну фигуру", i)
		}
		switch l.Source {
		case AlphaSourceLocal:
			if len(l.Versions) == 0 {
				return fmt.Sprintf("alpha[%d]: source=local требует хотя бы одну версию", i)
			}
			for _, v := range l.Versions {
				if v.AssetID == "" {
					return fmt.Sprintf("alpha[%d]: пустой assetId в версии", i)
				}
			}
		case AlphaSourceAPI:
			// URL допустимо пустой в этой спеке (заглушка spec_14 §7).
		default:
			return fmt.Sprintf("alpha[%d]: неизвестный source %q", i, l.Source)
		}
	}
	return ""
}

// WidgetMaxTimeSlots — лимит окон time_of_day-виджета (spec_15 §3, §10; защита окна
// media-sync). Значение калибруется по факту.
const WidgetMaxTimeSlots = 8

// validateWidget проверяет структурную корректность виджета версии (spec_15 §3);
// "" = ок или виджет не задан. Принадлежность ассетов партнёру — гейт CreativeAssetIDs.
func validateWidget(w *Widget) string {
	if w == nil {
		return ""
	}
	switch w.Type {
	case WidgetTimeOfDay:
		return validateTimeOfDay(w.TimeOfDay)
	case WidgetTemperature:
		return validateTemperature(w.Temperature)
	default:
		return fmt.Sprintf("widget: неизвестный/неподдержанный type %q", w.Type)
	}
}

// validateTemperature проверяет пороги температурного виджета (spec_14 §3): citySource
// screen|fixed (+ fixedCity при fixed); 1..5 порогов; atOrAboveC строго по возрастанию
// и уникальны; assetId непустой. Гистерезис/staleAfterMin — необязательны (дефолты).
func validateTemperature(w *TemperatureWidget) string {
	if w == nil {
		return "widget: type=temperature требует конфиг temperature"
	}
	switch w.CitySource {
	case CitySourceScreen:
	case CitySourceFixed:
		if w.FixedCity == "" {
			return "widget.temperature: citySource=fixed требует fixedCity"
		}
	default:
		return fmt.Sprintf("widget.temperature: неизвестный citySource %q", w.CitySource)
	}
	if len(w.Thresholds) == 0 {
		return "widget.temperature: нужен хотя бы один порог (thresholds)"
	}
	if len(w.Thresholds) > WidgetMaxThresholds {
		return fmt.Sprintf("widget.temperature: слишком много порогов (%d > %d)", len(w.Thresholds), WidgetMaxThresholds)
	}
	for i, t := range w.Thresholds {
		if t.AssetID == "" {
			return fmt.Sprintf("widget.temperature.thresholds[%d]: пустой assetId", i)
		}
		if i > 0 && t.AtOrAboveC <= w.Thresholds[i-1].AtOrAboveC {
			return fmt.Sprintf("widget.temperature.thresholds[%d]: atOrAboveC должен строго возрастать", i)
		}
	}
	if w.HysteresisC < 0 {
		return "widget.temperature: hysteresisC не может быть отрицательным"
	}
	if w.StaleAfterMin < 0 {
		return "widget.temperature: staleAfterMin не может быть отрицательным"
	}
	return ""
}

// validateTimeOfDay проверяет окна time_of_day-виджета (spec_15 §3): 1..K окон;
// границы в [0, MinutesPerDay) и FromMin≠ToMin; assetId непустой; окна попарно не
// пересекаются (с учётом оборачивания через полночь).
func validateTimeOfDay(w *TimeOfDayWidget) string {
	if w == nil {
		return "widget: type=time_of_day требует конфиг timeOfDay"
	}
	if len(w.Slots) == 0 {
		return "widget.timeOfDay: нужно хотя бы одно окно (slots)"
	}
	if len(w.Slots) > WidgetMaxTimeSlots {
		return fmt.Sprintf("widget.timeOfDay: слишком много окон (%d > %d)", len(w.Slots), WidgetMaxTimeSlots)
	}
	// Разворачиваем каждое окно в 1..2 непересекающих полуинтервала [start,end) на
	// [0,MinutesPerDay) (оборачивание режем на полночи) и проверяем попарные пересечения.
	type iv struct{ a, b, slot int }
	var ivs []iv
	for i, s := range w.Slots {
		if s.AssetID == "" {
			return fmt.Sprintf("widget.timeOfDay.slots[%d]: пустой assetId", i)
		}
		if s.FromMin < 0 || s.FromMin >= MinutesPerDay || s.ToMin < 0 || s.ToMin >= MinutesPerDay {
			return fmt.Sprintf("widget.timeOfDay.slots[%d]: границы вне [0,%d)", i, MinutesPerDay)
		}
		if s.FromMin == s.ToMin {
			return fmt.Sprintf("widget.timeOfDay.slots[%d]: пустое окно fromMin==toMin", i)
		}
		if s.FromMin < s.ToMin {
			ivs = append(ivs, iv{s.FromMin, s.ToMin, i})
		} else { // через полночь
			ivs = append(ivs, iv{s.FromMin, MinutesPerDay, i}, iv{0, s.ToMin, i})
		}
	}
	for i := 0; i < len(ivs); i++ {
		for j := i + 1; j < len(ivs); j++ {
			if ivs[i].slot == ivs[j].slot {
				continue // части одного оборачивающегося окна
			}
			if ivs[i].a < ivs[j].b && ivs[j].a < ivs[i].b {
				return fmt.Sprintf("widget.timeOfDay: окна пересекаются (slots[%d] и slots[%d])", ivs[i].slot, ivs[j].slot)
			}
		}
	}
	return ""
}

// Статусы кампании (spec_6 §4.2). draft слоты не бронирует.
const (
	CampaignDraft     = "draft"
	CampaignScheduled = "scheduled"
	CampaignActive    = "active"
	CampaignCompleted = "completed"
	CampaignCanceled  = "canceled"
)

// Campaign — рекламная кампания (spec_6 §4.2).
type Campaign struct {
	ID string `json:"id"`
	// TenantID — клиент-владелец (spec_18 §11.1); см. Player.TenantID.
	TenantID       string           `json:"-"`
	Name           string           `json:"name"`
	PartnerID      string           `json:"partnerId"`
	PartnerName    string           `json:"partnerName"` // денормализовано для UI/атрибуции
	ContractSlotID string           `json:"contractSlotId"`
	StartDate      string           `json:"startDate"` // YYYY-MM-DD, включительно
	EndDate        string           `json:"endDate"`   // YYYY-MM-DD, включительно
	SlotsPerPlayer int              `json:"slotsPerPlayer"`
	Status         string           `json:"status"`
	CreatedAt      time.Time        `json:"createdAt"`
	Creative       *Creative        `json:"creative,omitempty"`
	Targets        []CampaignTarget `json:"targets"`
}

// CampaignTarget — бронь/запрос позиции слота на плеере (spec_6 §4.4, посуточно).
// В запросе: slotPos=0 — авто на каждый день; date="" — на все дни периода;
// date=YYYY-MM-DD — на конкретный день. В хранилище бронь всегда посуточная.
type CampaignTarget struct {
	PlayerID string `json:"playerId"`
	SlotPos  int    `json:"slotPos"`
	Date     string `json:"date,omitempty"` // YYYY-MM-DD; "" = весь период (только в запросах)
}

// CompiledAlpha — альфа-слой скомпилированного слота (spec_13 §8): расположение,
// геометрия и версии по hub asset ID (порядок = ротация §5). Только local-слои —
// api-слои (spec_13 §7) компилятор пропускает.
type CompiledAlpha struct {
	Placement string   `json:"placement"`         // fullscreen | adzone | regions
	Regions   []Quad   `json:"regions,omitempty"` // при placement=regions: ≥1 фигура (px панели)
	Versions  []string `json:"versions"`          // hub asset IDs; порядок = ротация
}

// CompiledBaseVersion — версия базы скомпилированного слота (spec_13 §8, spec_15 §5):
// hub asset ID + опциональный виджет версии (ассеты его слотов — тоже hub asset ID,
// резолвятся в sha на этапе бандла). Пустой Widget = обычная версия (ротация §5).
type CompiledBaseVersion struct {
	AssetID string  `json:"assetId"`
	Widget  *Widget `json:"widget,omitempty"`
}

// CompiledItem — один слот собранного дневного плейлиста (spec_6 §6). Поля
// assetId..contractSlotId совпадают с JSON `PlaylistItem` плеера (spec_2); поля
// ниже (slotPos, campaign*, partnerName) — контекст hub для превью, плееру не шлём.
type CompiledItem struct {
	AssetID        string `json:"assetId"`
	DurSec         int    `json:"durSec"`
	Fit            string `json:"fit"`
	Overlay        string `json:"overlay"`
	OverlayTarget  string `json:"overlayTarget"`
	CreativeID     string `json:"creativeId"`
	PartnerID      string `json:"partnerId"`
	ContractSlotID string `json:"contractSlotId"`

	// v2 (spec_13 §8): версии базового ролика (hub asset IDs, порядок = ротация) и
	// альфа-слои (local; api пропущены). Поля assetId/overlay выше — зеркало
	// Base[0]/Alpha[0] для push-пути (spec_2) и фолбэка (§8.3); в v2-полях источник истины.
	// spec_15 §5: каждая версия несёт опциональный виджет (селектор ролика по сигналу).
	BaseVersions []CompiledBaseVersion `json:"baseVersions,omitempty"`
	Alpha        []CompiledAlpha       `json:"alpha,omitempty"`

	SlotPos      int    `json:"slotPos"`
	CampaignID   string `json:"campaignId"`
	CampaignName string `json:"campaignName"`
	PartnerName  string `json:"partnerName"`
}

// CompiledPlaylist — рекламный плейлист плеера на конкретный день (spec_6 §6).
type CompiledPlaylist struct {
	ID       string         `json:"id"` // стабильный на зону: "hub-ad"
	PlayerID string         `json:"playerId"`
	Date     string         `json:"date"` // YYYY-MM-DD
	Loop     bool           `json:"loop"`
	Items    []CompiledItem `json:"items"`
}

// CompiledPlaylistID — стабильный id рекламного плейлиста, заливаемого на плеер.
const CompiledPlaylistID = "hub-ad"

// SyncState — состояние раздачи собранного плейлиста на плеер (spec_6 §8).
type SyncState struct {
	PlayerID  string     `json:"playerId"`
	Day       string     `json:"day"` // YYYY-MM-DD, на который синхронизировано
	Status    string     `json:"status"`
	Reason    string     `json:"reason,omitempty"`
	Items     int        `json:"items"` // сколько слотов раскатано
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
}

// Статусы раздачи (spec_6 §8; skipped — spec_7.2: pull-плеер не раздаётся push'ем).
const (
	SyncPending = "pending"
	SyncSyncing = "syncing"
	SyncSynced  = "synced"
	SyncFailed  = "failed"
	SyncSkipped = "skipped"
)

// --- Pull-раздача: недельный бандл плана (spec_7.2) ---

// ServerTime — время hub как источник истины для парка (spec_7.1 §5.1). Отдаётся
// как GET /api/time и вкладывается в бандл плана (spec_7.2 §4).
type ServerTime struct {
	Now       string `json:"now"`       // RFC3339 в TZ парка (с учётом ручной коррекции)
	UTC       string `json:"utc"`       // то же мгновение в UTC
	UnixMs    int64  `json:"unixMs"`    // epoch-мс
	TZ        string `json:"tz"`        // IANA-таймзона парка
	OffsetSec int    `json:"offsetSec"` // ручной сдвиг часов hub
	Date      string `json:"date"`      // календарная дата hub (YYYY-MM-DD)
}

// PlanBundle — план плеера на горизонт `[from .. from+horizonDays-1]` одним
// HTTP-ответом (spec_7.2 §4): плейлисты по дням + дедуплицированный манифест медиа
// по sha256 + серверное время + стабильная revision.
type PlanBundle struct {
	PlayerID    string      `json:"playerId"`
	Revision    string      `json:"revision"`    // sha256 контента плана (§4.2); тот же уходит в nudge (7.3)
	GeneratedAt string      `json:"generatedAt"` // hubclock.Now(), информативно; в revision не входит
	ServerTime  ServerTime  `json:"serverTime"`
	HorizonDays int         `json:"horizonDays"`
	Days        []PlanDay   `json:"days"`             // ровно horizonDays дней, включая пустые
	Media       []PlanMedia `json:"media"`            // объединение медиа за горизонт, дедуп по sha, порядок по sha
	Screen      *PlanScreen `json:"screen,omitempty"` // разрешение+блоки экрана (spec_8); nil = не задано
}

// PlanScreen — разрешение, ориентация и блоки с долями экрана (spec_8/9). Плеер
// строит из них композицию (canvas + зоны) и применяет её при получении плана.
// Входит в revision плана → смена экрана в админке → новая ревизия → переприменение.
type PlanScreen struct {
	W           int           `json:"w"`
	H           int           `json:"h"`
	Orientation string        `json:"orientation,omitempty"`
	Blocks      []ScreenBlock `json:"blocks"`
}

// PlanDay — один день плана: дата + рекламный плейлист (пустой день → items: []).
type PlanDay struct {
	Date     string       `json:"date"`
	Playlist PlanPlaylist `json:"playlist"`
}

// PlanPlaylist — плейлист дня в бандле; ссылки на медиа контент-адресные (по sha).
type PlanPlaylist struct {
	ID      string     `json:"id"`
	Loop    bool       `json:"loop"`
	AdSlots int        `json:"adSlots"` // ёмкость рекламного блока дня (spec_10): позиций слотов 1..adSlots
	Items   []PlanItem `json:"items"`
}

// PlanAlpha — альфа-слой слота в бандле (spec_13 §8.1): расположение, геометрия и
// версии по sha256 (порядок = ротация §5). api-слои сюда не попадают (§7).
type PlanAlpha struct {
	Placement string   `json:"placement"`         // fullscreen | adzone | regions
	Regions   []Quad   `json:"regions,omitempty"` // при placement=regions: ≥1 фигура (px панели)
	Versions  []string `json:"versions"`          // sha256; порядок = ротация
}

// PlanBaseVersion — версия базы в бандле (spec_13 §8.1, spec_15 §5): контент-адрес
// (sha256) + опциональный виджет версии (ассеты слотов — тоже по sha).
type PlanBaseVersion struct {
	AssetSha string      `json:"assetSha"`
	Widget   *PlanWidget `json:"widget,omitempty"`
}

// PlanWidget — виджет версии в бандле (spec_14/15 §5): тип + типизированный конфиг
// по sha. Сам сигнал (t°) в план НЕ кладём — плеер тянет его отдельно (spec_14 §7).
type PlanWidget struct {
	Type        WidgetType             `json:"type"`
	TimeOfDay   *PlanTimeOfDayWidget   `json:"timeOfDay,omitempty"`
	Temperature *PlanTemperatureWidget `json:"temperature,omitempty"`
}

// PlanTemperatureWidget — температурный виджет в бандле (spec_14 §5): пороги по sha +
// источник города. База (ниже первого порога / t° неизвестна) = assetSha версии.
type PlanTemperatureWidget struct {
	CitySource    string              `json:"citySource"`
	FixedCity     string              `json:"fixedCity,omitempty"`
	Thresholds    []PlanTempThreshold `json:"thresholds"`
	StaleAfterMin int                 `json:"staleAfterMin"`
	HysteresisC   float64             `json:"hysteresisC,omitempty"`
}

// PlanTempThreshold — порог в бандле (spec_14 §5): t° ≥ AtOrAboveC → ролик по sha.
type PlanTempThreshold struct {
	AtOrAboveC float64 `json:"atOrAboveC"`
	AssetSha   string  `json:"assetSha"`
	Label      string  `json:"label,omitempty"`
}

// PlanTimeOfDayWidget — time_of_day-виджет в бандле (spec_15 §5): окна по sha + опц.
// таймзона экрана (§6; пусто → плеер берёт свою локаль).
type PlanTimeOfDayWidget struct {
	TZ    string         `json:"tz,omitempty"`
	Slots []PlanTimeSlot `json:"slots"`
}

// PlanTimeSlot — окно виджета в бандле (spec_15 §5): полуинтервал + ролик по sha.
type PlanTimeSlot struct {
	FromMin  int    `json:"fromMin"`
	ToMin    int    `json:"toMin"`
	AssetSha string `json:"assetSha"`
	Label    string `json:"label,omitempty"`
}

// PlanItem — слот бандла (spec_7.2 §4.1.2): медиа по sha256; атрибуция
// creativeId/partnerId/contractSlotId сохранена. slotPos — позиция контракт-слота
// в дне (spec_10, для сетки «занят/свободен»); campaign* в план не уходят.
type PlanItem struct {
	AssetSha       string `json:"assetSha"`
	OverlaySha     string `json:"overlaySha,omitempty"`
	OverlayTarget  string `json:"overlayTarget,omitempty"`
	DurSec         int    `json:"durSec"`
	Fit            string `json:"fit"`
	CreativeID     string `json:"creativeId"`
	PartnerID      string `json:"partnerId"`
	ContractSlotID string `json:"contractSlotId"`
	SlotPos        int    `json:"slotPos"` // позиция слота в дне 1..adSlots (spec_10)

	// v2 (spec_13 §8.1): версии базы по sha (порядок = ротация) и альфа-слои.
	// assetSha/overlaySha/overlayTarget выше — зеркало Base[0]/Alpha[0] для фолбэка
	// плеера без v2 (§8.3); хаб перестанет их слать после выката плеера v2 (§13).
	// spec_15 §5: версия несёт опциональный виджет (селектор ролика по сигналу).
	BaseVersions []PlanBaseVersion `json:"baseVersions,omitempty"`
	Alpha        []PlanAlpha       `json:"alpha,omitempty"`
}

// PlayerRuntime — последний снапшот-репорт pull-плеера (spec_7.8, приём 7.7).
// Источник истины «что играет сейчас» + основа онлайна по свежести.
type PlayerRuntime struct {
	PlayerID          string    `json:"playerId"`
	AppliedRevision   string    `json:"appliedRevision"`
	PlayingDate       string    `json:"playingDate"`
	PlayingPlaylist   string    `json:"playingPlaylist"`
	PlayingItems      int       `json:"playingItems"`
	PlayingActive     bool      `json:"playingActive"`
	CurrentCreativeID string    `json:"currentCreativeId,omitempty"`
	MediaReady        int       `json:"mediaReady"`
	MediaTotal        int       `json:"mediaTotal"`
	MediaBytesReady   int64     `json:"mediaBytesReady"` // spec_11: байтовый прогресс окна
	MediaBytesTotal   int64     `json:"mediaBytesTotal"`
	MediaDetail       string    `json:"-"` // сырой JSON notReady[] (для модалки слотов); наружу не отдаём
	DiskFreeBytes     int64     `json:"diskFreeBytes"`
	TransfersActive   int       `json:"transfersActive"`
	AgentVersion      string    `json:"agentVersion"`
	HubNow            string    `json:"hubNow"`
	ReportedAt        time.Time `json:"reportedAt"`
}

// PlanMedia — запись манифеста медиа (spec_7.2 §4.1.3): контент-адрес + метаданные;
// url абсолютный только при заданном public_base_url, иначе плеер резолвит path сам.
type PlanMedia struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Path   string `json:"path"`
	URL    string `json:"url,omitempty"`
	DurSec int    `json:"durSec"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// Settings — настройки hub (spec_7.1 §3, spec_7.2 §3.2). Хранятся в таблице
// settings (key/value), типизируются здесь. Источник времени парка (TZ + ручная
// коррекция часов) и параметры pull-раздачи (публичный URL, горизонт плана).
type Settings struct {
	TZ              string `json:"tz"`              // IANA-таймзона парка (валидируется time.LoadLocation)
	ClockOffsetSec  int    `json:"clockOffsetSec"`  // знаковый сдвиг часов hub относительно системных
	PublicBaseURL   string `json:"publicBaseUrl"`   // публичный URL hub для абсолютных ссылок медиа в манифесте (spec_7.2)
	PlanHorizonDays int    `json:"planHorizonDays"` // сколько дней плана отдавать (включая сегодня)
}

// Дефолты и ключи настроек (tz/clock_offset_sec совпадают с миграцией 0006).
const (
	DefaultTZ              = "Asia/Almaty"
	DefaultPlanHorizonDays = 8 // сегодня + 7 (spec_7.2 §3.2)
	MaxPlanHorizonDays     = 31

	SettingTZ              = "tz"
	SettingClockOffsetSec  = "clock_offset_sec"
	SettingPublicBaseURL   = "public_base_url"
	SettingPlanHorizonDays = "plan_horizon_days"
)
