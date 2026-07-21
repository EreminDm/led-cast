package api

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"ledcastlicensed/internal/auth"
	"ledcastlicensed/internal/conflict"
	"ledcastlicensed/internal/lease"
	"ledcastlicensed/internal/licensekey"
	"ledcastlicensed/internal/model"
	"ledcastlicensed/internal/store"
	"ledcastlicensed/internal/web"
)

const hubToken = "секрет-хаба"

type rig struct {
	srv    *httptest.Server
	store  *store.Store
	signer *lease.Signer
	key    string
}

// setup — стенд по умолчанию.
//
// Secure=false намеренно: httptest работает по http, а Secure-куку клиент по
// http обратно НЕ отправит. Сквозные сценарии входа поэтому гоняем в
// отладочном режиме, а прод-форму куки проверяем отдельно, глядя на заголовок
// Set-Cookie (setupSecure) — именно на стыке этих двух режимов и пряталась
// поломка с префиксом __Host-.
func setup(t *testing.T) *rig { return newRig(t, false) }

// setupSecure — стенд в прод-режиме: только для проверки атрибутов куки.
func setupSecure(t *testing.T) *rig { return newRig(t, true) }

func newRig(t *testing.T, secure bool) *rig {
	t.Helper()
	dir := t.TempDir()

	signer, _, err := lease.LoadOrCreate(filepath.Join(dir, "lease-key.ed25519"))
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "licensed.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	now := time.Now().UTC()
	c, err := st.CreateClient("ТОО Пример", "+7 700 000 00 00", "", now)
	if err != nil {
		t.Fatal(err)
	}
	key, err := licensekey.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateLicense(model.License{
		Key: key, ClientID: c.ID, Status: model.StatusActive, State: model.StateOK,
		Enforcement: model.EnforceFreeze, Label: "ТРЦ Достык, фасад",
		IssuedAt: now.Format(time.RFC3339),
	}, now); err != nil {
		t.Fatal(err)
	}

	renderer, err := web.New()
	if err != nil {
		t.Fatal(err)
	}
	h, err := Router(Deps{
		Store: st, Signer: signer, HubToken: hubToken, Version: "test",
		Auth: auth.New(st), Web: renderer, Secure: secure,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &rig{srv: srv, store: st, signer: signer, key: key}
}

func (r *rig) beat(t *testing.T, body heartbeatRequest, token string) (int, heartbeatResponse) {
	t.Helper()
	b, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, r.srv.URL+"/v1/heartbeat", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out heartbeatResponse
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// Полный путь: хартбит → аренда → проверка подписи ровно так, как её будет
// проверять плеер (§7.3). Если этот тест зелёный, цепочка сходится целиком.
func TestHeartbeatIssuesVerifiableLease(t *testing.T) {
	r := setup(t)
	pubs := []ed25519.PublicKey{r.signer.PublicKey()}

	code, resp := r.beat(t, heartbeatRequest{
		LicenseKey: r.key, PlayerID: "screen-r19f", InstanceID: "inst-1",
		Nonce: "nonce-абв", AgentVersion: "0.9.3",
	}, hubToken)

	if code != http.StatusOK || resp.Verdict != conflict.VerdictOK {
		t.Fatalf("код %d, вердикт %q", code, resp.Verdict)
	}

	l, err := lease.Verify(resp.Lease, resp.LeaseSig, pubs)
	if err != nil {
		t.Fatalf("плеер не смог проверить аренду: %v", err)
	}
	if err := l.Check("screen-r19f", r.key, time.Now()); err != nil {
		t.Fatalf("Check: %v", err)
	}
	if l.Nonce != "nonce-абв" {
		// Эхо nonce — то, что отличает свежий ответ от переигранного.
		t.Fatalf("nonce = %q, ждали эхо запроса", l.Nonce)
	}
	if l.Enforcement != model.EnforceFreeze {
		t.Fatalf("enforcement = %q", l.Enforcement)
	}
	if resp.RenewAfter == "" {
		t.Fatal("нет renewAfter — плеер не узнает, когда обновляться")
	}

	// Ключ был выпущен без player_id: TOFU обязан замкнуть его на первый
	// предъявивший экран (§2.1).
	lic, err := r.store.GetLicense(r.key)
	if err != nil {
		t.Fatal(err)
	}
	if lic.BoundPlayer != "screen-r19f" {
		t.Fatalf("bound_player = %q, TOFU не сработал", lic.BoundPlayer)
	}
}

func TestHeartbeatRequiresHubToken(t *testing.T) {
	r := setup(t)
	body := heartbeatRequest{LicenseKey: r.key, PlayerID: "p", InstanceID: "i"}

	for name, tok := range map[string]string{"без токена": "", "чужой токен": "не тот"} {
		if code, _ := r.beat(t, body, tok); code != http.StatusUnauthorized {
			t.Errorf("%s: код %d, ждали 401", name, code)
		}
	}
}

// Сценарий §15.3 через HTTP: оба получают отказ, ни один не «выигрывает гонку».
func TestCloneDeniedToBothOverHTTP(t *testing.T) {
	r := setup(t)

	if _, resp := r.beat(t, heartbeatRequest{LicenseKey: r.key, PlayerID: "screen-a",
		InstanceID: "inst-1"}, hubToken); resp.Verdict != conflict.VerdictOK {
		t.Fatalf("оригинал: %+v", resp)
	}
	// Клон: презумпция перезапуска, аренда пока выдаётся.
	if _, resp := r.beat(t, heartbeatRequest{LicenseKey: r.key, PlayerID: "screen-a",
		InstanceID: "inst-2"}, hubToken); resp.Verdict != conflict.VerdictOK {
		t.Fatalf("первый хартбит клона: %+v", resp)
	}
	// Оригинал отозвался снова — доказательство.
	_, resp := r.beat(t, heartbeatRequest{LicenseKey: r.key, PlayerID: "screen-a",
		InstanceID: "inst-1"}, hubToken)
	if resp.Verdict != conflict.VerdictConflict {
		t.Fatalf("конфликт не объявлен: %+v", resp)
	}
	if len(resp.Lease) != 0 || resp.LeaseSig != "" {
		t.Fatal("при конфликте аренда не должна выдаваться")
	}
	if resp.Message == "" {
		t.Fatal("отказ без объяснения — оператор не поймёт, что случилось")
	}

	// И клону тоже.
	_, resp2 := r.beat(t, heartbeatRequest{LicenseKey: r.key, PlayerID: "screen-a",
		InstanceID: "inst-2"}, hubToken)
	if resp2.Verdict != conflict.VerdictConflict {
		t.Fatalf("клон всё ещё работает: %+v", resp2)
	}
}

func TestHeartbeatRejects(t *testing.T) {
	r := setup(t)

	t.Run("ключ с опечаткой", func(t *testing.T) {
		// Портим последний символ — контрольный не сойдётся.
		broken := r.key[:len(r.key)-1] + "0"
		if broken == r.key {
			broken = r.key[:len(r.key)-1] + "1"
		}
		_, resp := r.beat(t, heartbeatRequest{LicenseKey: broken,
			PlayerID: "p", InstanceID: "i"}, hubToken)
		if resp.Verdict != conflict.VerdictUnknownKey {
			t.Fatalf("%+v", resp)
		}
	})

	t.Run("чужой экран после привязки", func(t *testing.T) {
		r.beat(t, heartbeatRequest{LicenseKey: r.key, PlayerID: "screen-свой",
			InstanceID: "i1"}, hubToken)
		_, resp := r.beat(t, heartbeatRequest{LicenseKey: r.key, PlayerID: "screen-чужой",
			InstanceID: "i2"}, hubToken)
		if resp.Verdict != conflict.VerdictBoundMismatch {
			t.Fatalf("%+v", resp)
		}
	})

	t.Run("без обязательных полей", func(t *testing.T) {
		if code, _ := r.beat(t, heartbeatRequest{LicenseKey: r.key}, hubToken); code != http.StatusBadRequest {
			t.Fatalf("код %d, ждали 400", code)
		}
	})
}

func TestHealth(t *testing.T) {
	r := setup(t)
	resp, err := http.Get(r.srv.URL + "/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("код %d", resp.StatusCode)
	}
	var body struct {
		OK        bool   `json:"ok"`
		PublicKey string `json:"publicKey"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if !body.OK || body.PublicKey != r.signer.PublicKeyBase64() {
		t.Fatalf("%+v", body)
	}
}
