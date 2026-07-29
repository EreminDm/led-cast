package store

// Удаление контура клиента (spec_18 §9.6).
//
// Решение владельца принимается в суперадминке, но ДАННЫЕ живут здесь —
// поэтому исполняет удаление хаб, забирая отметку опросом.
//
// Что НЕ удаляется, и почему:
//
//	журналы     — append-only по контракту (§7.5). Через год на вопрос «а что
//	              там было» ответит только он;
//	строка      — остаётся надгробием status=deleted, чтобы события продолжали
//	  тенанта     ссылаться на что-то осмысленное, а tenant_uid никогда не был
//	              переиспользован;
//	лицензии    — их отзывает владелец отдельно (§9.4): это разные рычаги.

import (
	"fmt"
	"time"

	"ledcasthub/internal/model"
)

// TenantSummary — что исчезнет при удалении. Считается по факту, а не «вы
// уверены?»: владелец обязан видеть цену операции до, а не после.
type TenantSummary struct {
	Players    int      `json:"players"`
	Campaigns  int      `json:"campaigns"`
	Assets     int      `json:"assets"`
	Partners   int      `json:"partners"`
	Users      int      `json:"users"`
	MediaFiles []string `json:"-"` // относительные пути для удаления с диска
}

// TenantSummaryFor собирает сводку по контуру.
func (s *Store) TenantSummaryFor(tenantID string) (TenantSummary, error) {
	var sum TenantSummary
	// Имена таблиц — из константного списка ниже, не из ввода.
	for _, t := range []struct {
		table string
		dst   *int
	}{
		{"players", &sum.Players},
		{"campaigns", &sum.Campaigns},
		{"assets", &sum.Assets},
		{"partners", &sum.Partners},
		{"users", &sum.Users},
	} {
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM `+t.table+` WHERE tenant_id = ?`,
			tenantID).Scan(&n); err != nil {
			return sum, fmt.Errorf("сводка %s: %w", t.table, err)
		}
		*t.dst = n
	}
	// Пути файлов собираем заранее: после транзакции строк уже не будет.
	rows, err := s.db.Query(`SELECT path, COALESCE(thumb,'') FROM assets WHERE tenant_id = ?`, tenantID)
	if err != nil {
		return sum, err
	}
	defer rows.Close()
	for rows.Next() {
		var path, thumb string
		if err := rows.Scan(&path, &thumb); err != nil {
			return sum, err
		}
		if path != "" {
			sum.MediaFiles = append(sum.MediaFiles, path)
		}
		if thumb != "" {
			sum.MediaFiles = append(sum.MediaFiles, thumb)
		}
	}
	return sum, rows.Err()
}

// DeleteTenantData сносит контур ОДНОЙ ТРАНЗАКЦИЕЙ и ставит надгробие.
//
// Файлы медиа удаляет вызывающий — ПОСЛЕ коммита. Обратный порядок оставил бы
// записи без файлов, если процесс упадёт посередине; выбранный оставит файлы
// без записей — это мусор, а не битые ссылки, и он вычищается повторным
// прогоном.
func (s *Store) DeleteTenantData(tenantID string, now time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Порядок важен: сначала то, что висит на плеерах и кампаниях.
	stmts := []string{
		`DELETE FROM player_assets WHERE player_id IN (SELECT id FROM players WHERE tenant_id = ?)`,
		`DELETE FROM player_runtime WHERE player_id IN (SELECT id FROM players WHERE tenant_id = ?)`,
		`DELETE FROM sync_state WHERE player_id IN (SELECT id FROM players WHERE tenant_id = ?)`,
		`DELETE FROM campaign_targets WHERE campaign_id IN (SELECT id FROM campaigns WHERE tenant_id = ?)`,
		`DELETE FROM creatives WHERE campaign_id IN (SELECT id FROM campaigns WHERE tenant_id = ?)`,
		`DELETE FROM campaigns WHERE tenant_id = ?`,
		`DELETE FROM assets WHERE tenant_id = ?`,
		`DELETE FROM partners WHERE tenant_id = ?`,
		`DELETE FROM players WHERE tenant_id = ?`,
		`DELETE FROM user_sessions WHERE user_id IN (SELECT id FROM users WHERE tenant_id = ?)`,
		`DELETE FROM users WHERE tenant_id = ?`,
	}
	for _, q := range stmts {
		if _, err := tx.Exec(q, tenantID); err != nil {
			return fmt.Errorf("удаление контура: %w", err)
		}
	}
	// Надгробие. Строку тенанта НЕ удаляем: события продолжают на неё
	// ссылаться, а идентификатор не должен быть переиспользован.
	if _, err := tx.Exec(`UPDATE tenants SET status = ? WHERE id = ?`,
		model.TenantDeleted, tenantID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// Журнал переживает удаление по контракту §7.5.
	return s.AddEvent(model.HubEvent{
		At: now.UTC().Format(time.RFC3339), TenantID: tenantID,
		Kind: model.EventTenantDeleted, Detail: "контур удалён по решению владельца",
	})
}

// DeletedTenants — контуры, которые хаб уже снёс. Уезжают в суперадминку
// подтверждением, чтобы владелец увидел «выполнено», а не гадал.
func (s *Store) DeletedTenants() ([]string, error) {
	rows, err := s.db.Query(`SELECT id FROM tenants WHERE status = ?`, model.TenantDeleted)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
