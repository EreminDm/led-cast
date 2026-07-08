# `ledcasthub/internal/api`

Package api — REST-хендлеры hub (spec_6). Control-plane над парком плееров.

## Константы

defaultPullOffline — pull-плеер offline, если репорт старше (≈3× heartbeat 7.7).

```go
const defaultPullOffline = 90 * time.Second
```

defaultReportMin — мин. интервал между принятыми репортами одного плеера
(spec_7.9 §5): защита от заспамленного/сломанного агента. Heartbeat 7.7 — 30s,
так что нормальная работа сюда не упирается.

```go
const defaultReportMin = 5 * time.Second
```

## Переменные

```go
var _ notify.PlanSource = PlanNudgeSource{}
```

Встроенный Swagger UI + OpenAPI-спека hub (spec_6 §10 T6.7). Всё вкомпилировано
в бинарь — работает офлайн, без CDN.

```go
var apidocsFS embed.FS
```

slugRunRe схлопывает любую последовательность не-[a-z0-9] в один дефис.

```go
var slugRunRe = regexp.MustCompile(`[^a-z0-9]+`)
```

translitRU — базовая транслитерация кириллицы для slug'а id (spec_7.3 §3.1).

```go
var translitRU = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "e", 'ж': "zh",
	'з': "z", 'и': "i", 'й': "y", 'к': "k", 'л': "l", 'м': "m", 'н': "n", 'о': "o",
	'п': "p", 'р': "r", 'с': "s", 'т': "t", 'у': "u", 'ф': "f", 'х': "h", 'ц': "ts",
	'ч': "ch", 'ш': "sh", 'щ': "sch", 'ъ': "", 'ы': "y", 'ь': "", 'э': "e", 'ю': "yu",
	'я': "ya",
}
```

## Типы

### `Deps`

Deps — зависимости REST-слоя hub.

```go
type Deps struct {
	Version       string
	Store         *store.Store
	Media         *media.Library
	Distributor   *distribute.Distributor
	Clock         *hubclock.Clock // единый источник времени hub (spec_7.1)
	Notifier      notify.Notifier // nudge-слой pull-плееров (spec_7.3); nil → Nop
	MediaDir      string
	APIToken      string        // bearer-токен для мутаций админки (как spec_2 §6); пусто = открыто
	MediaToken    string        // bearer для /media (spec_7.9 §3.3); пусто = /media открыт
	AutoSync      bool          // авто-раздача затронутых плееров при изменении кампании (spec_6 §8)
	PullOffline   time.Duration // pull-плеер offline, если репорт старше (spec_7.8); 0 → дефолт
	ReportMin     time.Duration // мин. интервал между репортами одного плеера (spec_7.9 §5); 0 → дефолт
	NATSPublicURL string        // публичный URL брокера для конфига плеера (spec_7.9 §4.1); в /provision
	NATSCredsDir  string        // каталог per-player creds-файлов <id>.creds для /provision (spec_7.9 §4.1); пусто = не выдаём
}
```

### `PlanNudgeSource`

PlanNudgeSource реализует notify.PlanSource (spec_7.3 §4): revision текущего
плана pull-плеера считается тем же CompileBundle, что и эндпоинт /plan
(spec_7.2) — так nudge и бандл несут одинаковую revision (критерий 4).

```go
type PlanNudgeSource struct {
	store *store.Store
	clock *hubclock.Clock
}
```

#### `NewPlanNudgeSource`

NewPlanNudgeSource собирает источник revision для nudge-слоя.

```go
func NewPlanNudgeSource(st *store.Store, clock *hubclock.Clock) PlanNudgeSource
```

#### `PullPlayerIDs`

PullPlayerIDs — id всех pull-плееров реестра (для NudgeFleet).

```go
func (p PlanNudgeSource) PullPlayerIDs() []string
```

#### `PullPlayerRevision`

