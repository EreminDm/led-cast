package store

// Тенанты: посев, бэкофилл и проверка целостности (spec_18 §12).

import (
	"crypto/rand"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"time"

	"ledcasthub/internal/model"
)

// Таблицы, владеющие тенантом (spec_18 §11.1). Список один на бэкофилл и на
// проверку целостности намеренно: разъехавшись, они бы дали ровно ту дыру,
// которую проверка призвана ловить.
var tenantOwned = []string{"players", "partners", "assets", "campaigns"}

// crockford — алфавит без I, L, O, U: идентификатор тенанта диктуют по телефону
// и вписывают в .env руками (spec_18 §4.1, тот же выбор, что у лицензионных
// ключей в spec_17 §5).
const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// NewTenantID чеканит идентификатор вида t_7K4NP9WQ2MXR (12 символов = 60 бит).
func NewTenantID() (string, error) { return randomID("t_", 12) }

// NewUserID чеканит идентификатор учётной записи вида u_3F8K2NPQ.
func NewUserID() (string, error) { return randomID("u_", 8) }

func randomID(prefix string, n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("store: идентификатор: %w", err)
	}
	var sb strings.Builder
	sb.WriteString(prefix)
	for _, b := range buf {
		sb.WriteByte(crockford[int(b)%32])
	}
	return sb.String(), nil
}

// DefaultTenantID — тенант, которому достаются объекты, созданные кодом, ещё не
// переведённым на Scoped.
//
// ⚠️ Переходная опора на время этапа 1 (T18.2 её снимает). Она существует
// затем, чтобы инвариант «строк с пустым тенантом не бывает» держался
// непрерывно, а не появился в конце: иначе проверка целостности ниже была бы
// декоративной, потому что нарушать её начал бы сам хаб.
func (s *Store) DefaultTenantID() string { return s.defaultTenant }

// ensureTenancy выполняет §12: посев тенанта, бэкофилл существующих строк и
// проверку целостности. Вызывается из Open сразу после миграций.
func (s *Store) ensureTenancy() error {
	seed, err := s.seedTenant()
	if err != nil {
		return err
	}
	s.defaultTenant = seed

	if seed != "" {
		for _, t := range tenantOwned {
			// nolint:gosec — имя таблицы из константного списка выше, не из ввода.
			if _, err := s.db.Exec(
				`UPDATE `+t+` SET tenant_id = ? WHERE tenant_id = '' OR tenant_id IS NULL`, seed); err != nil {
				return fmt.Errorf("store: бэкофилл %s: %w", t, err)
			}
		}
	}
	return s.verifyTenancy()
}

// seedTenant возвращает тенанта по умолчанию, создавая его при необходимости.
//
// Создаём, только если тенантов нет вовсе. Если хоть один есть — база уже живёт
// многоклиентской жизнью, и подставлять «ещё один по умолчанию» нельзя: это
// молча растащило бы чужие объекты по неверным владельцам.
func (s *Store) seedTenant() (string, error) {
	var id string
	err := s.db.QueryRow(`SELECT id FROM tenants ORDER BY created_at, id LIMIT 1`).Scan(&id)
	switch {
	case err == nil:
		return id, nil
	case err != sql.ErrNoRows:
		return "", err
	}

	// Тенантов нет. Заводим посевной — с идентификатором из окружения, если он
	// задан: тогда он совпадёт с уже заведённым в суперадминке клиентом и
	// синхронизация (T18.10) не создаст дубль.
	id = strings.TrimSpace(os.Getenv("LEDCAST_SEED_TENANT_UID"))
	if id == "" {
		if id, err = NewTenantID(); err != nil {
			return "", err
		}
	}
	name := strings.TrimSpace(os.Getenv("LEDCAST_SEED_TENANT"))
	if name == "" {
		name = "SuccessMarket (test)"
	}
	if _, err := s.db.Exec(`INSERT INTO tenants (id, name, status, screen_quota, rev, created_at)
		VALUES (?, ?, ?, ?, 0, ?)`,
		id, name, model.TenantActive, model.ScreenQuotaUnknown,
		time.Now().UTC().Format(time.RFC3339)); err != nil {
		return "", fmt.Errorf("store: посев тенанта: %w", err)
	}
	return id, nil
}

// verifyTenancy — проверка целостности при старте (spec_18 §11.2).
//
// Хаб НЕ поднимается, если осталась строка с пустым тенантом. Пустой тенант —
// это объект-невидимка: он не принадлежит никому, не виден ни одному клиенту и
// всплывает через полгода в виде «а куда делась кампания». Упасть на старте
// дешевле в любой момент времени.
func (s *Store) verifyTenancy() error {
	for _, t := range tenantOwned {
		var n int
		// nolint:gosec — имя таблицы из константного списка, не из ввода.
		if err := s.db.QueryRow(
			`SELECT COUNT(*) FROM ` + t + ` WHERE tenant_id = '' OR tenant_id IS NULL`).Scan(&n); err != nil {
			return fmt.Errorf("store: проверка тенантов %s: %w", t, err)
		}
		if n > 0 {
			return fmt.Errorf(
				"store: в таблице %s осталось строк без тенанта: %d — база в противоречивом состоянии, старт прерван (spec_18 §11.2)",
				t, n)
		}
	}
	return nil
}

// tenantOr подставляет тенанта по умолчанию, когда вызывающий его не задал.
//
// Переходная опора этапа 1, снимается вместе с DefaultTenantID (T18.2).
func (s *Store) tenantOr(id string) string {
	if id != "" {
		return id
	}
	return s.defaultTenant
}

// --- Тенанты ---

// ListTenants возвращает всех клиентов, включая надгробия удалённых.
func (s *Store) ListTenants() ([]model.Tenant, error) {
	rows, err := s.db.Query(`SELECT id, name, status, screen_quota, rev, created_at
		FROM tenants ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Tenant{}
	for rows.Next() {
		var t model.Tenant
		if err := rows.Scan(&t.ID, &t.Name, &t.Status, &t.ScreenQuota, &t.Rev, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetTenant читает одного клиента; sql.ErrNoRows если нет.
func (s *Store) GetTenant(id string) (model.Tenant, error) {
	var t model.Tenant
	err := s.db.QueryRow(`SELECT id, name, status, screen_quota, rev, created_at
		FROM tenants WHERE id = ?`, id).
		Scan(&t.ID, &t.Name, &t.Status, &t.ScreenQuota, &t.Rev, &t.CreatedAt)
	return t, err
}

// SaveTenant создаёт или обновляет клиента (upsert по id). created_at и квота
// сохраняются: квота приезжает отдельным путём из лицензионного сервиса.
func (s *Store) SaveTenant(t model.Tenant) error {
	if t.Status == "" {
		t.Status = model.TenantActive
	}
	if t.CreatedAt == "" {
		t.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	_, err := s.db.Exec(`INSERT INTO tenants (id, name, status, screen_quota, rev, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, status = excluded.status, rev = excluded.rev`,
		t.ID, t.Name, t.Status, t.ScreenQuota, t.Rev, t.CreatedAt)
	return err
}

// SetTenantQuota обновляет кэш квоты экранов (spec_18 §9.5).
func (s *Store) SetTenantQuota(id string, quota int) error {
	_, err := s.db.Exec(`UPDATE tenants SET screen_quota = ? WHERE id = ?`, quota, id)
	return err
}

// CountPlayers считает экраны клиента — левая часть проверки квоты (§9.5).
func (s *Store) CountPlayers(tenantID string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM players WHERE tenant_id = ?`, tenantID).Scan(&n)
	return n, err
}
