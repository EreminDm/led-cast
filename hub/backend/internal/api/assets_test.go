package api

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"ledcasthub/internal/model"
	"ledcasthub/internal/store"
)

// newTestEnv — как newTestHandler, но со store для прямого посева ассетов
// (upload через media в тестах недоступен — нет ffprobe).
func newTestEnv(t *testing.T) (http.Handler, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	seedAdminSession(t, st)
	return Router(withAuth(st, Deps{})), st
}

// TestAssetPartnerGates — ревизия 2 spec_6 (§4.5, §5.5): ролик принадлежит
// партнёру, чужой ролик в кампании невозможен, in-use запреты работают.
func TestAssetPartnerGates(t *testing.T) {
	h, st := newTestEnv(t)

	// Загрузка без партнёра / с неизвестным партнёром.
	if rr := do(t, h, "POST", "/api/assets", "", ""); rr.Code != 400 {
		t.Fatalf("upload without partnerId: expected 400, got %d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "POST", "/api/assets?partnerId=ghost", "", ""); rr.Code != 422 {
		t.Fatalf("upload unknown partner: expected 422, got %d %s", rr.Code, rr.Body)
	}

	// Посев: два партнёра, ролик у pepsi, экран.
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(scopedOf(st).SavePartner(model.Partner{ID: "pepsi", Name: "Pepsi"}))
	must(scopedOf(st).SavePartner(model.Partner{ID: "fanta", Name: "Fanta"}))
	must(scopedOf(st).SaveAsset(model.Asset{ID: "a-pepsi", PartnerID: "pepsi", Kind: "video", Name: "pepsi.mp4", DurSec: 15}))
	if rr := do(t, h, "POST", "/api/players", "", `{"id":"p1","name":"Экран 1","adSlots":14}`); rr.Code != 200 {
		t.Fatalf("register player: %d %s", rr.Code, rr.Body)
	}

	// Библиотека партнёра: у fanta пусто, у pepsi один ролик.
	rr := do(t, h, "GET", "/api/partners/pepsi/assets", "", "")
	var got []model.Asset
	must(json.Unmarshal(rr.Body.Bytes(), &got))
	if rr.Code != 200 || len(got) != 1 || got[0].ID != "a-pepsi" {
		t.Fatalf("pepsi assets: %d %s", rr.Code, rr.Body)
	}
	rr = do(t, h, "GET", "/api/partners/fanta/assets", "", "")
	must(json.Unmarshal(rr.Body.Bytes(), &got))
	if len(got) != 0 {
		t.Fatalf("fanta assets should be empty: %s", rr.Body)
	}
	if rr := do(t, h, "GET", "/api/partners/ghost/assets", "", ""); rr.Code != 404 {
		t.Fatalf("ghost assets: expected 404, got %d", rr.Code)
	}

	// Кампания fanta с роликом pepsi → 422 ASSET_PARTNER_MISMATCH.
	fantaBody := `{"name":"Fanta","partnerId":"fanta","startDate":"2026-07-01","endDate":"2026-07-31",
		"status":"scheduled","creative":{"kind":"standard","assetId":"a-pepsi"},"targets":[{"playerId":"p1"}]}`
	rr = do(t, h, "POST", "/api/campaigns", "", fantaBody)
	var body map[string]any
	must(json.Unmarshal(rr.Body.Bytes(), &body))
	if rr.Code != 422 || body["code"] != "ASSET_PARTNER_MISMATCH" {
		t.Fatalf("expected 422 ASSET_PARTNER_MISMATCH, got %d %s", rr.Code, rr.Body)
	}

	// Неизвестный ролик → 422 UNKNOWN_ASSET.
	rr = do(t, h, "POST", "/api/campaigns", "", `{"name":"X","partnerId":"pepsi","startDate":"2026-07-01",
		"endDate":"2026-07-31","status":"scheduled","creative":{"kind":"standard","assetId":"nope"},"targets":[{"playerId":"p1"}]}`)
	must(json.Unmarshal(rr.Body.Bytes(), &body))
	if rr.Code != 422 || body["code"] != "UNKNOWN_ASSET" {
		t.Fatalf("expected 422 UNKNOWN_ASSET, got %d %s", rr.Code, rr.Body)
	}

	// Свой ролик → создаётся; durSec слота наследуется от ассета (15).
	pepsiBody := `{"id":"cmp-p","name":"Pepsi","partnerId":"pepsi","startDate":"2026-07-01","endDate":"2026-07-31",
		"status":"scheduled","creative":{"kind":"standard","assetId":"a-pepsi","durSec":0},"targets":[{"playerId":"p1"}]}`
	if rr := do(t, h, "POST", "/api/campaigns", "", pepsiBody); rr.Code != 200 {
		t.Fatalf("pepsi campaign: %d %s", rr.Code, rr.Body)
	}
	rr = do(t, h, "GET", "/api/players/p1/playlist?date=2026-07-10", "", "")
	var pl model.CompiledPlaylist
	must(json.Unmarshal(rr.Body.Bytes(), &pl))
	if len(pl.Items) != 1 || pl.Items[0].DurSec != 15 {
		t.Fatalf("expected 1 item with durSec=15 from asset, got %s", rr.Body)
	}

	// Ролик занят кампанией → 409 ASSET_IN_USE; партнёр с контентом → 409 PARTNER_IN_USE.
	rr = do(t, h, "DELETE", "/api/assets/a-pepsi", "", "")
	must(json.Unmarshal(rr.Body.Bytes(), &body))
	if rr.Code != 409 || body["code"] != "ASSET_IN_USE" {
		t.Fatalf("expected 409 ASSET_IN_USE, got %d %s", rr.Code, rr.Body)
	}
	rr = do(t, h, "DELETE", "/api/partners/pepsi", "", "")
	must(json.Unmarshal(rr.Body.Bytes(), &body))
	if rr.Code != 409 || body["code"] != "PARTNER_IN_USE" {
		t.Fatalf("expected 409 PARTNER_IN_USE, got %d %s", rr.Code, rr.Body)
	}

	// Отмена кампании освобождает ролик; пустого партнёра можно удалить.
	if rr := do(t, h, "DELETE", "/api/campaigns/cmp-p", "", ""); rr.Code != 204 {
		t.Fatalf("delete campaign: %d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "DELETE", "/api/assets/a-pepsi", "", ""); rr.Code != 204 {
		t.Fatalf("delete freed asset: %d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "DELETE", "/api/partners/pepsi", "", ""); rr.Code != 204 {
		t.Fatalf("delete empty partner: %d %s", rr.Code, rr.Body)
	}
}