PullPlayerRevision — revision плана pull-плеера; ok=false для push/несуществующих
плееров и при ошибке сборки.

```go
func (p PlanNudgeSource) PullPlayerRevision(id string) (string, bool)
```

### `playerOccupancy`

playerOccupancy — занятость рекламного блока одного экрана на период.

```go
type playerOccupancy struct {
	PlayerID string        `json:"playerId"`
	Name     string        `json:"name"`
	AdSlots  int           `json:"adSlots"`
	Occupied []slotBooking `json:"occupied"`
}
```

### `provisionBundle`

provisionBundle — конфиг pull-плеера (spec_7.9 §4.1): оператор переносит его в
флаги/конфиг плеера (--hub-url/--hub-token/--hub-nats-url/--hub-nats-creds).
Содержит секреты (pullToken, natsCreds) — отдаётся только под админ-токеном
(requireAdmin).

```go
type provisionBundle struct {
	PlayerID  string `json:"playerId"`
	Mode      string `json:"mode"`
	HubURL    string `json:"hubUrl"`              // публичный URL hub (settings.publicBaseUrl)
	PullToken string `json:"pullToken"`           // per-player секрет: bearer к /plan, /report, /media
	NATSURL   string `json:"natsUrl"`             // публичный URL брокера (--nats-public-url)
	Subject   string `json:"subject"`             // ledcast.pl.<id> — плеер подписан только на него
	NATSCreds string `json:"natsCreds,omitempty"` // содержимое <id>.creds, если hub им управляет
}
```

### `rateLimiter`

rateLimiter — простой per-key лимитер «не чаще, чем раз в min». Потокобезопасен.
Хватает для парка ~100 плееров: карта из id → время последнего принятого запроса.

```go
type rateLimiter struct {
	mu   sync.Mutex
	last map[string]time.Time
	min  time.Duration
}
```

#### `newRateLimiter`

```go
func newRateLimiter(min time.Duration) *rateLimiter
```

#### `allow`

allow сообщает, можно ли ключу пройти сейчас; при разрешении фиксирует время.

```go
func (rl *rateLimiter) allow(key string, now time.Time) bool
```

### `reportBody`

reportBody — тело POST /report (контракт плеера, spec_7.7 §3). Толерантно к
доп. полям (контракт может расширяться).

```go
type reportBody struct {
	Agent struct {
		Version string `json:"version"`
		Mode    string `json:"mode"`
	} `json:"agent"`
	Plan struct {
		AppliedRevision string `json:"appliedRevision"`
		FetchedAt       string `json:"fetchedAt"`
		HorizonDays     int    `json:"horizonDays"`
	} `json:"plan"`
	Playing struct {
		Date              string `json:"date"`
		PlaylistID        string `json:"playlistId"`
		Items             int    `json:"items"`
		Active            bool   `json:"active"`
		CurrentCreativeID string `json:"currentCreativeId"`
	} `json:"playing"`
	Media struct {
		Ready int `json:"ready"`
		Total int `json:"total"`
	} `json:"media"`
	Health struct {
		Online          bool  `json:"online"`
		DiskFreeBytes   int64 `json:"diskFreeBytes"`
		TransfersActive int   `json:"transfersActive"`
	} `json:"health"`
	HubNow string `json:"hubNow"`
}
```

### `runtimeView`

runtimeView — рантайм плеера + производные поля для дашборда (spec_7.8 §6).

```go
type runtimeView struct {
	model.PlayerRuntime
	Online       bool `json:"online"`       // по свежести репорта
	AgeSec       int  `json:"ageSec"`       // возраст последнего репорта
	MediaPercent int  `json:"mediaPercent"` // ready/total, %
}
```

### `server`

```go
type server struct {
	d        Deps
	reportRL *rateLimiter // rate-cap репортов pull-плееров (spec_7.9 §5)
}
```

#### `buildProvision`

buildProvision собирает конфиг-бандл из настроек, флагов и (опц.) creds-файла.

