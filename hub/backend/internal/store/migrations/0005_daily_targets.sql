-- Ревизия 2 spec_6: посуточные брони позиций. Бронь = (кампания, экран,
-- позиция, ДЕНЬ) — кампания может стоять в разных позициях в разные дни.
-- Существующие брони «на весь период» разворачиваются по дням кампании.

CREATE TABLE campaign_targets_daily (
  campaign_id TEXT NOT NULL REFERENCES campaigns(id) ON DELETE CASCADE,
  player_id   TEXT NOT NULL,
  slot_pos    INTEGER NOT NULL,
  day         TEXT NOT NULL, -- YYYY-MM-DD
  PRIMARY KEY (campaign_id, player_id, slot_pos, day)
);

INSERT OR IGNORE INTO campaign_targets_daily (campaign_id, player_id, slot_pos, day)
  WITH RECURSIVE expand(campaign_id, player_id, slot_pos, day, end_date) AS (
    SELECT t.campaign_id, t.player_id, t.slot_pos, c.start_date, c.end_date
    FROM campaign_targets t JOIN campaigns c ON c.id = t.campaign_id
    UNION ALL
    SELECT campaign_id, player_id, slot_pos, date(day, '+1 day'), end_date
    FROM expand WHERE day < end_date
  )
  SELECT campaign_id, player_id, slot_pos, day FROM expand;

DROP TABLE campaign_targets;
ALTER TABLE campaign_targets_daily RENAME TO campaign_targets;

CREATE INDEX IF NOT EXISTS idx_targets_player ON campaign_targets(player_id);
CREATE INDEX IF NOT EXISTS idx_targets_player_day ON campaign_targets(player_id, day);
