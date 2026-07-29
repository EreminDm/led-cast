// Package store — SQLite-хранилище hub (spec_6 §4): миграции и репозитории.
// Чистый Go (modernc.org/sqlite, без cgo). Зеркалит подход плеерного store.
package store

import (
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"ledcasthub/internal/model"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Store оборачивает соединение с SQLite hub.
type Store struct {
	db *sql.DB
	// defaultTenant — посевной клиент (spec_18 §12). Переходная опора этапа 1:
	// им помечаются объекты, созданные кодом, ещё не переведённым на Scoped.
	defaultTenant string
}

// Open открывает БД по пути и применяет миграции.
func Open(path string) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=journal_mode(WAL)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1) // SQLite + WAL: один писатель
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		return nil, err
	}
	// Посев тенанта, бэкофилл и проверка целостности (spec_18 §12). Стоит после
	// миграций, потому что SQL не умеет ни читать окружение, ни чеканить
	// случайный идентификатор, а тенант обязан получить и то, и другое.
	if err := s.ensureTenancy(); err != nil {
		return nil, err
	}
	return s, nil
}

// Close закрывает соединение.
func (s *Store) Close() error { return s.db.Close() }

// migrate выполняет pending SQL-миграции из embed.FS (migrations/*.sql)
// в алфавитном порядке; применённые миграции записываются в schema_migrations.
func (s *Store) migrate() error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		name TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	entries, err := fs.Glob(migrationsFS, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(entries)
	for _, name := range entries {
		var done int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE name = ?`, name).Scan(&done); err != nil {
			return err
		}
		if done > 0 {
			continue // уже применена (ALTER-миграции не идемпотентны)
		}
		b, err := migrationsFS.ReadFile(name)
		if err != nil {
			return err
		}
		if _, err := s.db.Exec(string(b)); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := s.db.Exec(`INSERT INTO schema_migrations (name, applied_at) VALUES (?, ?)`,
			name, time.Now().UTC().Format(time.RFC3339)); err != nil {
			return err
		}
	}
	return nil
}

// --- Players (реестр экранов, spec_6 §4.1) ---

// listPlayers возвращает плееры клиента, отсортированные по имени.
//
// Неэкспортируемая: снаружи пакета доступна только через Scoped (spec_18 §6.2),
// чтобы тенант нельзя было ни забыть, ни подменить.
func (s *Store) listPlayers(tenant string) ([]model.Player, error) {
	rows, err := s.db.Query(`SELECT id, name, city, base_url, api_token, ad_zone_id, ad_slots,
		status, last_seen_at, created_at, mode, pull_token, width, height, blocks, orientation, COALESCE(timezone,''),
		COALESCE(license_key,''), COALESCE(license_state,''), COALESCE(license_checked_at,''), COALESCE(license_expires_at,''), COALESCE(tenant_id,'') FROM players WHERE tenant_id = ? ORDER BY name`, tenant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Player{}
	for rows.Next() {
		p, err := scanPlayer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// getPlayer читает плеер клиента; sql.ErrNoRows если его нет ИЛИ он чужой.
//
// Чужой объект неотличим от несуществующего намеренно (spec_18 §6.4): 403
// подтвердил бы, что такой экран есть, а идентификаторы экранов — читаемые
// слаги, которые перебираются.
func (s *Store) getPlayer(tenant, id string) (model.Player, error) {
	row := s.db.QueryRow(`SELECT id, name, city, base_url, api_token, ad_zone_id, ad_slots,
		status, last_seen_at, created_at, mode, pull_token, width, height, blocks, orientation, COALESCE(timezone,''),
		COALESCE(license_key,''), COALESCE(license_state,''), COALESCE(license_checked_at,''), COALESCE(license_expires_at,''), COALESCE(tenant_id,'') FROM players WHERE id = ? AND tenant_id = ?`, id, tenant)
	return scanPlayer(row)
}

// savePlayer создаёт/обновляет плеер клиента (upsert по id). created_at сохраняется.
func (s *Store) savePlayer(tenant string, p model.Player) error {
	p.TenantID = tenant
	if p.AdSlots <= 0 {
		p.AdSlots = model.DefaultAdSlots
	}
	if p.Status == "" {
		p.Status = model.PlayerUnknown
	}
	if p.Mode == "" {
		p.Mode = model.PlayerModePush
	}
	created := time.Now().UTC().Format(time.RFC3339)
	if !p.CreatedAt.IsZero() {
		created = p.CreatedAt.UTC().Format(time.RFC3339)
	}
	res, err := s.db.Exec(`
		INSERT INTO players (id, name, city, base_url, api_token, ad_zone_id, ad_slots, status, last_seen_at, created_at, mode, pull_token, width, height, blocks, orientation, timezone, license_key, tenant_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name, city=excluded.city, base_url=excluded.base_url,
			api_token=excluded.api_token, ad_zone_id=excluded.ad_zone_id, ad_slots=excluded.ad_slots,
			mode=excluded.mode, pull_token=excluded.pull_token,
			width=excluded.width, height=excluded.height, blocks=excluded.blocks, orientation=excluded.orientation,
			timezone=excluded.timezone, license_key=excluded.license_key
		WHERE players.tenant_id = excluded.tenant_id`,
		// Два решения в одной строке выше.
		//
		// tenant_id в SET намеренно ОТСУТСТВУЕТ: сохранение настроек экрана не
		// имеет права переносить его между клиентами. Перенос — явная и
		// отдельная операция (spec_18 §13.1), а не побочный эффект правки формы.
		//
		// WHERE на DO UPDATE обязателен: без него upsert с угаданным id молча
		// правил бы ЧУЖОЙ экран — вставка провалилась бы по конфликту и ушла в
		// обновление строки, которую клиенту видеть не положено.
		p.ID, p.Name, p.City, p.BaseURL, p.APIToken, p.AdZoneID, p.AdSlots, p.Status, fmtTimePtr(p.LastSeenAt), created, p.Mode, p.PullToken, p.Width, p.Height, screenBlocksCSV(p.Blocks), p.Orientation, p.Timezone, p.LicenseKey, p.TenantID)
	if err != nil {
		return err
	}
	// Ноль затронутых строк = сработал WHERE выше: id занят ЧУЖИМ экраном.
	// Без этой проверки метод вернул бы nil, ничего не записав, и клиент
	// увидел бы «сохранено» там, где не сохранилось ничего.
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// SetLicenseVerdict кэширует вердикт лицензионного сервиса (spec_17 §11.2).
//
// Пишется только тут — при ретрансляции хартбита; форма экрана эти поля не
// трогает (см. ON CONFLICT в SavePlayer). Иначе сохранение настроек экрана
// затирало бы наблюдение, и гейт на /plan начал бы судить по пустому значению.
func (s *Store) SetLicenseVerdict(id, state, checkedAt, expiresAt string) error {
	_, err := s.db.Exec(`UPDATE players
		SET license_state = ?, license_checked_at = ?, license_expires_at = ?
		WHERE id = ?`, state, checkedAt, expiresAt, id)
	return err
}

// setPullToken перезаписывает pull-токен плеера (ротация, spec_7.9 §3.1). Старый
// токен немедленно инвалидируется — плеер надо переконфигурировать.
func (s *Store) setPullToken(tenant, id, token string) error {
	res, err := s.db.Exec(`UPDATE players SET pull_token = ? WHERE id = ? AND tenant_id = ?`,
		token, id, tenant)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// PlayerIDByToken возвращает id плеера с данным pull-токеном (ok=false, если
// токен пуст или не совпал ни с кем).
//
// Остаётся на *Store и входит в короткий список исключений (spec_18 §6.3): это
// аутентификация плеера, тенант на этом шаге ещё неизвестен — он и выясняется
// из найденной строки через TenantOfPlayer.
func (s *Store) PlayerIDByToken(token string) (string, bool) {
	if token == "" {
		return "", false
	}
	var id string
	err := s.db.QueryRow(`SELECT id FROM players WHERE pull_token = ? AND pull_token <> '' LIMIT 1`, token).Scan(&id)
	if err != nil {
		return "", false
	}
	return id, true
}

// deletePlayer удаляет плеер клиента; sql.ErrNoRows если нет или чужой.
func (s *Store) deletePlayer(tenant, id string) error {
	res, err := s.db.Exec(`DELETE FROM players WHERE id = ? AND tenant_id = ?`, id, tenant)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// setPlayerStatus обновляет статус пинга и время последнего контакта.
func (s *Store) setPlayerStatus(tenant, id, status string, seen *time.Time) error {
	_, err := s.db.Exec(`UPDATE players SET status = ?, last_seen_at = ? WHERE id = ? AND tenant_id = ?`,
		status, fmtTimePtr(seen), id, tenant)
	return err
}

// TenantOfPlayer возвращает клиента-владельца экрана.
//
// Остаётся на *Store и входит в короткий список исключений (spec_18 §6.3):
// именно этим методом плеерные пути переходят от pull-токена к тенанту и
// дальше работают уже через Scoped.
func (s *Store) TenantOfPlayer(id string) (string, error) {
	var tenant string
	err := s.db.QueryRow(`SELECT COALESCE(tenant_id,'') FROM players WHERE id = ?`, id).Scan(&tenant)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if tenant == "" {
		// Проверка целостности при старте (§11.2) такого не пропускает; если
		// строка всё же появилась, отказываем громко, а не молча отдаём план
		// экрану-невидимке.
		return "", fmt.Errorf("store: у плеера %q нет тенанта", id)
	}
	return tenant, nil
}

// scanner — общий интерфейс *sql.Row и *sql.Rows.
type scanner interface{ Scan(...any) error }

// scanPlayer считывает одну строку плеера из *sql.Row или *sql.Rows.
func scanPlayer(sc scanner) (model.Player, error) {
	var p model.Player
	var seen, created, blocks string
	if err := sc.Scan(&p.ID, &p.Name, &p.City, &p.BaseURL, &p.APIToken, &p.AdZoneID,
		&p.AdSlots, &p.Status, &seen, &created, &p.Mode, &p.PullToken,
		&p.Width, &p.Height, &blocks, &p.Orientation, &p.Timezone,
		&p.LicenseKey, &p.LicenseState, &p.LicenseCheckedAt, &p.LicenseExpiresAt,
		&p.TenantID); err != nil {
		return p, err
	}
	p.Blocks = parseScreenBlocks(blocks)
	p.LastSeenAt = parseTimePtr(seen)
	if t, err := time.Parse(time.RFC3339, created); err == nil {
		p.CreatedAt = t
	}
	return p, nil
}

// fmtTimePtr форматирует *time.Time в строку RFC3339; nil/zero → "".
func fmtTimePtr(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// parseTimePtr парсит строку RFC3339 в *time.Time; пустая или невалидная строка → nil.
func parseTimePtr(s string) *time.Time {
	if s == "" {
		return nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return &t
	}
	return nil
}

// screenBlocksCSV сериализует блоки экрана в колонку players.blocks как kind:pct
// через запятую (spec_9). Совместимо со spec_8: pct=0 пишется, но на плеере = авто.
func screenBlocksCSV(b []model.ScreenBlock) string {
	parts := make([]string, len(b))
	for i, x := range b {
		parts[i] = fmt.Sprintf("%s:%d", x.Kind, x.Pct)
	}
	return strings.Join(parts, ",")
}

// parseScreenBlocks разбирает CSV колонки players.blocks в блоки с долями. Терпит
// оба формата: "kind" (spec_8, pct=0) и "kind:pct" (spec_9). Пусто → nil.
func parseScreenBlocks(s string) []model.ScreenBlock {
	if s == "" {
		return nil
	}
	var out []model.ScreenBlock
	for _, p := range strings.Split(s, ",") {
		kind, pct := p, 0
		if i := strings.IndexByte(p, ':'); i >= 0 {
			kind = p[:i]
			pct, _ = strconv.Atoi(p[i+1:])
		}
		out = append(out, model.ScreenBlock{Kind: kind, Pct: pct})
	}
	return out
}