```go
func (s *server) buildProvision(p model.Player) provisionBundle
```

#### `checkCreativeOwnership`

checkCreativeOwnership — гейт spec_6 §5.5: базовый и оверлей-ролики креатива
принадлежат партнёру кампании. "" = ок, иначе (code, message, extra).

```go
func (s *server) checkCreativeOwnership(c model.Campaign) (string, string, map[string]any)
```

#### `currentPlanRevision`

currentPlanRevision — revision текущего бандла плеера (spec_7.2), как отдаёт /plan.

```go
func (s *server) currentPlanRevision(playerID string) (string, bool)
```

#### `dateOrToday`

dateOrToday читает параметр ?date из запроса; невалидный или отсутствующий → сегодня.

```go
func (s *server) dateOrToday(r *http.Request) string
```

#### `deleteAsset`

deleteAsset — DELETE /api/assets/{id}: проверяет, что ролик не используется
active/scheduled кампаниями, удаляет из БД, затем с диска (spec_6 §4.5).

```go
func (s *server) deleteAsset(w http.ResponseWriter, r *http.Request)
```

#### `deleteCampaign`

deleteCampaign — DELETE /api/campaigns/{id}: удаляет кампанию и освобождает
посуточные брони. Completed-кампании защищены от удаления (COMPLETED_IMMUTABLE).

```go
func (s *server) deleteCampaign(w http.ResponseWriter, r *http.Request)
```

#### `deletePartner`

deletePartner — DELETE /api/partners/{id}: удалить партнёра.
Гейт (spec_6 §4.5): у партнёра не должно остаться роликов и кампаний —
молчаливого каскада нет.

```go
func (s *server) deletePartner(w http.ResponseWriter, r *http.Request)
```

#### `deletePlayer`

deletePlayer — DELETE /api/players/{id}: удалить плеер из реестра.

```go
func (s *server) deletePlayer(w http.ResponseWriter, r *http.Request)
```

#### `gateCampaign`

gateCampaign прогоняет кампанию через движок конфликтов (spec_6 §5): собирает
ёмкости целевых плееров и существующие брони, возвращает отчёт + назначенные
позиции (для сохранения) + список неизвестных плееров.

```go
func (s *server) gateCampaign(c model.Campaign) (plan.Report, []model.CampaignTarget, []string, error)
```

#### `genPlayerID`

genPlayerID — GET /api/players/gen-id?from=<name>: subject-safe id-slug из имени
экрана с гарантией уникальности по реестру (spec_7.3 §3.1). Помощник формы:
оператор не подбирает допустимый id вручную.

```go
func (s *server) genPlayerID(w http.ResponseWriter, r *http.Request)
```

#### `getCampaign`

getCampaign — GET /api/campaigns/{id}: одна кампания целиком (с креативом и целями).

```go
func (s *server) getCampaign(w http.ResponseWriter, r *http.Request)
```

#### `getPlayer`

getPlayer — GET /api/players/{id}: один плеер по id.

```go
func (s *server) getPlayer(w http.ResponseWriter, r *http.Request)
```

#### `getPlayerRuntime`

getPlayerRuntime — GET /api/players/{id}/runtime: рантайм одного плеера.

```go
func (s *server) getPlayerRuntime(w http.ResponseWriter, r *http.Request)
```

#### `getProvision`

getProvision — GET /api/players/{id}/provision (spec_7.9 §4.1): конфиг-бандл
pull-плеера для переноса в его конфиг. Только для pull-плееров.

```go
func (s *server) getProvision(w http.ResponseWriter, r *http.Request)
```

#### `getSettings`

getSettings — GET /api/settings (spec_7.1 §5.2, spec_7.2 §3.2): TZ, коррекция
часов, публичный URL и горизонт плана. Источник истины — БД.

```go
func (s *server) getSettings(w http.ResponseWriter, _ *http.Request)
```

