// Package accounts — синхронизация учёток и состояния клиентов с суперадминкой
// (spec_18 §5.3) и исполнение отложенного удаления контура (§9.6).
//
// ДЕГРАДАЦИЯ ОБЯЗАТЕЛЬНА. Сервис недоступен — хаб продолжает пускать людей по
// последнему известному состоянию и пишет предупреждение в лог. Ровно как с
// лицензиями (spec_17 §11.2): падение управляющего контура не имеет права
// останавливать работу.
package accounts

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"ledcasthub/internal/licensedclient"
	"ledcasthub/internal/model"
	"ledcasthub/internal/store"
)

// Worker периодически обменивается состоянием с суперадминкой.
type Worker struct {
	Store    *store.Store
	Client   *licensedclient.Client
	MediaDir string
	Every    time.Duration
	Log      *slog.Logger
}

// Run крутит цикл до отмены контекста.
func (w *Worker) Run(ctx context.Context) {
	if w.Client == nil || !w.Client.Enabled() {
		w.Log.Info("синхронизация учёток выключена (нет LICENSED_URL) — учётки только из CLI")
		return
	}
	if w.Every <= 0 {
		w.Every = time.Minute
	}
	// Первый проход сразу: на холодном старте учётки нужны немедленно, а не
	// через минуту.
	w.Once(ctx)
	t := time.NewTicker(w.Every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.Once(ctx)
		}
	}
}

// Once выполняет один обмен. Ошибки логируются и не прерывают работу хаба.
func (w *Worker) Once(ctx context.Context) {
	since, err := w.Store.SyncRev()
	if err != nil {
		w.Log.Warn("синхронизация учёток: чтение ревизии", "err", err)
		return
	}

	// Роспись учёток, заведённых админами клиентов прямо в хабе (§9.3):
	// владелец обязан видеть всех, у кого есть доступ, включая тех, кого он не
	// заводил.
	local, err := w.Store.LocalAccounts()
	if err != nil {
		w.Log.Warn("синхронизация учёток: роспись", "err", err)
		return
	}
	roster := make([]licensedclient.LocalAccount, 0, len(local))
	for _, u := range local {
		roster = append(roster, licensedclient.LocalAccount{
			ID: u.ID, TenantUID: u.TenantID, Login: u.Login, Role: u.Role,
			Status: u.Status, MustChange: u.MustChange, LastLoginAt: u.LastLoginAt,
		})
	}
	deleted, err := w.Store.DeletedTenants()
	if err != nil {
		w.Log.Warn("синхронизация учёток: удалённые контуры", "err", err)
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	resp, err := w.Client.SyncAccounts(reqCtx, licensedclient.SyncRequest{
		Since: since, Local: roster, Deleted: deleted,
	})
	if err != nil {
		// Именно предупреждение, а не ошибка: хаб продолжает работать по
		// локальной копии, и это нормальный режим, а не авария.
		w.Log.Warn("суперадминка недоступна — работаем по локальной копии учёток", "err", err)
		return
	}

	now := time.Now()
	tenants := make([]store.TenantUpdate, 0, len(resp.Tenants))
	for _, t := range resp.Tenants {
		tenants = append(tenants, store.TenantUpdate{
			ID: t.UID, Name: t.Name, Status: t.Status, ScreenQuota: t.ScreenQuota,
		})
	}
	if _, err := w.Store.ApplyTenants(tenants, now); err != nil {
		w.Log.Warn("синхронизация учёток: применение клиентов", "err", err)
		return
	}

	accs := make([]store.AccountUpdate, 0, len(resp.Accounts))
	for _, a := range resp.Accounts {
		accs = append(accs, store.AccountUpdate{
			ID: a.ID, TenantID: a.TenantUID, Login: a.Login, Role: a.Role,
			Status: a.Status, PwEpoch: a.PwEpoch, TempHash: a.TempHash, Rev: a.Rev,
		})
	}
	res, err := w.Store.ApplyAccounts(accs, now)
	if err != nil {
		w.Log.Warn("синхронизация учёток: применение учёток", "err", err)
		return
	}
	if err := w.Store.SetSyncRev(resp.Rev, now); err != nil {
		w.Log.Warn("синхронизация учёток: запись ревизии", "err", err)
	}
	if res.AccountsUpserted > 0 || res.PasswordsReset > 0 {
		w.Log.Info("учётки синхронизированы",
			"клиентов", len(tenants), "учёток", res.AccountsUpserted,
			"сбросов", res.PasswordsReset, "сессий погашено", res.SessionsKilled,
			"rev", resp.Rev)
	}

	w.warnOrphans(resp.Tenants)
	w.executeDeletions(resp.Tenants, now)
}

// warnOrphans громко сообщает о клиенте, которого суперадминка не знает, но за
// которым в хабе числятся экраны (spec_18 §12).
//
// Это признак того, что при обновлении не передали LEDCAST_SEED_TENANT_UID:
// хаб завёл посевного клиента со своим идентификатором, синхронизация добавила
// второго с тем же именем, и человек входит в пустой контур, считая, что данные
// пропали. Чинить автоматически нельзя — слить двух клиентов может только тот,
// кто знает, который из них настоящий.
func (w *Worker) warnOrphans(tenants []licensedclient.TenantState) {
	known := make(map[string]bool, len(tenants))
	for _, t := range tenants {
		known[t.UID] = true
	}
	orphans, err := w.Store.OrphanTenants(known)
	if err != nil {
		w.Log.Warn("проверка осиротевших клиентов", "err", err)
		return
	}
	for _, o := range orphans {
		w.Log.Warn("КЛИЕНТ БЕЗ ПАРЫ В СУПЕРАДМИНКЕ: за ним числятся экраны, но войти в него никто не сможет"+
			" — вероятно, при обновлении не передали LEDCAST_SEED_TENANT_UID (spec_18 §12)",
			"tenant", o.ID, "имя", o.Name, "экранов", o.Players)
	}
}

// executeDeletions сносит контуры, помеченные владельцем к удалению (§9.6).
//
// Исполняет ХАБ, потому что данные здесь. Суперадминка только ставит отметку и
// ждёт подтверждения — владелец видит «запланировано» → «выполнено», а не
// догадывается.
func (w *Worker) executeDeletions(tenants []licensedclient.TenantState, now time.Time) {
	for _, t := range tenants {
		if t.Status != "deleted" {
			continue
		}
		cur, err := w.Store.GetTenant(t.UID)
		if err != nil || cur.Status == model.TenantDeleted {
			continue // уже снесён — подтверждение уедет следующим запросом
		}
		sum, err := w.Store.TenantSummaryFor(t.UID)
		if err != nil {
			w.Log.Error("удаление контура: сводка", "err", err, "tenant", t.UID)
			continue
		}
		if err := w.Store.DeleteTenantData(t.UID, now); err != nil {
			w.Log.Error("удаление контура", "err", err, "tenant", t.UID)
			continue
		}
		// Файлы — ПОСЛЕ коммита. Обратный порядок оставил бы записи без файлов
		// при падении посередине; этот оставит файлы без записей, то есть мусор,
		// а не битые ссылки.
		removed := 0
		for _, rel := range sum.MediaFiles {
			if err := os.Remove(filepath.Join(w.MediaDir, filepath.FromSlash(rel))); err == nil {
				removed++
			}
		}
		w.Log.Info("контур клиента удалён по решению владельца",
			"tenant", t.UID, "имя", t.Name,
			"экранов", sum.Players, "кампаний", sum.Campaigns,
			"роликов", sum.Assets, "учёток", sum.Users, "файлов удалено", removed)
	}
}
