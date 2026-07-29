package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"ledcasthub/internal/auth"
	"ledcasthub/internal/hubclock"
	"ledcasthub/internal/licensedclient"
	"ledcasthub/internal/model"
	"ledcasthub/internal/store"
)

// Лицензирование на стороне хаба (spec_17 §11.2, §8.1).

const licPlayerID = "screen-lic"

// licRig — хаб с одним pull-плеером и подставным лицензионным сервисом.
type licRig struct {
	srv      *httptest.Server
	store    *store.Store
	token    string
	licensed *httptest.Server // подставной сервис; nil = лицензирование выключено
}

// newLicRig поднимает хаб. licensedHandler == nil → LICENSED_URL пуст.
func newLicRig(t *testing.T, licensedHandler http.HandlerFunc) *licRig {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	p := model.Player{
		ID: licPlayerID, Name: "Экран", Mode: model.PlayerModePull,
		PullToken: "player-secret", LicenseKey: "LC-AAAAA-BBBBB-CCCCC",
	}
	if err := scopedOf(db).SavePlayer(p); err != nil {
		t.Fatal(err)
	}

	rig := &licRig{store: db, token: p.PullToken}

	var client *licensedclient.Client
	if licensedHandler != nil {
		rig.licensed = httptest.NewServer(licensedHandler)
		t.Cleanup(rig.licensed.Close)
		client = licensedclient.New(rig.licensed.URL, "hub-secret", "hub-test")
	} else {
		client = licensedclient.New("", "", "")
	}

	clock, err := hubclock.New("UTC", 0)
	if err != nil {
		t.Fatal(err)
	}
	seedAdminSession(t, db)
	rig.srv = httptest.NewServer(Router(withAuth(db, Deps{
		Clock: clock, Licensed: client, Version: "test",
	})))
	t.Cleanup(rig.srv.Close)
	return rig
}