#### `getSync`

getSync — GET /api/players/{id}/sync: текущее состояние раздачи плеера.

```go
func (s *server) getSync(w http.ResponseWriter, r *http.Request)
```

#### `health`

health — GET /api/health: liveness check; возвращает статус, имя сервиса и версию.

```go
func (s *server) health(w http.ResponseWriter, _ *http.Request)
```

#### `limitReport`

limitReport — мягкий rate-cap на POST /report (spec_7.9 §5): сверх лимита → 429
+ Retry-After. Стоит после requirePlayerAuth, поэтому ключ (id) уже доверенный.

```go
func (s *server) limitReport(next http.Handler) http.Handler
```

#### `listAssets`

listAssets — GET /api/assets[?partnerId=]: медиатека; с partnerId — только
ролики этого партнёра (spec_6 §7, канонично для UI — /partners/{id}/assets).

```go
func (s *server) listAssets(w http.ResponseWriter, r *http.Request)
```

#### `listCampaigns`

listCampaigns — GET /api/campaigns: список всех кампаний с креативами и целями.

```go
func (s *server) listCampaigns(w http.ResponseWriter, _ *http.Request)
```

#### `listPartners`

listPartners — GET /api/partners: список всех партнёров, отсортированных по имени.

```go
func (s *server) listPartners(w http.ResponseWriter, _ *http.Request)
```

#### `listPlayers`

listPlayers — GET /api/players: список всех плееров реестра, отсортированных по имени.

```go
func (s *server) listPlayers(w http.ResponseWriter, _ *http.Request)
```

#### `listRuntime`

listRuntime — GET /api/runtime: рантайм по всему pull-парку (для дашборда).

```go
func (s *server) listRuntime(w http.ResponseWriter, _ *http.Request)
```

#### `listSync`

listSync — GET /api/sync: дашборд состояний по всем плеерам.

```go
func (s *server) listSync(w http.ResponseWriter, _ *http.Request)
```

#### `nudgePull`

nudgePull шлёт nudge pull-плеерам из списка затронутых (spec_7.3 §5); push-
плееры отфильтровываются. Не зависит от --auto-sync: nudge — это pull-путь
раздачи, а не push-удобство. Best-effort (Notifier не блокирует и не фатален).

```go
func (s *server) nudgePull(affected []string, reason string)
```

#### `occupancy`

occupancy — GET /api/occupancy?players=p1,p2&start=&end=[&exclude=cmp]:
брони позиций scheduled/active кампаний, пересекающиеся с периодом, по
каждому запрошенному экрану (матрица планнера, spec_6 §9.2). exclude —
редактируемая кампания (её собственные брони не считаются занятостью).

```go
func (s *server) occupancy(w http.ResponseWriter, r *http.Request)
```

#### `partnerAssets`

partnerAssets — GET /api/partners/{id}/assets: личная библиотека партнёра.

```go
func (s *server) partnerAssets(w http.ResponseWriter, r *http.Request)
```

#### `persistCampaign`

persistCampaign — общий путь создания/обновления: принудительный статус системы
→ гейт принадлежности контента → гейт конфликтов → сохранение → авто-раздача.

```go
func (s *server) persistCampaign(w http.ResponseWriter, c model.Campaign)
```

#### `pingPlayer`

pingPlayer — POST /api/players/{id}/ping: проверить доступность плеера сейчас
и обновить статус (spec_6 §4.1).

```go
func (s *server) pingPlayer(w http.ResponseWriter, r *http.Request)
```

#### `playerPlan`

playerPlan — GET /api/players/{id}/plan?from=YYYY-MM-DD: недельный бандл плана
плеера (spec_7.2 §4) для pull-раздачи. from по умолчанию — дата hub; горизонт —
из настроек. Медиа адресуются по sha256, serverTime — из hubclock (7.1).

```go
func (s *server) playerPlan(w http.ResponseWriter, r *http.Request)
```

