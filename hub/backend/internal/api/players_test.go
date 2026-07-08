package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

// TestPlayerUniqueness — адрес и имя экрана уникальны в реестре hub;
// upsert того же id дублем не считается.
func TestPlayerUniqueness(t *testing.T) {
	h := newTestHandler(t, "")
	if rr := do(t, h, "POST", "/api/players", "", `{"id":"p1","name":"Экран 1","baseUrl":"http://10.0.0.5:8080","adSlots":14}`); rr.Code != 200 {
		t.Fatalf("create p1: %d %s", rr.Code, rr.Body)
	}

	cases := []struct {
		name, body, wantCode string
	}{
		{"same baseUrl (trailing slash + case)", `{"id":"p2","name":"Экран 2","baseUrl":"HTTP://10.0.0.5:8080/","adSlots":14}`, "DUPLICATE_BASE_URL"},
		{"same name (case-insensitive)", `{"id":"p2","name":"экран 1","baseUrl":"http://10.0.0.6:8080","adSlots":14}`, "DUPLICATE_NAME"},
	}
	for _, c := range cases {
		rr := do(t, h, "POST", "/api/players", "", c.body)
		if rr.Code != http.StatusConflict {
			t.Fatalf("%s: expected 409, got %d %s", c.name, rr.Code, rr.Body)
		}
		var body map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body["code"] != c.wantCode {
			t.Fatalf("%s: expected %s, got %v", c.name, c.wantCode, body["code"])
		}
	}

	// Обновление самого p1 (тот же id, тот же адрес/имя) — не дубль.
	if rr := do(t, h, "PUT", "/api/players/p1", "", `{"id":"p1","name":"Экран 1","baseUrl":"http://10.0.0.5:8080","adSlots":10}`); rr.Code != 200 {
		t.Fatalf("update p1: %d %s", rr.Code, rr.Body)
	}
	// Другой адрес и имя — создаётся.
	if rr := do(t, h, "POST", "/api/players", "", `{"id":"p2","name":"Экран 2","baseUrl":"http://10.0.0.6:8080","adSlots":14}`); rr.Code != 200 {
		t.Fatalf("create p2: %d %s", rr.Code, rr.Body)
	}
}
