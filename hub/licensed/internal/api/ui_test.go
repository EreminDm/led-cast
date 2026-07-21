package api

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"ledcastlicensed/internal/conflict"
	"ledcastlicensed/internal/model"
)

// panel — вошедший клиент с готовым CSRF-токеном.
type panel struct {
	*rig
	cl   *http.Client
	csrf string
}

func openPanel(t *testing.T) *panel {
	t.Helper()
	r := setup(t)
	cl, secret := initUI(t, r)
	login(t, r, cl, secret)
	return &panel{rig: r, cl: cl, csrf: csrfFrom(t, r, cl)}
}

func (p *panel) get(t *testing.T, path string) (int, string) {
	t.Helper()
	resp, err := p.cl.Get(p.srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode, readAll(t, resp)
}

func (p *panel) post(t *testing.T, path string, form url.Values) (int, string) {
	t.Helper()
	form.Set("csrf", p.csrf)
	resp, err := p.cl.PostForm(p.srv.URL+path, form)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if loc := resp.Header.Get("Location"); resp.StatusCode == http.StatusSeeOther && loc != "" {
		return resp.StatusCode, loc
	}
	return resp.StatusCode, readAll(t, resp)
}

var keyRe = regexp.MustCompile(`LC-[0-9A-Z]{5}-[0-9A-Z]{5}-[0-9A-Z]{5}`)

// Полный рабочий цикл владельца: завести клиента → выпустить ключ → увидеть
// его в реестре и в карточке.
func TestMintFlow(t *testing.T) {
	p := openPanel(t)

	code, _ := p.post(t, "/clients", url.Values{
		"name": {"ТОО Достык Медиа"}, "contact": {"+7 700 000 00 00"},
	})
	if code != http.StatusSeeOther {
		t.Fatalf("клиент не заведён: код %d", code)
	}
	_, body := p.get(t, "/clients")
	if !strings.Contains(body, "ТОО Достык Медиа") {
		t.Fatal("клиента нет в списке")
	}

	// Имя клиента уникально — второй раз не проходит.
	_, loc := p.post(t, "/clients", url.Values{"name": {"ТОО Достык Медиа"}})
	if !strings.Contains(loc, "err=") {
		t.Error("дубликат клиента принят молча")
	}

	clientID := clientIDFrom(t, p)
	code, body = p.post(t, "/mint", url.Values{
		"client": {clientID}, "label": {"ТРЦ Достык, фасад"},
		"until": {"2027-01-31"}, "enforcement": {"freeze"},
	})
	if code != http.StatusOK {
		t.Fatalf("выпуск: код %d, тело %.200s", code, body)
	}
	key := keyRe.FindString(body)
	if key == "" {
		t.Fatal("ключ не показан после выпуска")
	}
	// Дата показывается включительно: оператор ввёл 31-е и должен увидеть 31-е.
	if !strings.Contains(body, "2027-01-31") {
		t.Errorf("срок показан не тем днём, что введён:\n%.400s", body)
	}

	_, body = p.get(t, "/")
	if !strings.Contains(body, key) {
		t.Fatal("ключа нет в реестре")
	}
	_, body = p.get(t, "/license/"+key)
	if !strings.Contains(body, "ТРЦ Достык, фасад") || !strings.Contains(body, "ТОО Достык Медиа") {
		t.Fatal("карточка не показывает экран и клиента")
	}
}

func clientIDFrom(t *testing.T, p *panel) string {
	t.Helper()
	_, body := p.get(t, "/mint")
	m := regexp.MustCompile(`<option value="(\d+)"`).FindStringSubmatch(body)
	if m == nil {
		t.Fatal("в форме выпуска нет клиентов")
	}
	return m[1]
}

func TestMintValidation(t *testing.T) {
	p := openPanel(t)
	p.post(t, "/clients", url.Values{"name": {"Клиент"}})
	id := clientIDFrom(t, p)

	for name, form := range map[string]url.Values{
		"без клиента": {"label": {"Экран"}},
		"без метки":   {"client": {id}},
		"битая дата":  {"client": {id}, "label": {"Экран"}, "until": {"31 января"}},
	} {
		_, loc := p.post(t, "/mint", form)
		if !strings.Contains(loc, "err=") {
			t.Errorf("%s: выпуск прошёл, хотя не должен (ответ %.80s)", name, loc)
		}
	}
}

// Отзыв обязан требовать подтверждения хвостом ключа: промах мышью здесь
// гасит обновления у клиента.
func TestRevokeNeedsTailConfirmation(t *testing.T) {
	p := openPanel(t)
	key := mintOne(t, p)

	_, loc := p.post(t, "/license/"+key+"/revoke", url.Values{"tail": {"XXXXX"}})
	if !strings.Contains(loc, "err=") {
		t.Fatal("отзыв прошёл с неверным хвостом")
	}
	lic, _ := p.store.GetLicense(key)
	if lic.Status != model.StatusActive {
		t.Fatalf("статус изменился при неудачном подтверждении: %s", lic.Status)
	}

	tail := key[len(key)-5:]
	_, loc = p.post(t, "/license/"+key+"/revoke", url.Values{
		"tail": {strings.ToLower(tail)}, "reason": {"неуплата"},
	})
	if !strings.Contains(loc, "ok=") {
		t.Fatalf("отзыв не прошёл с верным хвостом: %s", loc)
	}
	lic, _ = p.store.GetLicense(key)
	if lic.Status != model.StatusRevoked {
		t.Fatalf("статус %s, ждали revoked", lic.Status)
	}

	// Отзыв обратим, но след остаётся.
	events, _ := p.store.Events(key, 50)
	var found bool
	for _, e := range events {
		if e.Kind == model.EventRevoked && e.Detail == "неуплата" {
			found = true
		}
	}
	if !found {
		t.Fatal("отзыв не записан в журнал с причиной")
	}
}

func TestSuspendResume(t *testing.T) {
	p := openPanel(t)
	key := mintOne(t, p)

	p.post(t, "/license/"+key+"/suspend", url.Values{"reason": {"проверка"}})
	if lic, _ := p.store.GetLicense(key); lic.Status != model.StatusSuspended {
		t.Fatalf("статус %s", lic.Status)
	}
	p.post(t, "/license/"+key+"/resume", url.Values{})
	if lic, _ := p.store.GetLicense(key); lic.Status != model.StatusActive {
		t.Fatalf("статус %s", lic.Status)
	}
}

func TestEnforcementSwitch(t *testing.T) {
	p := openPanel(t)
	key := mintOne(t, p)

	p.post(t, "/license/"+key+"/enforcement", url.Values{"mode": {"blackout"}})
	if lic, _ := p.store.GetLicense(key); lic.Enforcement != model.EnforceBlackout {
		t.Fatalf("режим %s", lic.Enforcement)
	}
	// Неизвестный режим не должен проходить.
	_, loc := p.post(t, "/license/"+key+"/enforcement", url.Values{"mode": {"delete-everything"}})
	if !strings.Contains(loc, "err=") {
		t.Fatal("принят неизвестный режим")
	}
}

func TestExpiryChangeIsInclusive(t *testing.T) {
	p := openPanel(t)
	key := mintOne(t, p)

	p.post(t, "/license/"+key+"/expiry", url.Values{"until": {"2027-06-30"}})
	_, body := p.get(t, "/license/"+key)
	if !strings.Contains(body, "2027-06-30") {
		t.Fatal("срок показан не тем днём, что введён")
	}
	// Граница в базе — следующий день: 30 июня ещё рабочее.
	lic, _ := p.store.GetLicense(key)
	exp, err := time.Parse(time.RFC3339, lic.ExpiresAt)
	if err != nil {
		t.Fatal(err)
	}
	if exp.Format("2006-01-02") != "2027-07-01" {
		t.Fatalf("граница в базе %s, ждали 2027-07-01", exp.Format("2006-01-02"))
	}

	// Пустая дата снова делает лицензию бессрочной.
	p.post(t, "/license/"+key+"/expiry", url.Values{"until": {""}})
	if lic, _ := p.store.GetLicense(key); lic.ExpiresAt != "" {
		t.Fatalf("expires_at = %q, ждали пусто", lic.ExpiresAt)
	}
}

// Перепривязка — для честной замены железа с новым player_id (§2.1).
func TestRebind(t *testing.T) {
	p := openPanel(t)
	key := mintOne(t, p)

	p.post(t, "/license/"+key+"/rebind", url.Values{"player": {"screen-старый"}})
	if lic, _ := p.store.GetLicense(key); lic.BoundPlayer != "screen-старый" {
		t.Fatalf("привязка %q", lic.BoundPlayer)
	}
	_, loc := p.post(t, "/license/"+key+"/rebind", url.Values{"player": {"screen-новый"}})
	if !strings.Contains(loc, "ok=") {
		t.Fatalf("перепривязка не прошла: %s", loc)
	}
	if lic, _ := p.store.GetLicense(key); lic.BoundPlayer != "screen-новый" {
		t.Fatalf("привязка %q", lic.BoundPlayer)
	}

	events, _ := p.store.Events(key, 50)
	var rebound bool
	for _, e := range events {
		if e.Kind == model.EventRebound && strings.Contains(e.Detail, "screen-новый") {
			rebound = true
		}
	}
	if !rebound {
		t.Fatal("перепривязка не записана в журнал")
	}

	// Пустой player_id — отказ: молча развязать лицензию нельзя.
	_, loc = p.post(t, "/license/"+key+"/rebind", url.Values{"player": {"  "}})
	if !strings.Contains(loc, "err=") {
		t.Fatal("принят пустой player_id")
	}
}

// Ручное разрешение конфликта (§6.3): забытый включённым старый ящик.
func TestResolveConflictFromPanel(t *testing.T) {
	p := openPanel(t)
	key := mintOne(t, p)
	now := time.Now()

	// Довести лицензию до конфликта через машинный путь.
	beat := func(inst string, at time.Time) {
		if err := touchAndEvaluate(p, key, inst, at); err != nil {
			t.Fatal(err)
		}
	}
	beat("inst-A", now)
	beat("inst-B", now.Add(time.Minute))
	beat("inst-A", now.Add(6*time.Minute))

	lic, _ := p.store.GetLicense(key)
	if lic.State != model.StateConflict {
		t.Fatalf("состояние %q, ждали conflict", lic.State)
	}

	_, body := p.get(t, "/conflicts")
	if !strings.Contains(body, key) || !strings.Contains(body, "inst-A") {
		t.Fatal("конфликт не показан на странице конфликтов")
	}

	_, loc := p.post(t, "/license/"+key+"/resolve", url.Values{"instance": {"inst-A"}})
	if !strings.Contains(loc, "ok=") {
		t.Fatalf("разрешение не прошло: %s", loc)
	}

	lic, _ = p.store.GetLicense(key)
	if lic.State != model.StateOK {
		t.Fatalf("состояние %q после разрешения", lic.State)
	}
	inst, _ := p.store.AllInstances(key)
	if len(inst) != 1 || inst[0].InstanceID != "inst-A" {
		t.Fatalf("остались инстансы %+v, ждали только inst-A", inst)
	}

	// Признать несуществующий инстанс нельзя.
	_, loc = p.post(t, "/license/"+key+"/resolve", url.Values{"instance": {"нет-такого"}})
	if !strings.Contains(loc, "err=") {
		t.Fatal("признан несуществующий инстанс")
	}
}

func TestEventsPage(t *testing.T) {
	p := openPanel(t)
	key := mintOne(t, p)

	_, body := p.get(t, "/events")
	if !strings.Contains(body, "issued") {
		t.Fatal("в журнале нет события выпуска")
	}
	_, body = p.get(t, "/events?key="+key)
	if !strings.Contains(body, key) {
		t.Fatal("фильтр по ключу не работает")
	}
}

func TestUnknownLicenseIs404(t *testing.T) {
	p := openPanel(t)
	for _, path := range []string{
		"/license/LC-00000-00000-00000",
		"/license/мусор",
	} {
		code, _ := p.get(t, path)
		if code != http.StatusNotFound {
			t.Errorf("%s: код %d, ждали 404", path, code)
		}
	}
}

// --- вспомогательное ---

// mintOne выпускает один ключ и возвращает его.
func mintOne(t *testing.T, p *panel) string {
	t.Helper()
	p.post(t, "/clients", url.Values{"name": {"Клиент " + t.Name()}})
	id := clientIDFrom(t, p)
	_, body := p.post(t, "/mint", url.Values{
		"client": {id}, "label": {"Экран"}, "enforcement": {"freeze"},
	})
	key := keyRe.FindString(body)
	if key == "" {
		t.Fatalf("ключ не выпущен: %.200s", body)
	}
	return key
}

// touchAndEvaluate прогоняет хартбит через детектор напрямую.
//
// Не через HTTP: обработчик берёт time.Now(), а конфликт по определению
// разнесён во времени (§6.2) — нужен управляемый момент.
func touchAndEvaluate(p *panel, key, instance string, at time.Time) error {
	_, err := conflict.Evaluate(p.store, conflict.Config{}, conflict.Request{
		LicenseKey: key, PlayerID: "screen-под-тестом", InstanceID: instance,
		AgentVersion: "0.9.3", IP: "203.0.113.7",
	}, at)
	return err
}
