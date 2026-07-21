package licenseagent

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"ledcast/internal/licenselease"
	"ledcast/internal/store"
)

const (
	playerID = "screen-r19f"
	licKey   = "LC-AAAAA-BBBBB-CCCCC"
)

// signer — подставной лицензионный сервис.
type signer struct {
	priv ed25519.PrivateKey
	pub  ed25519.PublicKey
}

func newSigner(t *testing.T) signer {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return signer{priv: priv, pub: pub}
}

// lease собирает и подписывает аренду.
//
// Без *testing.T намеренно: помощник вызывается и из обработчика подставного
// сервера, где никакого t нет. Первая версия принимала его и падала паникой,
// когда ей передали nil.
func (s signer) lease(player, key, nonce string, expires time.Time, enforcement string) (json.RawMessage, string) {
	l := licenselease.Lease{
		V: licenselease.Version, LicenseKey: key, PlayerID: player,
		IssuedAt:  time.Now().UTC().Format(time.RFC3339),
		ExpiresAt: expires.UTC().Format(time.RFC3339),
		// Пустой режим означал бы «не задан»; сервис всегда его проставляет.
		Enforcement: enforcement, Nonce: nonce,
	}
	raw, err := json.Marshal(l)
	if err != nil {
		panic(err) // структура фиксированная — отказать не может
	}
	return raw, base64.StdEncoding.EncodeToString(ed25519.Sign(s.priv, raw))
}

type rig struct {
	agent  *Agent
	store  *store.Store
	srv    *httptest.Server
	signer signer
	// beats считает принятые хартбиты, last — тело последнего.
	beats int
	last  request
}

// newRig поднимает агента с подставным хабом. handler получает разобранный
// запрос и решает, что ответить.
func newRig(t *testing.T, s signer, handler func(*rig, request) response) *rig {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "player.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	r := &rig{store: st, signer: s}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		var in request
		_ = json.Unmarshal(body, &in)
		r.beats++
		r.last = in
		out := handler(r, in)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(r.srv.Close)

	r.agent = New(Config{
		HubURL: r.srv.URL, HubToken: "player-secret", PlayerID: playerID,
		LicenseKey: licKey, Version: "0.9.3",
		TrustedKeys: []ed25519.PublicKey{s.pub},
	}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if r.agent == nil {
		t.Fatal("агент не создан")
	}
	return r
}

// okLease — обработчик, всегда выдающий действующую аренду.
func okLease(week time.Duration, enforcement string) func(*rig, request) response {
	return func(r *rig, in request) response {
		raw, sig := r.signer.lease(playerID, licKey, in.Nonce, time.Now().Add(week), enforcement)
		return response{Verdict: "ok", Lease: raw, LeaseSig: sig, Enforcement: enforcement}
	}
}

func TestHeartbeatGetsLease(t *testing.T) {
	s := newSigner(t)
	r := newRig(t, s, func(r *rig, in request) response {
		raw, sig := r.signer.lease(playerID, licKey, in.Nonce, time.Now().Add(7*24*time.Hour), licenselease.EnforceFreeze)
		return response{Verdict: "ok", Lease: raw, LeaseSig: sig}
	})

	if err := r.agent.once(context.Background()); err != nil {
		t.Fatalf("once: %v", err)
	}
	st := r.agent.State()
	if !st.HasLease || st.Verdict != "ok" {
		t.Fatalf("состояние: %+v", st)
	}
	if st.Blocked(time.Now()) {
		t.Fatal("экран заблокирован при действующей аренде")
	}

	// В запросе обязаны быть instance_id и свежий nonce.
	if r.last.InstanceID != r.agent.InstanceID() || r.last.InstanceID == "" {
		t.Fatalf("instanceId = %q", r.last.InstanceID)
	}
	if r.last.Nonce == "" || r.last.Nonce == r.last.InstanceID {
		t.Fatalf("nonce = %q — должен быть свой на каждый запрос", r.last.Nonce)
	}

	// Аренда сохранена ровно теми байтами, что пришли.
	saved, ok, err := r.store.GetLicenseLease()
	if err != nil || !ok {
		t.Fatalf("аренда не сохранена: ok=%v err=%v", ok, err)
	}
	if _, err := licenselease.Verify([]byte(saved.Raw), saved.Sig, []ed25519.PublicKey{s.pub}); err != nil {
		t.Fatalf("сохранённая аренда не проверяется: %v", err)
	}
}

// instance_id обязан быть новым при каждом запуске процесса — на этом стоит всё
// обнаружение клонов (§2.2).
func TestInstanceIDIsFreshPerProcessAndNotPersisted(t *testing.T) {
	s := newSigner(t)
	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		r := newRig(t, s, okLease(time.Hour, licenselease.EnforceFreeze))
		id := r.agent.InstanceID()
		if id == "" || seen[id] {
			t.Fatalf("instance_id повторился или пуст: %q", id)
		}
		seen[id] = true
	}

	// И его не должно быть на диске: агент отработал, аренда сохранена —
	// проверяем, что идентификатор туда не просочился.
	r := newRig(t, s, okLease(time.Hour, licenselease.EnforceFreeze))
	if err := r.agent.once(context.Background()); err != nil {
		t.Fatal(err)
	}
	saved, _, _ := r.store.GetLicenseLease()
	if saved.Raw != "" && contains(saved.Raw, r.agent.InstanceID()) {
		t.Fatal("instance_id попал в сохранённую аренду — клон стал бы неотличим")
	}
}