#### `playerPlaylist`

playerPlaylist — GET /api/players/{id}/playlist?date=YYYY-MM-DD: собранный
рекламный плейлист плеера на день (spec_6 §6). date по умолчанию — сегодня.

```go
func (s *server) playerPlaylist(w http.ResponseWriter, r *http.Request)
```

#### `playerZones`

playerZones — POST /api/players/zones: живой список зон плеера по baseUrl.
Источник истины — БД плеера (его GET /api/zones, spec_4 §3.1): hub ничего не
кэширует, форма реестра всегда видит актуальные зоны. POST — чтобы apiToken
не попадал в URL и чтобы работало для ещё не сохранённого плеера.

```go
func (s *server) playerZones(w http.ResponseWriter, r *http.Request)
```

#### `provisionPlayer`

provisionPlayer загружает pull-плеера и лениво выдаёт токен, если его ещё нет
(плеер, созданный до 7.9-миграции). Пишет ошибку в w и возвращает ok=false.

```go
func (s *server) provisionPlayer(w http.ResponseWriter, id string) (model.Player, bool)
```

#### `pullOffline`

```go
func (s *server) pullOffline() time.Duration
```

#### `putSettings`

putSettings — PUT /api/settings (spec_7.1 §5.3, токен): частичное обновление
настроек. Невалидная TZ → 422 BAD_TIMEZONE; после записи — hubclock.Reload.

```go
func (s *server) putSettings(w http.ResponseWriter, r *http.Request)
```

#### `requireAdmin`

requireAdmin — жёсткий админский гейт (spec_7.9 §4.1): токен обязателен на
любой метод, включая GET. Для эндпоинтов, отдающих секреты (/provision,
/rotate-token) — иначе их GET читался бы без токена (requireToken пускает GET).
Пустой --api-token → открыто (dev), как и остальной админский API.

```go
func (s *server) requireAdmin(next http.Handler) http.Handler
```

#### `requireMediaAuth`

