package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"ledcasthub/internal/model"
)

// TestWidgetsCatalog — GET /api/widgets отдаёт реестр типов виджетов (spec_15 §8):
// присутствует time_of_day с непустыми полями карточки.
func TestWidgetsCatalog(t *testing.T) {
	h := newTestHandler(t, "")
	rr := do(t, h, "GET", "/api/widgets", "", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/widgets: %d %s", rr.Code, rr.Body)
	}
	var got []model.WidgetTypeInfo
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	var tod *model.WidgetTypeInfo
	for i := range got {
		if got[i].Type == model.WidgetTimeOfDay {
			tod = &got[i]
		}
	}
	if tod == nil {
		t.Fatalf("реестр без time_of_day: %+v", got)
	}
	if tod.Title == "" || tod.Summary == "" || tod.HowTo == "" || tod.MaxN <= 0 {
		t.Fatalf("карточка time_of_day с пустыми полями: %+v", *tod)
	}
}