func (r *licRig) do(t *testing.T, method, path, body string) (int, string) {
	t.Helper()
	var rdr *strings.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	} else {
		rdr = strings.NewReader("")
	}
	req, err := http.NewRequest(method, r.srv.URL+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

// verdictHandler — подставной сервис, всегда отвечающий одним вердиктом.
func verdictHandler(verdict string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp := licensedclient.Response{Verdict: verdict}
		if verdict == licensedclient.VerdictOK {
			resp.Lease = json.RawMessage(`{"v":1,"expiresAt":"2026-08-01T00:00:00Z"}`)
			resp.LeaseSig = "подпись"
		} else {
			resp.Message = "нельзя"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}
}

const beatBody = `{"licenseKey":"LC-AAAAA-BBBBB-CCCCC","instanceId":"inst-1","nonce":"n1"}`

func TestHeartbeatRelayed(t *testing.T) {
	var gotAuth, gotHub, gotKey string
	r := newLicRig(t, func(w http.ResponseWriter, req *http.Request) {
		gotAuth = req.Header.Get("Authorization")
		var hb licensedclient.Heartbeat
		_ = json.NewDecoder(req.Body).Decode(&hb)
		gotHub, gotKey = hb.HubID, hb.LicenseKey
		verdictHandler(licensedclient.VerdictOK)(w, req)
	})

	code, body := r.do(t, http.MethodPost, "/api/players/"+licPlayerID+"/license", beatBody)
	if code != http.StatusOK {
		t.Fatalf("код %d: %s", code, body)
	}
	if gotAuth != "Bearer hub-secret" {
		t.Errorf("сервису предъявлен %q", gotAuth)
	}
	if gotHub != "hub-test" {
		t.Errorf("hubId = %q", gotHub)
	}
	if gotKey != "LC-AAAAA-BBBBB-CCCCC" {
		t.Errorf("ключ = %q", gotKey)
	}

	// Аренда должна доехать до плеера ровно теми же байтами, какими пришла:
	// подпись считается по представлению (spec_17 §7.3).
	if !strings.Contains(body, `"expiresAt":"2026-08-01T00:00:00Z"`) {
		t.Errorf("аренда не доехала: %s", body)
	}

	p, err := scopedOf(r.store).GetPlayer(licPlayerID)
	if err != nil {
		t.Fatal(err)
	}
	if p.LicenseState != licensedclient.VerdictOK {
		t.Errorf("вердикт не закэширован: %q", p.LicenseState)
	}
	if p.LicenseExpiresAt != "2026-08-01T00:00:00Z" {
		t.Errorf("срок аренды не закэширован: %q", p.LicenseExpiresAt)
	}
	if p.LicenseCheckedAt == "" {
		t.Error("не отмечено время проверки")
	}
}

// Экран не должен уметь предъявить ЧУЖОЙ ключ, подменив тело запроса.
func TestHeartbeatUsesRegistryKey(t *testing.T) {
	var gotKey string
	r := newLicRig(t, func(w http.ResponseWriter, req *http.Request) {
		var hb licensedclient.Heartbeat
		_ = json.NewDecoder(req.Body).Decode(&hb)
		gotKey = hb.LicenseKey
		verdictHandler(licensedclient.VerdictOK)(w, req)
	})
	r.do(t, http.MethodPost, "/api/players/"+licPlayerID+"/license",
		`{"licenseKey":"LC-ЧУЖОЙ-КЛЮЧ-XXXXX","instanceId":"inst-1"}`)
	if gotKey != "LC-AAAAA-BBBBB-CCCCC" {
		t.Fatalf("в сервис ушёл подменённый ключ %q", gotKey)
	}
}

// Главное свойство §8.1: заблокированная лицензия → 409 на /plan.
func TestPlanBlockedByLicense(t *testing.T) {
	for _, verdict := range []string{
		licensedclient.VerdictConflict,
		licensedclient.VerdictRevoked,
		licensedclient.VerdictSuspended,
		licensedclient.VerdictExpired,
		licensedclient.VerdictBoundMismatch,
	} {
		t.Run(verdict, func(t *testing.T) {
			r := newLicRig(t, verdictHandler(verdict))

			// До хартбита вердикта нет — план отдаётся.
			if code, _ := r.do(t, http.MethodGet, "/api/players/"+licPlayerID+"/plan", ""); code != http.StatusOK {
				t.Fatalf("план до проверки лицензии: код %d", code)
			}

			r.do(t, http.MethodPost, "/api/players/"+licPlayerID+"/license", beatBody)

			code, body := r.do(t, http.MethodGet, "/api/players/"+licPlayerID+"/plan", "")
			if code != http.StatusConflict {
				t.Fatalf("код %d, ждали 409", code)
			}
			if !strings.Contains(body, "LICENSE_BLOCKED") {
				t.Fatalf("нет кода ошибки: %s", body)
			}
			if !strings.Contains(body, verdict) {
				t.Errorf("в ответе нет причины %q: %s", verdict, body)
			}
		})
	}
}

func TestPlanServedWhenLicenseOK(t *testing.T) {
	r := newLicRig(t, verdictHandler(licensedclient.VerdictOK))
	r.do(t, http.MethodPost, "/api/players/"+licPlayerID+"/license", beatBody)
	if code, body := r.do(t, http.MethodGet, "/api/players/"+licPlayerID+"/plan", ""); code != http.StatusOK {
		t.Fatalf("код %d: %s", code, body)
	}
}

// Падение лицензирования НЕ имеет права останавливать раздачу (§11.2).
func TestLicensedOutageDoesNotStopPlans(t *testing.T) {
	r := newLicRig(t, verdictHandler(licensedclient.VerdictOK))
	r.do(t, http.MethodPost, "/api/players/"+licPlayerID+"/license", beatBody)

	// Сервис лёг.
	r.licensed.Close()

	code, _ := r.do(t, http.MethodPost, "/api/players/"+licPlayerID+"/license", beatBody)
	if code != http.StatusServiceUnavailable {
		t.Fatalf("хартбит: код %d, ждали 503", code)
	}
	// Прежний вердикт не затёрт — экран продолжает получать планы.
	p, _ := scopedOf(r.store).GetPlayer(licPlayerID)
	if p.LicenseState != licensedclient.VerdictOK {
		t.Fatalf("вердикт затёрт на %q при падении сервиса", p.LicenseState)
	}
	if code, _ := r.do(t, http.MethodGet, "/api/players/"+licPlayerID+"/plan", ""); code != http.StatusOK {
		t.Fatalf("план не отдан при недоступном лицензировании: код %d", code)
	}
}

// Лицензирование выключено (нет LICENSED_URL) — парк работает как раньше.
func TestLicensingDisabled(t *testing.T) {
	r := newLicRig(t, nil)

	code, body := r.do(t, http.MethodPost, "/api/players/"+licPlayerID+"/license", beatBody)
	if code != http.StatusOK {
		t.Fatalf("код %d: %s", code, body)
	}
	if !strings.Contains(body, licensedclient.VerdictOK) {
		t.Errorf("вердикт при выключенном лицензировании: %s", body)
	}
	if code, _ := r.do(t, http.MethodGet, "/api/players/"+licPlayerID+"/plan", ""); code != http.StatusOK {
		t.Fatalf("план: код %d", code)
	}
}

// Неизвестное состояние — не блокировка: так выглядит парк, поднятый до
// лицензирования, и экран, с которого ещё не было ни одного хартбита.
func TestUnknownStateIsNotBlocking(t *testing.T) {
	for _, state := range []string{"", "какая-то будущая строка"} {
		if licensedclient.Blocking(state) {
			t.Errorf("состояние %q сочтено блокирующим", state)
		}
	}
	for _, state := range []string{
		licensedclient.VerdictConflict, licensedclient.VerdictRevoked,
		licensedclient.VerdictSuspended, licensedclient.VerdictExpired,
		licensedclient.VerdictUnknownKey, licensedclient.VerdictBoundMismatch,
	} {
		if !licensedclient.Blocking(state) {
			t.Errorf("состояние %q не сочтено блокирующим", state)
		}
	}
}

func TestHeartbeatNeedsPlayerAuth(t *testing.T) {
	r := newLicRig(t, verdictHandler(licensedclient.VerdictOK))
	req, _ := http.NewRequest(http.MethodPost, r.srv.URL+"/api/players/"+licPlayerID+"/license",
		strings.NewReader(beatBody))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("код %d, ждали 401", resp.StatusCode)
	}
}

