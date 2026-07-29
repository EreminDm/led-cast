package store

// Расщеплённое владение паролем (spec_18 §5.2) и удаление контура (§9.6).
//
// Главный тест здесь — TestTempHashNotReappliedAfterUserChange: он закрывает
// сценарий, ради которого вообще заведена эпоха.

import (
	"path/filepath"
	"testing"
	"time"

	"ledcasthub/internal/model"
)

func applyOne(t *testing.T, st *Store, a AccountUpdate) SyncResult {
	t.Helper()
	res, err := st.ApplyAccounts([]AccountUpdate{a}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// TestApplyCreatesAccount — новая учётка из суперадминки требует смены пароля.
func TestApplyCreatesAccount(t *testing.T) {
	st := openTemp(t)
	tenant := st.DefaultTenantID()

	applyOne(t, st, AccountUpdate{
		ID: "u_1", TenantID: tenant, Login: "ops", Role: model.RoleOperator,
		Status: model.UserActive, PwEpoch: 1, TempHash: "хэш-временного", Rev: 5,
	})

	u, err := st.GetUser("u_1")
	if err != nil {
		t.Fatal(err)
	}
	if u.PasswordHash != "хэш-временного" {
		t.Errorf("хэш = %q", u.PasswordHash)
	}
	if !u.MustChange {
		t.Error("must_change=false — первый вход не потребует смены")
	}
	if u.Origin != model.OriginSuperadmin {
		t.Errorf("origin = %q, ожидался superadmin", u.Origin)
	}
}

// TestTempHashNotReappliedAfterUserChange — ГЛАВНЫЙ тест §5.2.
//
// Клиент сменил пароль; суперадминка присылает ту же строку заново (обычная
// синхронизация без сброса). Временный хэш НЕ должен переприменяться — иначе
// пароль клиента молча откатился бы к временному, и это выглядело бы как
// «система сама сбросила мне пароль».
func TestTempHashNotReappliedAfterUserChange(t *testing.T) {
	st := openTemp(t)
	tenant := st.DefaultTenantID()
	acc := AccountUpdate{
		ID: "u_1", TenantID: tenant, Login: "ops", Role: model.RoleOperator,
		Status: model.UserActive, PwEpoch: 1, TempHash: "временный", Rev: 5,
	}
	applyOne(t, st, acc)

	// Клиент задал свой пароль: эпоха НЕ двигается (SetUserPassword её не трогает).
	if err := st.SetUserPassword("u_1", "выбранный-клиентом"); err != nil {
		t.Fatal(err)
	}

	// Та же учётка приезжает снова — например, у неё сменили роль.
	acc.Role = model.RoleViewer
	acc.Rev = 6
	applyOne(t, st, acc)

	u, err := st.GetUser("u_1")
	if err != nil {
		t.Fatal(err)
	}
	if u.PasswordHash != "выбранный-клиентом" {
		t.Fatalf("пароль клиента затёрт временным: %q — эпоха не защитила", u.PasswordHash)
	}
	if u.MustChange {
		t.Error("must_change снова взведён без сброса")
	}
	if u.Role != model.RoleViewer {
		t.Errorf("роль не применилась: %q — жизненным циклом владеет суперадминка", u.Role)
	}
}

// TestEpochBumpAppliesTempHash — а вот при СБРОСЕ (эпоха выросла) временный
// хэш обязан примениться, сессии — погаснуть.
func TestEpochBumpAppliesTempHash(t *testing.T) {
	st := openTemp(t)
	tenant := st.DefaultTenantID()
	acc := AccountUpdate{
		ID: "u_1", TenantID: tenant, Login: "ops", Role: model.RoleOperator,
		Status: model.UserActive, PwEpoch: 1, TempHash: "первый", Rev: 5,
	}
	applyOne(t, st, acc)
	if err := st.SetUserPassword("u_1", "выбранный-клиентом"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := st.CreateSession(model.UserSession{
		TokenHash: "живая-сессия", UserID: "u_1",
		CreatedAt: now.UTC().Format(time.RFC3339), LastSeen: now.UTC().Format(time.RFC3339),
		ExpiresAt: now.Add(time.Hour).UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}

	// Сброс: эпоха выросла.
	acc.PwEpoch = 2
	acc.TempHash = "новый-временный"
	acc.Rev = 7
	res := applyOne(t, st, acc)

	u, err := st.GetUser("u_1")
	if err != nil {
		t.Fatal(err)
	}
	if u.PasswordHash != "новый-временный" {
		t.Errorf("сброс не применился: %q", u.PasswordHash)
	}
	if !u.MustChange {
		t.Error("после сброса не требуется смена пароля")
	}
	if res.PasswordsReset != 1 {
		t.Errorf("сбросов насчитано %d, ожидался 1", res.PasswordsReset)
	}
	if _, err := st.Session("живая-сессия", now, time.Hour); err == nil {
		t.Error("сессия пережила сброс пароля — угонщик остался бы внутри")
	}
}

// TestDisableKillsSessionsOnSync — отключение из суперадминки выбрасывает сразу.
func TestDisableKillsSessionsOnSync(t *testing.T) {
	st := openTemp(t)
	tenant := st.DefaultTenantID()
	acc := AccountUpdate{
		ID: "u_1", TenantID: tenant, Login: "ops", Role: model.RoleOperator,
		Status: model.UserActive, PwEpoch: 1, TempHash: "x", Rev: 1,
	}
	applyOne(t, st, acc)
	now := time.Now()
	if err := st.CreateSession(model.UserSession{
		TokenHash: "s1", UserID: "u_1",
		CreatedAt: now.UTC().Format(time.RFC3339), LastSeen: now.UTC().Format(time.RFC3339),
		ExpiresAt: now.Add(time.Hour).UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	acc.Status = model.UserDisabled
	acc.Rev = 2
	applyOne(t, st, acc)

	if _, err := st.Session("s1", now, time.Hour); err == nil {
		t.Error("сессия отключённой учётки жива")
	}
}

// TestSyncRevRoundTrip — ревизия переживает перезапуск.
func TestSyncRevRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSyncRev(431, time.Now()); err != nil {
		t.Fatal(err)
	}
	st.Close()

	st2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	got, err := st2.SyncRev()
	if err != nil {
		t.Fatal(err)
	}
	if got != 431 {
		t.Errorf("ревизия = %d, ожидалась 431 — изменения бы переприменились", got)
	}
}

// TestDeleteTenantKeepsJournalAndTombstone — удаление сносит данные, но
// оставляет журнал и надгробие (§9.6).
func TestDeleteTenantKeepsJournalAndTombstone(t *testing.T) {
	st := openTemp(t)
	tenant := st.DefaultTenantID()
	sc := st.For(tenant)

	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(sc.SavePlayer(model.Player{ID: "scr-1", Name: "Экран", AdSlots: 14}))
	must(sc.SavePartner(model.Partner{ID: "p-1", Name: "Партнёр"}))
	must(sc.SaveAsset(model.Asset{ID: "a-1", PartnerID: "p-1", Kind: "video", Path: "lib/a-1.mp4"}))
	must(sc.SaveCampaign(model.Campaign{
		ID: "c-1", Name: "Кампания", PartnerID: "p-1",
		StartDate: "2026-07-01", EndDate: "2026-07-31", SlotsPerPlayer: 1,
	}))
	must(st.AddEvent(model.HubEvent{TenantID: tenant, Kind: model.EventLoginOK, Detail: "до удаления"}))

	sum, err := st.TenantSummaryFor(tenant)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Players != 1 || sum.Campaigns != 1 || sum.Assets != 1 || sum.Partners != 1 {
		t.Fatalf("сводка неверна: %+v", sum)
	}
	if len(sum.MediaFiles) == 0 {
		t.Error("сводка не собрала пути файлов — их некому будет удалить")
	}

	must(st.DeleteTenantData(tenant, time.Now()))

	if n, _ := st.CountPlayers(tenant); n != 0 {
		t.Errorf("экраны остались: %d", n)
	}
	// Надгробие: строка есть, статус deleted.
	tn, err := st.GetTenant(tenant)
	if err != nil {
		t.Fatalf("строка тенанта исчезла — события будут ссылаться в никуда: %v", err)
	}
	if tn.Status != model.TenantDeleted {
		t.Errorf("статус = %q, ожидался deleted", tn.Status)
	}
	// Журнал append-only: переживает удаление.
	events, err := st.Events(tenant, 50)
	if err != nil {
		t.Fatal(err)
	}
	var before, after bool
	for _, e := range events {
		if e.Detail == "до удаления" {
			before = true
		}
		if e.Kind == model.EventTenantDeleted {
			after = true
		}
	}
	if !before {
		t.Error("журнал стёрт удалением — контракт append-only нарушен")
	}
	if !after {
		t.Error("само удаление не записано в журнал")
	}
}

// TestApplyTenantsQuota — квота приезжает и сохраняется.
func TestApplyTenantsQuota(t *testing.T) {
	st := openTemp(t)
	tenant := st.DefaultTenantID()

	if _, err := st.ApplyTenants([]TenantUpdate{
		{ID: tenant, Name: "SuccessMarket (test)", Status: "active", ScreenQuota: 4},
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	tn, err := st.GetTenant(tenant)
	if err != nil {
		t.Fatal(err)
	}
	if tn.ScreenQuota != 4 {
		t.Errorf("квота = %d, ожидалась 4", tn.ScreenQuota)
	}

	// Клиент, помеченный к удалению, в хабе числится заблокированным до тех
	// пор, пока данные не снесены: входы закрыты, экраны работают (§9.4).
	if _, err := st.ApplyTenants([]TenantUpdate{
		{ID: tenant, Name: "SuccessMarket (test)", Status: "deleted", ScreenQuota: 4},
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	tn, _ = st.GetTenant(tenant)
	if tn.Status != model.TenantSuspended {
		t.Errorf("статус = %q, ожидался suspended до фактического удаления", tn.Status)
	}
}

// TestTombstoneSurvivesSync — надгробие удалённого контура необратимо.
//
// Регрессия, найденная на живом прогоне: ApplyTenants возвращал статус в
// suspended (потому что суперадминка присылает «deleted», а хаб до сноса
// держит suspended), и снос запускался каждый цикл заново — журнал засорялся
// событием удаления раз в минуту, а новые данные клиента исчезали бы молча.
func TestTombstoneSurvivesSync(t *testing.T) {
	st := openTemp(t)
	tenant := st.DefaultTenantID()

	if err := st.DeleteTenantData(tenant, time.Now()); err != nil {
		t.Fatal(err)
	}
	// Суперадминка продолжает присылать «deleted» — снос она не отменяет.
	if _, err := st.ApplyTenants([]TenantUpdate{
		{ID: tenant, Name: "Клиент", Status: "deleted", ScreenQuota: 3},
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	tn, err := st.GetTenant(tenant)
	if err != nil {
		t.Fatal(err)
	}
	if tn.Status != model.TenantDeleted {
		t.Fatalf("надгробие затёрто в %q — снос запустится повторно", tn.Status)
	}
}

// TestOrphanTenantDetected — клиент с данными, которого суперадминка не знает,
// обязан быть обнаружен (spec_18 §12).
//
// Это ловушка боевого обновления: если не передали LEDCAST_SEED_TENANT_UID,
// хаб заводит посевного клиента со своим идентификатором, синхронизация
// добавляет второго с тем же именем, и человек входит в ПУСТОЙ контур, считая,
// что данные пропали. Отказ обязан быть громким.
func TestOrphanTenantDetected(t *testing.T) {
	st := openTemp(t)
	seed := st.DefaultTenantID()
	if err := st.For(seed).SavePlayer(model.Player{ID: "legacy", Name: "Старый", AdSlots: 14}); err != nil {
		t.Fatal(err)
	}
	// Суперадминка знает совсем другой контур.
	if err := st.SaveTenant(model.Tenant{ID: "t_KNOWN", Name: "Из суперадминки"}); err != nil {
		t.Fatal(err)
	}

	orphans, err := st.OrphanTenants(map[string]bool{"t_KNOWN": true})
	if err != nil {
		t.Fatal(err)
	}
	if len(orphans) != 1 {
		t.Fatalf("осиротевших найдено %d, ожидался 1 (%+v)", len(orphans), orphans)
	}
	if orphans[0].ID != seed || orphans[0].Players != 1 {
		t.Errorf("не тот клиент: %+v", orphans[0])
	}

	// Пустой контур без пары ничего не ломает — о нём молчим.
	if err := st.SaveTenant(model.Tenant{ID: "t_EMPTY", Name: "Пустой"}); err != nil {
		t.Fatal(err)
	}
	orphans, err = st.OrphanTenants(map[string]bool{"t_KNOWN": true, seed: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(orphans) != 0 {
		t.Errorf("пустой контур без пары попал в предупреждения: %+v", orphans)
	}
}
