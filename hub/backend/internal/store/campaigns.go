package store

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"ledcasthub/internal/model"
	"ledcasthub/internal/plan"
)

// --- Partners (рекламодатели, spec_6 §4.2) ---

// listPartners возвращает партнёров клиента, отсортированных по имени.
func (s *Store) listPartners(tenant string) ([]model.Partner, error) {
	rows, err := s.db.Query(`SELECT id, name, COALESCE(tenant_id,'') FROM partners
		WHERE tenant_id = ? ORDER BY name`, tenant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Partner{}
	for rows.Next() {
		var p model.Partner
		if err := rows.Scan(&p.ID, &p.Name, &p.TenantID); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// savePartner создаёт/обновляет партнёра клиента (upsert по id).
func (s *Store) savePartner(tenant string, p model.Partner) error {
	// tenant_id в SET намеренно отсутствует, а WHERE обязателен — по тем же
	// причинам, что в savePlayer.
	res, err := s.db.Exec(`INSERT INTO partners (id, name, tenant_id) VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name
		WHERE partners.tenant_id = excluded.tenant_id`, p.ID, p.Name, tenant)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// deletePartner удаляет партнёра клиента; sql.ErrNoRows если нет или чужой.
func (s *Store) deletePartner(tenant, id string) error {
	res, err := s.db.Exec(`DELETE FROM partners WHERE id = ? AND tenant_id = ?`, id, tenant)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// getPartner — партнёр клиента по id; sql.ErrNoRows если нет или чужой.
func (s *Store) getPartner(tenant, id string) (model.Partner, error) {
	var p model.Partner
	err := s.db.QueryRow(`SELECT id, name, COALESCE(tenant_id,'') FROM partners
		WHERE id = ? AND tenant_id = ?`, id, tenant).Scan(&p.ID, &p.Name, &p.TenantID)
	return p, err
}

// PartnerInUse — сколько роликов и кампаний держат партнёра (гейт удаления,
// spec_6 §4.5: молчаливого каскада нет).
func (s *Store) partnerInUse(tenant, id string) (assets, campaigns int, err error) {
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM assets WHERE partner_id = ? AND tenant_id = ?`,
		id, tenant).Scan(&assets); err != nil {
		return
	}
	err = s.db.QueryRow(`SELECT COUNT(*) FROM campaigns WHERE partner_id = ? AND tenant_id = ?`,
		id, tenant).Scan(&campaigns)
	return
}

// AssetInUse — id scheduled/active кампаний, чей креатив ссылается на ролик
// (базовым или оверлеем) — гейт удаления ролика (spec_6 §4.5).
func (s *Store) assetInUse(tenant, id string) ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT c.id FROM creatives cr
		JOIN campaigns c ON c.id = cr.campaign_id
		WHERE (cr.asset_id = ? OR cr.overlay_asset_id = ?)
		  AND c.tenant_id = ?
		  AND c.status IN ('scheduled','active') ORDER BY c.id`, id, id, tenant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var cid string
		if err := rows.Scan(&cid); err != nil {
			return nil, err
		}
		out = append(out, cid)
	}
	return out, rows.Err()
}

// partnerName возвращает имя партнёра по id; "" если не найден.
//
// Тенанта не принимает намеренно: вызывается только с partner_id кампании,
// уже отфильтрованной по клиенту, — то есть достаётся через проверенного
// родителя (spec_18 §11.1).
func (s *Store) partnerName(id string) string {
	if id == "" {
		return ""
	}
	var name string
	_ = s.db.QueryRow(`SELECT name FROM partners WHERE id = ?`, id).Scan(&name)
	return name
}

// --- Assets (медиатека hub, spec_6 §7) ---

// listAssets — медиатека клиента; partnerID != "" → только ролики партнёра (§7).
func (s *Store) listAssets(tenant, partnerID string) ([]model.Asset, error) {
	q := `SELECT id, partner_id, kind, name, path, thumb, sha256, size, width, height, duration_s, dur_sec, created_at, COALESCE(tenant_id,'')
		FROM assets WHERE tenant_id = ?`
	args := []any{tenant}
	if partnerID != "" {
		q += ` AND partner_id = ?`
		args = append(args, partnerID)
	}
	q += ` ORDER BY created_at DESC`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Asset{}
	for rows.Next() {
		a, err := scanAsset(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// getAsset читает ассет клиента по id; sql.ErrNoRows если нет или чужой.
func (s *Store) getAsset(tenant, id string) (model.Asset, error) {
	row := s.db.QueryRow(`SELECT id, partner_id, kind, name, path, thumb, sha256, size, width, height, duration_s, dur_sec, created_at, COALESCE(tenant_id,'')
		FROM assets WHERE id = ? AND tenant_id = ?`, id, tenant)
	return scanAsset(row)
}

// saveAsset создаёт/обновляет ассет клиента (upsert по id). Файл на диске
// управляется Library.
func (s *Store) saveAsset(tenant string, a model.Asset) error {
	created := time.Now().UTC().Format(time.RFC3339)
	if !a.CreatedAt.IsZero() {
		created = a.CreatedAt.UTC().Format(time.RFC3339)
	}
	res, err := s.db.Exec(`INSERT INTO assets (id, partner_id, kind, name, path, thumb, sha256, size, width, height, duration_s, dur_sec, created_at, tenant_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET partner_id=excluded.partner_id, kind=excluded.kind, name=excluded.name, path=excluded.path,
			thumb=excluded.thumb, sha256=excluded.sha256, size=excluded.size,
			width=excluded.width, height=excluded.height, duration_s=excluded.duration_s, dur_sec=excluded.dur_sec
		WHERE assets.tenant_id = excluded.tenant_id`,
		a.ID, a.PartnerID, a.Kind, a.Name, a.Path, a.Thumb, a.SHA256, a.Size, a.Width, a.Height, a.DurationS, a.DurSec, created,
		tenant)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// deleteAsset удаляет ассет клиента; sql.ErrNoRows если нет или чужой.
// Удаление файла с диска — на стороне вызывающего (Library.Remove).
func (s *Store) deleteAsset(tenant, id string) error {
	res, err := s.db.Exec(`DELETE FROM assets WHERE id = ? AND tenant_id = ?`, id, tenant)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// scanAsset считывает одну строку ассета из *sql.Row или *sql.Rows.
func scanAsset(sc scanner) (model.Asset, error) {
	var a model.Asset
	var created string
	if err := sc.Scan(&a.ID, &a.PartnerID, &a.Kind, &a.Name, &a.Path, &a.Thumb, &a.SHA256, &a.Size,
		&a.Width, &a.Height, &a.DurationS, &a.DurSec, &created, &a.TenantID); err != nil {
		return a, err
	}
	if t, err := time.Parse(time.RFC3339, created); err == nil {
		a.CreatedAt = t
	}
	return a, nil
}

// --- Campaigns (spec_6 §4.2) ---

// listCampaigns возвращает кампании клиента с креативом, целями и именем партнёра.
func (s *Store) listCampaigns(tenant string) ([]model.Campaign, error) {
	rows, err := s.db.Query(`SELECT id, name, partner_id, contract_slot_id, start_date, end_date,
		slots_per_player, status, created_at, COALESCE(tenant_id,'') FROM campaigns
		WHERE tenant_id = ? ORDER BY start_date DESC, created_at DESC`, tenant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	byID := map[string]*model.Campaign{}
	out := []model.Campaign{}
	for rows.Next() {
		c, err := scanCampaign(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
		ids = append(ids, c.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		byID[out[i].ID] = &out[i]
	}
	for _, id := range ids {
		c := byID[id]
		c.PartnerName = s.partnerName(c.PartnerID)
		if c.Creative, err = s.creativeFor(id); err != nil {
			return nil, err
		}
		if c.Targets, err = s.targetsFor(id); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// getCampaign читает кампанию клиента целиком; sql.ErrNoRows если нет или чужая.
func (s *Store) getCampaign(tenant, id string) (model.Campaign, error) {
	row := s.db.QueryRow(`SELECT id, name, partner_id, contract_slot_id, start_date, end_date,
		slots_per_player, status, created_at, COALESCE(tenant_id,'') FROM campaigns
		WHERE id = ? AND tenant_id = ?`, id, tenant)
	c, err := scanCampaign(row)
	if err != nil {
		return c, err
	}
	c.PartnerName = s.partnerName(c.PartnerID)
	if c.Creative, err = s.creativeFor(id); err != nil {
		return c, err
	}
	if c.Targets, err = s.targetsFor(id); err != nil {
		return c, err
	}
	return c, nil
}

// saveCampaign создаёт/обновляет кампанию клиента с креативом и целями (в
// транзакции). Гейт конфликтов (spec_6 §5) применяется на уровне API до вызова.
func (s *Store) saveCampaign(tenant string, c model.Campaign) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	created := time.Now().UTC().Format(time.RFC3339)
	if !c.CreatedAt.IsZero() {
		created = c.CreatedAt.UTC().Format(time.RFC3339)
	}
	// tenant_id в ON CONFLICT намеренно отсутствует: правка кампании не
	// переносит её между клиентами (см. SavePlayer).
	res, err := tx.Exec(`INSERT INTO campaigns (id, name, partner_id, contract_slot_id, start_date, end_date,
		slots_per_player, status, created_at, tenant_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, partner_id=excluded.partner_id,
			contract_slot_id=excluded.contract_slot_id, start_date=excluded.start_date,
			end_date=excluded.end_date, slots_per_player=excluded.slots_per_player, status=excluded.status
		WHERE campaigns.tenant_id = excluded.tenant_id`,
		c.ID, c.Name, c.PartnerID, c.ContractSlotID, c.StartDate, c.EndDate,
		c.SlotsPerPlayer, c.Status, created, tenant)
	if err != nil {
		return err
	}
	// Ноль затронутых строк = id занят кампанией ЧУЖОГО клиента (сработал WHERE
	// выше). Без этой проверки метод возвращал бы nil, ничего не записав, а
	// хендлер отвечал бы 200 с пустым объектом (см. savePlayer).
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}

	// Креатив: заменяем целиком (один на кампанию).
	if _, err := tx.Exec(`DELETE FROM creatives WHERE campaign_id = ?`, c.ID); err != nil {
		return err
	}
	if c.Creative != nil {
		cr := c.Creative
		if cr.ID == "" {
			cr.ID = "cr_" + c.ID
		}
		// spec_13 §13: гарантируем Base≥1 и legacy-зеркало (kind/asset_id/overlay)
		// для компилятора плана; v2-структуру пишем в base_json/alpha_json.
		model.NormalizeCreative(cr)
		baseJSON, err := json.Marshal(cr.Base)
		if err != nil {
			return err
		}
		alphaJSON, err := json.Marshal(cr.Alpha)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO creatives (id, campaign_id, kind, asset_id, overlay_asset_id, dur_sec, fit, base_json, alpha_json)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			cr.ID, c.ID, string(cr.Kind), cr.AssetID, cr.OverlayAssetID, cr.DurSec, cr.Fit,
			string(baseJSON), string(alphaJSON)); err != nil {
			return err
		}
	}

	// Посуточные брони позиций: заменяем целиком. Ожидаются развёрнутые по
	// дням цели (t.Date != ""); цели без даты разворачиваются по периоду.
	if _, err := tx.Exec(`DELETE FROM campaign_targets WHERE campaign_id = ?`, c.ID); err != nil {
		return err
	}
	for _, t := range c.Targets {
		days := []string{t.Date}
		if t.Date == "" {
			days = plan.DateRange(c.StartDate, c.EndDate)
		}
		for _, day := range days {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO campaign_targets (campaign_id, player_id, slot_pos, day)
				VALUES (?, ?, ?, ?)`, c.ID, t.PlayerID, t.SlotPos, day); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// deleteCampaign удаляет кампанию клиента (каскад на цели и креатив через
// ON DELETE CASCADE). sql.ErrNoRows если не найдена или чужая.
func (s *Store) deleteCampaign(tenant, id string) error {
	res, err := s.db.Exec(`DELETE FROM campaigns WHERE id = ? AND tenant_id = ?`, id, tenant)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// MarkCampaignsActive переводит scheduled → active (spec_6 §4.2): кампания
// становится активной, когда её расписание реально доставлено на экран.
func (s *Store) markCampaignsActive(tenant string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	ph := make([]string, len(ids))
	args := make([]any, 0, len(ids)+1)
	args = append(args, tenant)
	for i, id := range ids {
		ph[i] = "?"
		args = append(args, id)
	}
	_, err := s.db.Exec(`UPDATE campaigns SET status = 'active'
		WHERE tenant_id = ? AND status = 'scheduled' AND id IN (`+strings.Join(ph, ",")+`)`, args...)
	return err
}

// MarkCampaignsCompleted переводит scheduled/active → completed для кампаний,
// чья endDate строго раньше today (spec_6 §4.2). Вызывается суточным ролловером.
// scheduled захватываем тоже: кампания не была доставлена до истечения периода —
// она уже не может выйти в эфир, смысла оставаться scheduled нет.
func (s *Store) markCampaignsCompleted(tenant, today string) error {
	_, err := s.db.Exec(`UPDATE campaigns SET status = 'completed'
		WHERE tenant_id = ? AND status IN ('scheduled','active') AND end_date < ?`, tenant, today)
	return err
}

// setCampaignStatus меняет статус (напр. отмена освобождает брони в компиляции).
func (s *Store) setCampaignStatus(tenant, id, status string) error {
	res, err := s.db.Exec(`UPDATE campaigns SET status = ? WHERE id = ? AND tenant_id = ?`,
		status, id, tenant)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// creativeFor читает единственный креатив кампании; nil если нет.
func (s *Store) creativeFor(campaignID string) (*model.Creative, error) {
	row := s.db.QueryRow(`SELECT id, campaign_id, kind, asset_id, overlay_asset_id, dur_sec, fit,
		COALESCE(base_json,''), COALESCE(alpha_json,'')
		FROM creatives WHERE campaign_id = ? LIMIT 1`, campaignID)
	var cr model.Creative
	var kind, baseJSON, alphaJSON string
	if err := row.Scan(&cr.ID, &cr.CampaignID, &kind, &cr.AssetID, &cr.OverlayAssetID, &cr.DurSec, &cr.Fit,
		&baseJSON, &alphaJSON); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	cr.Kind = model.CreativeKind(kind)
	if baseJSON != "" {
		if err := json.Unmarshal([]byte(baseJSON), &cr.Base); err != nil {
			return nil, err
		}
	}
	if alphaJSON != "" {
		if err := json.Unmarshal([]byte(alphaJSON), &cr.Alpha); err != nil {
			return nil, err
		}
	}
	// Legacy-строка (до spec_13): base_json пуст → синтезируем v2 из legacy-колонок
	// (§13) через NormalizeCreative (legacy kind решает placement fullscreen|adzone).
	if len(cr.Base) == 0 {
		model.NormalizeCreative(&cr)
	}
	if cr.Alpha == nil {
		cr.Alpha = []model.AlphaLayer{}
	}
	return &cr, nil
}

// targetsFor читает посуточные брони кампании, упорядоченные по плееру/дате/позиции.
func (s *Store) targetsFor(campaignID string) ([]model.CampaignTarget, error) {
	rows, err := s.db.Query(`SELECT player_id, slot_pos, day FROM campaign_targets
		WHERE campaign_id = ? ORDER BY player_id, day, slot_pos`, campaignID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.CampaignTarget{}
	for rows.Next() {
		var t model.CampaignTarget
		if err := rows.Scan(&t.PlayerID, &t.SlotPos, &t.Date); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// BookingsForPlayers возвращает посуточные брони (позиция, день) на указанных
// плеерах из scheduled/active кампаний (кроме excludeCampaignID) в периоде
// [start,end] — вход движка конфликтов (spec_6 §5) и матрицы занятости.
func (s *Store) bookingsForPlayers(tenant string, playerIDs []string, excludeCampaignID, start, end string) ([]plan.Booking, error) {
	if len(playerIDs) == 0 {
		return nil, nil
	}
	ph := make([]string, len(playerIDs))
	args := make([]any, 0, len(playerIDs)+3)
	for i, id := range playerIDs {
		ph[i] = "?"
		args = append(args, id)
	}
	args = append(args, tenant, excludeCampaignID, start, end)
	q := `SELECT t.player_id, t.slot_pos, t.day, c.id, c.partner_id, COALESCE(p.name,'')
		FROM campaign_targets t
		JOIN campaigns c ON c.id = t.campaign_id
		LEFT JOIN partners p ON p.id = c.partner_id
		WHERE t.player_id IN (` + strings.Join(ph, ",") + `)
		  AND c.tenant_id = ?
		  AND c.status IN ('scheduled','active') AND c.id != ?
		  AND t.day >= ? AND t.day <= ?`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []plan.Booking{}
	for rows.Next() {
		var b plan.Booking
		if err := rows.Scan(&b.PlayerID, &b.SlotPos, &b.Day, &b.CampaignID, &b.PartnerID,
			&b.PartnerName); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// scanCampaign считывает одну строку кампании из *sql.Row или *sql.Rows.
func scanCampaign(sc scanner) (model.Campaign, error) {
	var c model.Campaign
	var created string
	if err := sc.Scan(&c.ID, &c.Name, &c.PartnerID, &c.ContractSlotID, &c.StartDate, &c.EndDate,
		&c.SlotsPerPlayer, &c.Status, &created, &c.TenantID); err != nil {
		return c, err
	}
	if t, err := time.Parse(time.RFC3339, created); err == nil {
		c.CreatedAt = t
	}
	c.Targets = []model.CampaignTarget{}
	return c, nil
}