func TestHeartbeatRequiresInstanceID(t *testing.T) {
	r := newLicRig(t, verdictHandler(licensedclient.VerdictOK))
	code, _ := r.do(t, http.MethodPost, "/api/players/"+licPlayerID+"/license",
		`{"licenseKey":"LC-AAAAA-BBBBB-CCCCC"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("код %d, ждали 400", code)
	}
}

// Ключ уезжает в провижн-бандл: оператор переносит всю конфигурацию за раз.
func TestProvisionCarriesLicenseKey(t *testing.T) {
	r := newLicRig(t, nil)
	req, _ := http.NewRequest(http.MethodGet,
		r.srv.URL+"/api/players/"+licPlayerID+"/provision", nil)
	// Провижн-бандл — админская ручка (spec_18 §8): нужна сессия.
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieDev, Value: testSessionTok})
	req.Header.Set("X-CSRF-Token", testCSRF())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var b map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&b); err != nil {
		t.Fatal(err)
	}
	if b["licenseKey"] != "LC-AAAAA-BBBBB-CCCCC" {
		t.Fatalf("в бандле нет ключа: %+v", b)
	}
}

// Сохранение формы экрана не должно затирать кэш вердикта: это наблюдение из
// другого источника, а не поле формы.
func TestSavePlayerKeepsLicenseVerdict(t *testing.T) {
	r := newLicRig(t, verdictHandler(licensedclient.VerdictConflict))
	r.do(t, http.MethodPost, "/api/players/"+licPlayerID+"/license", beatBody)

	p, _ := scopedOf(r.store).GetPlayer(licPlayerID)
	if p.LicenseState != licensedclient.VerdictConflict {
		t.Fatalf("вердикт %q", p.LicenseState)
	}
	p.Name = "Переименованный экран"
	if err := scopedOf(r.store).SavePlayer(p); err != nil {
		t.Fatal(err)
	}
	after, _ := scopedOf(r.store).GetPlayer(licPlayerID)
	if after.LicenseState != licensedclient.VerdictConflict {
		t.Fatalf("после сохранения формы вердикт стал %q", after.LicenseState)
	}
	if after.Name != "Переименованный экран" {
		t.Fatal("имя не сохранилось")
	}
}
