package store

import (
	"path/filepath"
	"strings"
	"testing"

	"ledcasthub/internal/model"
)

// TestSeedTenantCreated — на чистой базе появляется ровно один посевной клиент.
func TestSeedTenantCreated(t *testing.T) {
	st := openTemp(t)

	ts, err := st.ListTenants()
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 1 {
		t.Fatalf("тенантов %d, ожидался 1", len(ts))
	}
	if !strings.HasPrefix(ts[0].ID, "t_") {
		t.Errorf("идентификатор тенанта = %q, ожидался префикс t_", ts[0].ID)
	}
	if ts[0].ScreenQuota != model.ScreenQuotaUnknown {
		t.Errorf("квота = %d, у нового тенанта она обязана быть неизвестной (%d)",
			ts[0].ScreenQuota, model.ScreenQuotaUnknown)
	}
	if st.DefaultTenantID() != ts[0].ID {
		t.Errorf("DefaultTenantID = %q, ожидался %q", st.DefaultTenantID(), ts[0].ID)
	}
}

// TestSeedTenantNameFromEnv — имя посевного клиента берётся из окружения.
func TestSeedTenantNameFromEnv(t *testing.T) {
	t.Setenv("LEDCAST_SEED_TENANT", "SuccessMarket (test)")
	t.Setenv("LEDCAST_SEED_TENANT_UID", "t_7K4NP9WQ2MXR")
	st := openTemp(t)

	ts, err := st.ListTenants()
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 1 || ts[0].Name != "SuccessMarket (test)" || ts[0].ID != "t_7K4NP9WQ2MXR" {
		t.Fatalf("посевной тенант = %+v, ожидался SuccessMarket (test) / t_7K4NP9WQ2MXR", ts)
	}
}

// TestNewRowsGetTenant — объекты, созданные кодом без Scoped, всё равно получают
// владельца. Это держит инвариант «строк без тенанта не бывает» непрерывно,
// пока T18.2 не переведёт хендлеры на Scoped.
func TestNewRowsGetTenant(t *testing.T) {
	st := openTemp(t)
	want := st.DefaultTenantID()

	if err := scopedOf(st).SavePlayer(model.Player{ID: "scr-1", Name: "Экран 1"}); err != nil {
		t.Fatal(err)
	}
	if err := scopedOf(st).SavePartner(model.Partner{ID: "p-1", Name: "Партнёр"}); err != nil {
		t.Fatal(err)
	}
	if err := scopedOf(st).SaveAsset(model.Asset{ID: "a-1", PartnerID: "p-1", Kind: "video", Path: "lib/a-1.mp4"}); err != nil {
		t.Fatal(err)
	}
	if err := scopedOf(st).SaveCampaign(model.Campaign{
		ID: "c-1", Name: "Кампания", PartnerID: "p-1",
		StartDate: "2026-07-01", EndDate: "2026-07-31", SlotsPerPlayer: 1,
	}); err != nil {
		t.Fatal(err)
	}

	pl, err := scopedOf(st).GetPlayer("scr-1")
	if err != nil {
		t.Fatal(err)
	}
	if pl.TenantID != want {
		t.Errorf("player.tenant_id = %q, ожидался %q", pl.TenantID, want)
	}
	pa, err := scopedOf(st).GetPartner("p-1")
	if err != nil {
		t.Fatal(err)
	}
	if pa.TenantID != want {
		t.Errorf("partner.tenant_id = %q, ожидался %q", pa.TenantID, want)
	}
	as, err := scopedOf(st).GetAsset("a-1")
	if err != nil {
		t.Fatal(err)
	}
	if as.TenantID != want {
		t.Errorf("asset.tenant_id = %q, ожидался %q", as.TenantID, want)
	}
	c, err := scopedOf(st).GetCampaign("c-1")
	if err != nil {
		t.Fatal(err)
	}
	if c.TenantID != want {
		t.Errorf("campaign.tenant_id = %q, ожидался %q", c.TenantID, want)
	}

	if err := st.verifyTenancy(); err != nil {
		t.Errorf("проверка целостности провалилась на свежих данных: %v", err)
	}
}