requireMediaAuth — гейт файл-сервера /media/* (spec_7.9 §3.3). Активен только
когда задан --media-token: тогда bearer обязан быть либо media-token, либо
валидным pull-токеном любого плеера парка («свой среди парка» — медиа не
секретны per-player). Анонимный доступ → 401. Без --media-token — открыт
(dev/доверенная сеть; превью admin грузятся <img>-тегами без заголовков).

```go
func (s *server) requireMediaAuth(next http.Handler) http.Handler
```

#### `requirePlayerAuth`

requirePlayerAuth — гейт per-player эндпоинтов (spec_7.9 §3.2): GET /plan и
POST /report. Bearer обязан совпасть с players[id].pull_token (constant-time).
Путь {id} и токен связаны: нет токена → 401; чужой/битый токен на своём {id} →
403. Плеер видит и трогает только своё.

```go
func (s *server) requirePlayerAuth(next http.Handler) http.Handler
```

#### `rotateToken`

rotateToken — POST /api/players/{id}/rotate-token (spec_7.9 §3.1): выдаёт новый
pull-токен, старый немедленно инвалидируется (плеер надо переконфигурировать).
Возвращает свежий конфиг-бандл.

```go
func (s *server) rotateToken(w http.ResponseWriter, r *http.Request)
```

#### `saveCampaign`

saveCampaign — POST /api/campaigns: создать/обновить кампанию.
Гейт конфликтов слотов (spec_6 §5) добавляется в T6.3.

```go
func (s *server) saveCampaign(w http.ResponseWriter, r *http.Request)
```

#### `saveCampaignID`

saveCampaignID — PUT /api/campaigns/{id}: id из пути авторитетнее тела.

```go
func (s *server) saveCampaignID(w http.ResponseWriter, r *http.Request)
```

#### `savePartner`

savePartner — POST /api/partners: создать/обновить партнёра (upsert по id).

```go
func (s *server) savePartner(w http.ResponseWriter, r *http.Request)
```

#### `savePlayer`

savePlayer — POST /api/players: создать/обновить (upsert по id).

```go
func (s *server) savePlayer(w http.ResponseWriter, r *http.Request)
```

#### `savePlayerID`

savePlayerID — PUT /api/players/{id}: id из пути авторитетнее тела.

```go
func (s *server) savePlayerID(w http.ResponseWriter, r *http.Request)
```

#### `serveOpenAPI`

serveOpenAPI — GET /api/openapi.yaml: отдаёт встроенную OpenAPI-спеку в формате YAML.

```go
func (s *server) serveOpenAPI(w http.ResponseWriter, _ *http.Request)
```

#### `serveReport`

serveReport — POST /api/players/{id}/report (spec_7.8 §4): приём снапшота
pull-плеера. Только для pull; сохраняет рантайм, ставит online, помечает
кампании дня active при подтверждённом воспроизведении.

```go
func (s *server) serveReport(w http.ResponseWriter, r *http.Request)
```

#### `serveTime`

serveTime — GET /api/time (spec_7.1 §5.1): текущее время hub как источник истины
для парка. Открыт (без токена), не кэшируется. Плеер держит offset по этому ответу.

```go
func (s *server) serveTime(w http.ResponseWriter, _ *http.Request)
```

#### `syncAll`

syncAll — POST /api/sync: раскатать весь парк.

```go
func (s *server) syncAll(w http.ResponseWriter, r *http.Request)
```

#### `syncPlayer`

syncPlayer — POST /api/players/{id}/sync: раскатать собранный плейлист на плеер
(spec_6 §8). Возвращает итоговое sync_state (status: synced|failed).

```go
func (s *server) syncPlayer(w http.ResponseWriter, r *http.Request)
```

#### `toRuntimeView`

```go
func (s *server) toRuntimeView(rt model.PlayerRuntime, now time.Time) runtimeView
```

#### `today`

today возвращает текущую дату hub в формате "YYYY-MM-DD" (spec_7.1: TZ парка +
ручной сдвиг через hubclock).

```go
func (s *server) today() string
```

#### `triggerResync`

triggerResync — фоновая раздача затронутых push-плееров при изменении кампании
(spec_6 §8, «on change»). Включается флагом --auto-sync. Pull-плееры distribute
пропускает (spec_7.2) — им уходит nudge (см. nudgePull).

```go
func (s *server) triggerResync(players []string)
```

#### `uploadAsset`

uploadAsset — POST /api/assets (multipart, partnerId обязателен): загрузка
ролика в библиотеку партнёра (spec_6 §4.5/§7). Файл сохраняется «как есть»
(плеер нормализует при приёме) + probe/sha256/thumb.

```go
func (s *server) uploadAsset(w http.ResponseWriter, r *http.Request)
```

#### `upsertPlayer`

upsertPlayer нормализует плеер, проверяет уникальность имени и адреса и сохраняет.
Реестр hub — единая точка истины: два плеера не могут иметь одинаковый baseUrl или имя.

```go
func (s *server) upsertPlayer(w http.ResponseWriter, p model.Player)
```

#### `validateHandler`

validateHandler — POST /api/campaigns/validate: dry-run гейта (spec_6 §5.3).
Возвращает поплеерный отчёт с предлагаемыми позициями, без записи.

```go
func (s *server) validateHandler(w http.ResponseWriter, r *http.Request)
```

### `slotBooking`

slotBooking — кто держит позицию в конкретный день (посуточная модель).

```go
type slotBooking struct {
	SlotPos     int    `json:"slotPos"`
	Date        string `json:"date"` // YYYY-MM-DD
	CampaignID  string `json:"campaignId"`
	PartnerID   string `json:"partnerId"`
	PartnerName string `json:"partnerName"`
}
```

## Функции пакета

### `Router`

Router собирает корневой http.Handler: /api/* + /media/* + admin-SPA.

```go
func Router(d Deps) http.Handler
```

### `apidocsHandler`

apidocsHandler отдаёт встроенный Swagger UI из apidocs/ embed.FS.

```go
func apidocsHandler() http.Handler
```

### `bearerToken`

bearerToken извлекает токен из заголовка Authorization (с префиксом "Bearer " или без).

```go
func bearerToken(header string) string
```

### `ctEq`

ctEq — constant-time сравнение строк (защита от тайминг-атак на токен).

```go
func ctEq(a, b string) bool
```

### `decodeJSON`

decodeJSON разбирает JSON из тела запроса в v; неизвестные поля — ошибка.

```go
func decodeJSON(r *http.Request, v any) error
```

### `distinctPlayers`

distinctPlayers выбирает уникальные playerID из списка целей кампании.

```go
func distinctPlayers(ts []model.CampaignTarget) []string
```

### `ensurePullToken`

ensurePullToken генерирует pull-токен для pull-плеера, если его ещё нет
(spec_7.9 §3.1). push-плеерам токен не нужен (hub сам к ним ходит).

```go
func ensurePullToken(p *model.Player)
```

### `flattenAssigned`

flattenAssigned разворачивает поплеерный отчёт в плоский список CampaignTarget.

```go
func flattenAssigned(r plan.Report) []model.CampaignTarget
```

### `genToken`

genToken возвращает крипто-стойкий hex-токен (32 байта → 64 hex-символа).
Используется как per-player pull-токен (spec_7.9 §3.1).

```go
func genToken() string
```

### `normBaseURL`

normBaseURL нормализует адрес для сравнения на дубли: регистр и хвостовые "/"
не считаются отличием.

```go
func normBaseURL(u string) string
```

### `parseDate`

parseDate парсит строку "YYYY-MM-DD" в time.Time.

```go
func parseDate(s string) (time.Time, error)
```

### `pingResult`

pingResult пингует плеер и возвращает (status, lastSeen*).

```go
func pingResult(r *http.Request, p model.Player) (string, *time.Time)
```

### `randHex`

randHex генерирует n случайных байт, возвращает их hex-представление.

```go
func randHex(n int) string
```

### `requireToken`

requireToken — bearer-аутентификация мутаций (как spec_2 §6). Чтения открыты.

```go
func requireToken(token string) func(http.Handler) http.Handler
```

### `serverTime`

serverTime строит снимок времени hub (spec_7.1 §5.1) — отдаётся GET /api/time и
вкладывается в бандл плана (spec_7.2 §4).

```go
func serverTime(c *hubclock.Clock) model.ServerTime
```

### `shortRand`

shortRand — короткий псевдослучайный суффикс для фолбэка пустого имени.

```go
func shortRand() string
```

### `slugify`

slugify превращает имя в subject-safe slug: транслит → нижний регистр →
не-[a-z0-9] в дефисы (схлопнуты) → обрезка по краям. Результат валиден под
notify.ValidPlayerID (или пуст, если из имени ничего не осталось).

```go
func slugify(name string) string
```

### `validateCampaign`

validateCampaign нормализует и проверяет кампанию; "" = ок, иначе текст ошибки.

```go
func validateCampaign(c *model.Campaign) string
```

### `writeAPIError`

writeAPIError — структурированная ошибка с машинным кодом (как spec_2 §5) и
произвольными доп. полями (напр. поплеерный отчёт конфликтов).

```go
func writeAPIError(w http.ResponseWriter, status int, code, msg string, extra map[string]any)
```

### `writeError`

writeError пишет простой JSON {"error": msg} с указанным статусом.

```go
func writeError(w http.ResponseWriter, status int, msg string)
```

### `writeJSON`

writeJSON сериализует v как JSON и записывает с указанным HTTP-статусом.

```go
func writeJSON(w http.ResponseWriter, status int, v any)
```

