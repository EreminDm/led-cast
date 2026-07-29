package store

// Область видимости клиента (spec_18 §6.2).
//
// ГЛАВНАЯ ИДЕЯ ФАЙЛА: тенант — это ТИП, а не аргумент.
//
// Тенантные методы существуют только здесь и только на *Scoped, который несёт
// клиента в себе и подставляет его сам. На *Store их экспортируемых версий нет:
// хендлер, забывший про область видимости, не компилируется — ему просто
// неоткуда взять данные.
//
// Это не стилистическое предпочтение. В хабе ~50 маршрутов, и схема, где каждый
// помнит про WHERE tenant_id = ?, протекает не «если», а «когда» — на первом же
// эндпоинте, написанном через полгода человеком, который спеку не читал. Цена
// промаха — клиент видит коммерческий контур конкурента.
//
// Что осталось экспортированным на *Store — короткий и проверяемый список
// (§6.3): PlayerIDByToken и TenantOfPlayer (аутентификация плеера, тенант ещё
// неизвестен), UserByLogin и сессии (вход), SetLicenseVerdict (ретрансляция
// хартбита), AddEvent (журнал), работа с тенантами. Новый метод в этом списке
// требует строки в §6.3 — список короткий именно затем, чтобы его можно было
// прочитать глазами на ревью целиком.

import (
	"time"

	"ledcasthub/internal/model"
	"ledcasthub/internal/plan"
)

// Scoped — представление хранилища, замкнутое на одного клиента.
type Scoped struct {
	s        *Store
	tenantID string
}

// For возвращает представление для тенанта — единственный способ получить Scoped.
//
// Паникует на пустом тенанте намеренно. Пустая строка прошла бы во все запросы
// как обычное значение и не нашла бы ничего (строк с пустым тенантом не бывает,
// §11.2) — то есть проявилась бы как «данные пропали», а не как ошибка. Это
// худший из возможных отказов: он выглядит как потеря данных клиента. Лучше
// упасть в тот момент, когда ошибка ещё видна в стеке.
func (s *Store) For(tenantID string) *Scoped {
	if tenantID == "" {
		panic("store: For с пустым тенантом — область видимости не определена (spec_18 §6.2)")
	}
	return &Scoped{s: s, tenantID: tenantID}
}

// TenantID — клиент, на которого замкнуто представление.
func (sc *Scoped) TenantID() string { return sc.tenantID }

// Unscoped даёт доступ к межтенантным методам (§6.3).
//
// Существует затем, чтобы такие обращения были ВИДНЫ на ревью: `sc.Unscoped()`
// в диффе — это флажок «здесь выходят за пределы клиента, проверь зачем».
func (sc *Scoped) Unscoped() *Store { return sc.s }

// --- Плееры (spec_6 §4.1) ---

func (sc *Scoped) ListPlayers() ([]model.Player, error) { return sc.s.listPlayers(sc.tenantID) }

func (sc *Scoped) GetPlayer(id string) (model.Player, error) {
	return sc.s.getPlayer(sc.tenantID, id)
}

func (sc *Scoped) SavePlayer(p model.Player) error { return sc.s.savePlayer(sc.tenantID, p) }

func (sc *Scoped) DeletePlayer(id string) error { return sc.s.deletePlayer(sc.tenantID, id) }

func (sc *Scoped) SetPlayerStatus(id, status string, seen *time.Time) error {
	return sc.s.setPlayerStatus(sc.tenantID, id, status, seen)
}

func (sc *Scoped) SetPullToken(id, token string) error {
	return sc.s.setPullToken(sc.tenantID, id, token)
}

// CountPlayers — сколько экранов у клиента (левая часть проверки квоты, §9.5).
func (sc *Scoped) CountPlayers() (int, error) { return sc.s.CountPlayers(sc.tenantID) }

// --- Партнёры и медиатека (spec_6 §4.5, §7) ---

func (sc *Scoped) ListPartners() ([]model.Partner, error) { return sc.s.listPartners(sc.tenantID) }

func (sc *Scoped) GetPartner(id string) (model.Partner, error) {
	return sc.s.getPartner(sc.tenantID, id)
}

func (sc *Scoped) SavePartner(p model.Partner) error { return sc.s.savePartner(sc.tenantID, p) }

func (sc *Scoped) DeletePartner(id string) error { return sc.s.deletePartner(sc.tenantID, id) }

func (sc *Scoped) PartnerInUse(id string) (assets, campaigns int, err error) {
	return sc.s.partnerInUse(sc.tenantID, id)
}

func (sc *Scoped) ListAssets(partnerID string) ([]model.Asset, error) {
	return sc.s.listAssets(sc.tenantID, partnerID)
}