// TestSaveDoesNotMoveTenant — правка объекта не переносит его между клиентами.
//
// Главный регрессионный тест решения из SavePlayer: tenant_id намеренно
// отсутствует в ON CONFLICT. Если он туда попадёт, обычное сохранение формы
// экрана начнёт уводить экраны в чужой контур.
func TestSaveDoesNotMoveTenant(t *testing.T) {
	st := openTemp(t)
	home := st.DefaultTenantID()

	if err := st.SaveTenant(model.Tenant{ID: "t_OTHER", Name: "Чужой"}); err != nil {
		t.Fatal(err)
	}
	if err := scopedOf(st).SavePlayer(model.Player{ID: "scr-1", Name: "Экран 1"}); err != nil {
		t.Fatal(err)
	}
	// Повторное сохранение с чужим тенантом — как если бы его подсунули снаружи.
	if err := scopedOf(st).SavePlayer(model.Player{ID: "scr-1", Name: "Переименован", TenantID: "t_OTHER"}); err != nil {
		t.Fatal(err)
	}

	pl, err := scopedOf(st).GetPlayer("scr-1")
	if err != nil {
		t.Fatal(err)
	}
	if pl.Name != "Переименован" {
		t.Errorf("имя не обновилось: %q", pl.Name)
	}
	if pl.TenantID != home {
		t.Errorf("экран уехал к чужому клиенту: tenant_id = %q, ожидался %q", pl.TenantID, home)
	}
}

// TestBackfillLegacyRows — строки, оставшиеся от одноклиентской эпохи, получают
// посевного владельца при следующем открытии базы. Это и есть §12 на продовых
// данных: экраны и кампании существуют, тенанта у них нет.
func TestBackfillLegacyRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := scopedOf(st).SavePlayer(model.Player{ID: "scr-1", Name: "Экран 1"}); err != nil {
		t.Fatal(err)
	}
	if err := scopedOf(st).SaveCampaign(model.Campaign{
		ID: "c-1", Name: "Кампания", StartDate: "2026-07-01", EndDate: "2026-07-31",
	}); err != nil {
		t.Fatal(err)
	}
	// Откатываем в дотенантное состояние: строки есть, владельца нет.
	for _, q := range []string{
		`UPDATE players SET tenant_id = ''`,
		`UPDATE campaigns SET tenant_id = ''`,
	} {
		if _, err := st.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	st.Close()

	st2, err := Open(path)
	if err != nil {
		t.Fatalf("открытие базы с дотенантными строками провалилось: %v", err)
	}
	defer st2.Close()

	pl, err := scopedOf(st2).GetPlayer("scr-1")
	if err != nil {
		t.Fatal(err)
	}
	if pl.TenantID == "" {
		t.Error("экран остался без владельца после бэкофилла")
	}
	c, err := scopedOf(st2).GetCampaign("c-1")
	if err != nil {
		t.Fatal(err)
	}
	if c.TenantID != pl.TenantID {
		t.Errorf("кампания и экран достались разным клиентам: %q vs %q", c.TenantID, pl.TenantID)
	}
}

// TestVerifyTenancyCatchesOrphan — проверка целостности действительно ловит
// объект-невидимку, а не просто существует.
func TestVerifyTenancyCatchesOrphan(t *testing.T) {
	st := openTemp(t)
	if err := scopedOf(st).SavePlayer(model.Player{ID: "scr-1", Name: "Экран 1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE players SET tenant_id = '' WHERE id = 'scr-1'`); err != nil {
		t.Fatal(err)
	}
	err := st.verifyTenancy()
	if err == nil {
		t.Fatal("проверка целостности пропустила строку без тенанта")
	}
	if !strings.Contains(err.Error(), "players") {
		t.Errorf("ошибка не называет таблицу: %v", err)
	}
}

// TestSeedSkippedWhenTenantsExist — посев не срабатывает на базе, которая уже
// живёт многоклиентской жизнью. Иначе «ещё один тенант по умолчанию» молча
// растащил бы чужие объекты по неверным владельцам.
func TestSeedSkippedWhenTenantsExist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "multi.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveTenant(model.Tenant{ID: "t_SECOND", Name: "Второй"}); err != nil {
		t.Fatal(err)
	}
	first := st.DefaultTenantID()
	st.Close()

	st2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()

	ts, err := st2.ListTenants()
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 2 {
		t.Fatalf("тенантов стало %d, ожидалось 2 — посев сработал повторно", len(ts))
	}
	if st2.DefaultTenantID() != first {
		t.Errorf("посевной тенант сменился: %q → %q", first, st2.DefaultTenantID())
	}
}