func contains(hay, needle string) bool {
	if needle == "" {
		return false
	}
	return len(hay) >= len(needle) && (func() bool {
		for i := 0; i+len(needle) <= len(hay); i++ {
			if hay[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	})()
}

// Аренда обязана переживать перезапуск: она привязана к player_id, а не к
// instance_id (§7.3). Иначе перезагрузка в офлайне морозила бы экран.
func TestLeaseSurvivesRestart(t *testing.T) {
	s := newSigner(t)
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "player.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	expires := time.Now().Add(7 * 24 * time.Hour)
	raw, sig := s.lease(playerID, licKey, "nonce", expires, licenselease.EnforceFreeze)
	if err := st.SaveLicenseLease(store.LicenseLease{
		Raw: string(raw), Sig: sig, LicenseKey: licKey,
		ExpiresAt: expires.UTC().Format(time.RFC3339), Enforcement: licenselease.EnforceFreeze,
	}); err != nil {
		t.Fatal(err)
	}

	// Новый процесс: другой instance_id, сети нет вовсе.
	a := New(Config{
		HubURL: "http://127.0.0.1:1", PlayerID: playerID, LicenseKey: licKey,
		TrustedKeys: []ed25519.PublicKey{s.pub},
	}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	a.bootstrap()

	got := a.State()
	if !got.HasLease {
		t.Fatal("аренда не пережила перезапуск — экран замёрз бы на ровном месте")
	}
	if got.Blocked(time.Now()) {
		t.Fatal("экран заблокирован после перезапуска при живой аренде")
	}
}

func TestBootstrapRejectsBadLease(t *testing.T) {
	s := newSigner(t)
	other := newSigner(t)

	cases := map[string]struct {
		player, key string
		expires     time.Time
		by          signer
	}{
		"чужой ключ подписи": {playerID, licKey, time.Now().Add(time.Hour), other},
		"чужой экран":        {"screen-другой", licKey, time.Now().Add(time.Hour), s},
		"чужая лицензия":     {playerID, "LC-XXXXX-XXXXX-XXXXX", time.Now().Add(time.Hour), s},
		"просроченная":       {playerID, licKey, time.Now().Add(-time.Hour), s},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			st, err := store.Open(filepath.Join(t.TempDir(), "player.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			raw, sig := c.by.lease(c.player, c.key, "n", c.expires, licenselease.EnforceFreeze)
			_ = st.SaveLicenseLease(store.LicenseLease{
				Raw: string(raw), Sig: sig, LicenseKey: c.key,
				ExpiresAt: c.expires.UTC().Format(time.RFC3339),
			})

			a := New(Config{
				HubURL: "http://127.0.0.1:1", PlayerID: playerID, LicenseKey: licKey,
				TrustedKeys: []ed25519.PublicKey{s.pub},
			}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
			a.bootstrap()

			if a.State().HasLease {
				t.Fatal("негодная аренда принята")
			}
			if _, ok, _ := st.GetLicenseLease(); ok {
				t.Fatal("негодная аренда осталась в базе")
			}
		})
	}
}

// Переигранный ответ не должен приниматься: эхо nonce отличает свежий от старого.
func TestReplayedLeaseRejected(t *testing.T) {
	s := newSigner(t)
	r := newRig(t, s, func(r *rig, in request) response {
		// Сервис отвечает с ЧУЖИМ nonce — как если бы ответ переиграли.
		raw, sig := r.signer.lease(playerID, licKey, "старый-nonce", time.Now().Add(time.Hour), licenselease.EnforceFreeze)
		return response{Verdict: "ok", Lease: raw, LeaseSig: sig}
	})
	if err := r.agent.once(context.Background()); err == nil {
		t.Fatal("аренда с чужим nonce принята")
	}
	if r.agent.State().HasLease {
		t.Fatal("состояние обновилось по переигранной аренде")
	}
}

func TestForgedLeaseRejected(t *testing.T) {
	s := newSigner(t)
	forger := newSigner(t)
	r := newRig(t, s, func(r *rig, in request) response {
		raw, sig := forger.lease(playerID, licKey, in.Nonce, time.Now().Add(time.Hour), licenselease.EnforceFreeze)
		return response{Verdict: "ok", Lease: raw, LeaseSig: sig}
	})
	if err := r.agent.once(context.Background()); err == nil {
		t.Fatal("аренда, подписанная чужим ключом, принята")
	}
}

// Явный отказ при ЖИВОЙ аренде её не отменяет: аренда подписана и действует до
// своего срока — это офлайн-запас (§7.3).
func TestDenyKeepsValidLease(t *testing.T) {
	s := newSigner(t)
	stage := 0
	r := newRig(t, s, func(r *rig, in request) response {
		if stage == 0 {
			raw, sig := r.signer.lease(playerID, licKey, in.Nonce, time.Now().Add(7*24*time.Hour), licenselease.EnforceFreeze)
			return response{Verdict: "ok", Lease: raw, LeaseSig: sig}
		}
		return response{Verdict: "conflict", Message: "второй экран", Enforcement: licenselease.EnforceFreeze}
	})

	if err := r.agent.once(context.Background()); err != nil {
		t.Fatal(err)
	}
	stage = 1
	if err := r.agent.once(context.Background()); err != nil {
		t.Fatal(err)
	}

	st := r.agent.State()
	if st.Verdict != "conflict" {
		t.Fatalf("вердикт %q", st.Verdict)
	}
	if !st.HasLease {
		t.Fatal("живая аренда отменена отказом — офлайн-запас потерян")
	}
	if st.Blocked(time.Now()) {
		t.Fatal("экран заблокирован при живой аренде")
	}
	if _, ok, _ := r.store.GetLicenseLease(); !ok {
		t.Fatal("живая аренда удалена из базы")
	}
}

// А вот отказ при ПРОСРОЧЕННОЙ аренде блокирует — запас кончился.
func TestDenyAfterExpiryBlocks(t *testing.T) {
	s := newSigner(t)
	stage := 0
	r := newRig(t, s, func(r *rig, in request) response {
		if stage == 0 {
			// Аренда на секунду — истечёт к следующему хартбиту.
			raw, sig := r.signer.lease(playerID, licKey, in.Nonce, time.Now().Add(time.Second), licenselease.EnforceFreeze)
			return response{Verdict: "ok", Lease: raw, LeaseSig: sig}
		}
		return response{Verdict: "revoked", Message: "отозвана"}
	})
	if err := r.agent.once(context.Background()); err != nil {
		t.Fatal(err)
	}
	stage = 1
	time.Sleep(1100 * time.Millisecond)
	if err := r.agent.once(context.Background()); err != nil {
		t.Fatal(err)
	}
	st := r.agent.State()
	if st.HasLease {
		t.Fatal("просроченная аренда сохранена при отказе")
	}
	if !st.Blocked(time.Now()) {
		t.Fatal("экран не заблокирован после отзыва и истечения аренды")
	}
	if _, ok, _ := r.store.GetLicenseLease(); ok {
		t.Fatal("просроченная аренда осталась в базе")
	}
}

// Недоступный хаб (в т.ч. 503, когда лежит лицензионный сервис) — НЕ отказ.
func TestHubOutageDoesNotClearLease(t *testing.T) {
	s := newSigner(t)
	stage := 0
	r := newRig(t, s, func(r *rig, in request) response {
		if stage == 0 {
			raw, sig := r.signer.lease(playerID, licKey, in.Nonce, time.Now().Add(7*24*time.Hour), licenselease.EnforceFreeze)
			return response{Verdict: "ok", Lease: raw, LeaseSig: sig}
		}
		return response{}
	})
	if err := r.agent.once(context.Background()); err != nil {
		t.Fatal(err)
	}
	stage = 1
	r.srv.Close() // хаб недоступен

	if err := r.agent.once(context.Background()); err == nil {
		t.Fatal("ожидалась ошибка связи")
	}
	st := r.agent.State()
	if !st.HasLease || st.Verdict != "ok" {
		t.Fatalf("обрыв связи изменил состояние: %+v", st)
	}
	if _, ok, _ := r.store.GetLicenseLease(); !ok {
		t.Fatal("аренда удалена из-за обрыва связи")
	}
}

// Подписчики должны узнавать о смене состояния — на этом висит blackout.
func TestOnChangeFires(t *testing.T) {
	s := newSigner(t)
	r := newRig(t, s, okLease(7*24*time.Hour, licenselease.EnforceBlackout))
	var got []State
	r.agent.OnChange(func(st State) { got = append(got, st) })

	if err := r.agent.once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 {
		t.Fatal("подписчик не вызван")
	}
	if got[len(got)-1].Enforcement != licenselease.EnforceBlackout {
		t.Fatalf("режим не доехал: %+v", got[len(got)-1])
	}
}

// Без ключа, без доверенных ключей или без хаба агент не создаётся: парк,
// поднятый до spec_17, обязан работать без изменений.
func TestDisabledConfigurations(t *testing.T) {
	s := newSigner(t)
	st, err := store.Open(filepath.Join(t.TempDir(), "player.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	for name, cfg := range map[string]Config{
		"нет ключа лицензии":    {HubURL: "http://h", PlayerID: playerID, TrustedKeys: []ed25519.PublicKey{s.pub}},
		"нет доверенных ключей": {HubURL: "http://h", PlayerID: playerID, LicenseKey: licKey},
		"нет хаба":              {PlayerID: playerID, LicenseKey: licKey, TrustedKeys: []ed25519.PublicKey{s.pub}},
	} {
		if New(cfg, st, log) != nil {
			t.Errorf("%s: агент создан, хотя лицензирование не сконфигурировано", name)
		}
	}
}