func (sc *Scoped) GetAsset(id string) (model.Asset, error) { return sc.s.getAsset(sc.tenantID, id) }

func (sc *Scoped) SaveAsset(a model.Asset) error { return sc.s.saveAsset(sc.tenantID, a) }

func (sc *Scoped) DeleteAsset(id string) error { return sc.s.deleteAsset(sc.tenantID, id) }

func (sc *Scoped) AssetInUse(id string) ([]string, error) { return sc.s.assetInUse(sc.tenantID, id) }

// --- Кампании (spec_6 §4.2) ---

func (sc *Scoped) ListCampaigns() ([]model.Campaign, error) { return sc.s.listCampaigns(sc.tenantID) }

func (sc *Scoped) GetCampaign(id string) (model.Campaign, error) {
	return sc.s.getCampaign(sc.tenantID, id)
}

func (sc *Scoped) SaveCampaign(c model.Campaign) error { return sc.s.saveCampaign(sc.tenantID, c) }

func (sc *Scoped) DeleteCampaign(id string) error { return sc.s.deleteCampaign(sc.tenantID, id) }

func (sc *Scoped) SetCampaignStatus(id, status string) error {
	return sc.s.setCampaignStatus(sc.tenantID, id, status)
}

func (sc *Scoped) MarkCampaignsActive(ids []string) error {
	return sc.s.markCampaignsActive(sc.tenantID, ids)
}

func (sc *Scoped) MarkCampaignsCompleted(today string) error {
	return sc.s.markCampaignsCompleted(sc.tenantID, today)
}

func (sc *Scoped) BookingsForPlayers(playerIDs []string, excludeCampaignID, start, end string) ([]plan.Booking, error) {
	return sc.s.bookingsForPlayers(sc.tenantID, playerIDs, excludeCampaignID, start, end)
}

// --- Компиляция плана (spec_7.2) ---

func (sc *Scoped) CompilePlaylist(playerID, date string) (model.CompiledPlaylist, error) {
	return sc.s.compilePlaylist(sc.tenantID, playerID, date)
}

func (sc *Scoped) CompileBundle(playerID, from string, horizonDays int, publicBaseURL string) (model.PlanBundle, error) {
	return sc.s.compileBundle(sc.tenantID, playerID, from, horizonDays, publicBaseURL)
}

// --- Раздача (spec_6 §8) ---

func (sc *Scoped) PlayerAssetID(playerID, hubAssetID string) (string, bool, error) {
	return sc.s.playerAssetID(sc.tenantID, playerID, hubAssetID)
}

func (sc *Scoped) SavePlayerAsset(playerID, hubAssetID, playerAssetID, sha string) error {
	return sc.s.savePlayerAsset(sc.tenantID, playerID, hubAssetID, playerAssetID, sha)
}

func (sc *Scoped) SetSyncState(st model.SyncState) error {
	return sc.s.setSyncState(sc.tenantID, st)
}

func (sc *Scoped) GetSyncState(playerID string) (model.SyncState, error) {
	return sc.s.getSyncState(sc.tenantID, playerID)
}

func (sc *Scoped) ListSyncStates() ([]model.SyncState, error) {
	return sc.s.listSyncStates(sc.tenantID)
}

// --- Рантайм парка (spec_7.8) ---

func (sc *Scoped) UpsertRuntime(rt model.PlayerRuntime) error {
	return sc.s.upsertRuntime(sc.tenantID, rt)
}

func (sc *Scoped) GetRuntime(playerID string) (model.PlayerRuntime, bool, error) {
	return sc.s.getRuntime(sc.tenantID, playerID)
}

func (sc *Scoped) ListRuntime() ([]model.PlayerRuntime, error) {
	return sc.s.listRuntime(sc.tenantID)
}

func (sc *Scoped) CampaignIDsForPlayerDate(playerID, date string) ([]string, error) {
	return sc.s.campaignIDsForPlayerDate(sc.tenantID, playerID, date)
}

// --- Глобальное, доступное клиенту на чтение ---

// GetSettings — настройки парка. Общие на хаб и клиенту не принадлежат
// (spec_18 §8.1): здесь только чтение, запись остаётся у владельца.
func (sc *Scoped) GetSettings() (model.Settings, error) { return sc.s.GetSettings() }

// Events — лента журнала клиента (§7.5).
func (sc *Scoped) Events(limit int) ([]model.HubEvent, error) {
	return sc.s.Events(sc.tenantID, limit)
}

// ListUsers — учётки клиента (§9.3).
func (sc *Scoped) ListUsers() ([]model.User, error) { return sc.s.ListUsers(sc.tenantID) }

// Tenant — карточка самого клиента.
func (sc *Scoped) Tenant() (model.Tenant, error) { return sc.s.GetTenant(sc.tenantID) }
