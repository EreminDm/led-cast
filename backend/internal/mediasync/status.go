package mediasync

import "ledcast/internal/model"

// Kick запускает внеочередную реконсиляцию (докачать недостающее / ретрай упавших) —
// «синхронизировать сейчас» из админки (spec_10), не дожидаясь поллинга/суточного тика.
func (s *Syncer) Kick() { s.kick() }

// AssetStatus — состояние одного НЕ-готового ассета окна (spec_11 §3): sha + что с
// ним (downloading|pending|failed) и процент активной докачки. Готовые ассеты в
// отчёт не попадают — hub считает их ready по отсутствию в списке.
type AssetStatus struct {
	SHA     string  `json:"sha"`
	State   string  `json:"state"`
	Percent float64 `json:"percent,omitempty"`
}

// WindowStatus — агрегат готовности окна недели: сколько файлов/байт готово из
// нужного + компактная карта не-готовых. Питает отчёт плеера (7.7 → spec_11): hub
// рисует байтовый % и модалку слотов, не имея прямого доступа к плееру за NAT.
type WindowStatus struct {
	Ready      int
	Total      int
	BytesReady int64
	BytesTotal int64
	NotReady   []AssetStatus
}

// WindowStatus считает статус по текущему плану: для каждого уникального медиа —
// готово (карта hub_assets) / качается (активная передача по sha, с процентом) /
// упало / в очереди. Байты: готовые целиком + принятое активных передач.
func (s *Syncer) WindowStatus() WindowStatus {
	plan, ok := s.plan()
	if !ok {
		return WindowStatus{}
	}
	tx := s.transfersBySha()
	var ws WindowStatus
	seen := map[string]bool{}
	for _, m := range plan.Media {
		if m.SHA256 == "" || seen[m.SHA256] {
			continue
		}
		seen[m.SHA256] = true
		ws.Total++
		ws.BytesTotal += m.Size
		if s.have(m.SHA256) {
			ws.Ready++
			ws.BytesReady += m.Size
			continue
		}
		st, pctv := "pending", 0.0
		if t, in := tx[m.SHA256]; in {
			switch t.Status {
			case model.TransferFailed:
				st = "failed"
			case model.TransferVerifying, model.TransferIngesting:
				st = "verifying" // байты есть, идёт проверка/ингест
				ws.BytesReady += minI64(t.Received, m.Size)
			case model.TransferDownloading:
				ws.BytesReady += minI64(t.Received, m.Size)
				if m.Size > 0 && t.Received >= m.Size {
					st = "verifying" // все байты получены, финализация
				} else {
					st = "downloading"
					pctv = pctOf(t.Received, m.Size)
				}
			}
		}
		ws.NotReady = append(ws.NotReady, AssetStatus{SHA: m.SHA256, State: st, Percent: pctv})
	}
	return ws
}

// transfersBySha индексирует передачи по SHA256; при нескольких на один sha
// предпочитает активную (идёт/верификация/ингест).
func (s *Syncer) transfersBySha() map[string]model.Transfer {
	out := map[string]model.Transfer{}
	ts, err := s.cfg.Store.ListTransfers()
	if err != nil {
		return out
	}
	for _, t := range ts {
		if t.SHA256 == "" {
			continue
		}
		cur, in := out[t.SHA256]
		if !in || (activeTx(t.Status) && !activeTx(cur.Status)) {
			out[t.SHA256] = t
		}
	}
	return out
}

func activeTx(st string) bool {
	return st == model.TransferDownloading || st == model.TransferVerifying || st == model.TransferIngesting
}

func pctOf(received, size int64) float64 {
	if size <= 0 {
		return 0
	}
	return float64(int(float64(received)/float64(size)*1000+0.5)) / 10
}

func minI64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
