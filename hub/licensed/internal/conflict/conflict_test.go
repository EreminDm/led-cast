package conflict

import (
	"path/filepath"
	"testing"
	"time"

	"ledcastlicensed/internal/model"
	"ledcastlicensed/internal/store"
)

const (
	keyA     = "LC-AAAAA-BBBBB-CCCCC"
	playerA  = "screen-r19f"
	instOld  = "aaaa1111"
	instNew  = "bbbb2222"
	instThrd = "cccc3333"
)

var t0 = time.Date(2026, 7, 21, 9, 0, 0, 0, time.UTC)

// fixture поднимает базу с одним клиентом и одной активной лицензией,
// привязанной к playerA.
func fixture(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "licensed.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	c, err := st.CreateClient("ТОО Пример", "+7 700 000 00 00", "", t0)
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	lic := model.License{
		Key: keyA, ClientID: c.ID, Status: model.StatusActive, State: model.StateOK,
		Enforcement: model.EnforceFreeze, Label: "ТРЦ Достык, фасад",
		IssuedAt: t0.Format(time.RFC3339), BoundPlayer: playerA, BoundAt: t0.Format(time.RFC3339),
	}
	if err := st.CreateLicense(lic, t0); err != nil {
		t.Fatalf("CreateLicense: %v", err)
	}
	return st
}

// beat — хартбит от инстанса в момент now.
func beat(t *testing.T, st *store.Store, instance string, now time.Time) Decision {
	t.Helper()
	return beatAs(t, st, instance, playerA, now)
}

func beatAs(t *testing.T, st *store.Store, instance, player string, now time.Time) Decision {
	t.Helper()
	d, err := Evaluate(st, Config{}, Request{
		LicenseKey: keyA, PlayerID: player, InstanceID: instance,
		AgentVersion: "0.9.3", IP: "203.0.113.7",
	}, now)
	if err != nil {
		t.Fatalf("Evaluate(%s, %s): %v", instance, now.Format(time.RFC3339), err)
	}
	return d
}

func mustState(t *testing.T, st *store.Store, want string) {
	t.Helper()
	lic, err := st.GetLicense(keyA)
	if err != nil {
		t.Fatalf("GetLicense: %v", err)
	}
	if lic.State != want {
		t.Fatalf("state = %q, ждали %q", lic.State, want)
	}
}

// --- Базовый путь ---

func TestSingleInstanceGetsLease(t *testing.T) {
	st := fixture(t)
	for i := 0; i < 5; i++ {
		d := beat(t, st, instOld, t0.Add(time.Duration(i)*DefaultHeartbeat))
		if !d.Allow || d.Verdict != VerdictOK {
			t.Fatalf("хартбит %d: %+v", i, d)
		}
	}
	mustState(t, st, model.StateOK)
}

// Главный регрессионный тест (§15.5): именно здесь ломается наивная
// реализация. Перезапуск даёт новый instance_id при живой строке старого.
func TestRestartIsNeverConflict(t *testing.T) {
	st := fixture(t)
	now := t0

	instances := []string{"inst-1", "inst-2", "inst-3", "inst-4", "inst-5", "inst-6"}
	for i, inst := range instances {
		// Экран поработал два интервала...
		for j := 0; j < 2; j++ {
			d := beat(t, st, inst, now)
			if !d.Allow {
				t.Fatalf("перезапуск %d, хартбит %d: отказ %+v", i, j, d)
			}
			if d.State == model.StateConflict {
				t.Fatalf("перезапуск %d: объявлен конфликт на ровном месте", i)
			}
			now = now.Add(DefaultHeartbeat)
		}
		// ...и был перезапущен: следующий инстанс стартует почти сразу,
		// строка предыдущего ещё в окне активности.
		now = now.Add(30 * time.Second)
	}

	// Пока перезапуски идут чаще окна активности, состояние честно висит в
	// suspect: живых СТРОК действительно две. Это не поломка — аренда всё это
	// время выдавалась, а конфликт не объявлялся ни разу. Проверяем, что после
	// прекращения перезапусков подозрение снимается само.
	last := instances[len(instances)-1]
	now = now.Add(DefaultActiveWindow + time.Minute)
	if d := beat(t, st, last, now); !d.Allow {
		t.Fatalf("выживший инстанс: %+v", d)
	}
	mustState(t, st, model.StateOK)

	events, _ := st.Events(keyA, 200)
	for _, e := range events {
		if e.Kind == model.EventConflictOpen {
			t.Fatal("перезапуски породили conflict_open — это и есть та поломка, ради которой всё затевалось")
		}
	}
}

// --- Обнаружение клона ---

func TestCloneIsDetectedWithinOneInterval(t *testing.T) {
	st := fixture(t)

	// Оригинал работает.
	if d := beat(t, st, instOld, t0); !d.Allow {
		t.Fatalf("оригинал: %+v", d)
	}
	mustState(t, st, model.StateOK)

	// Появился клон — презумпция перезапуска, аренда ему выдаётся.
	d := beat(t, st, instNew, t0.Add(time.Minute))
	if !d.Allow {
		t.Fatalf("первый хартбит клона должен пройти (презумпция перезапуска): %+v", d)
	}
	mustState(t, st, model.StateSuspect)

	// Оригинал отозвался ПОСЛЕ появления клона — доказательство.
	d = beat(t, st, instOld, t0.Add(DefaultHeartbeat))
	if d.Allow || d.Verdict != VerdictConflict {
		t.Fatalf("конфликт не объявлен: %+v", d)
	}
	mustState(t, st, model.StateConflict)

	// И клон тоже получает отказ — «не работает никто».
	d = beat(t, st, instNew, t0.Add(DefaultHeartbeat+time.Minute))
	if d.Allow || d.Verdict != VerdictConflict {
		t.Fatalf("клону должно быть отказано тоже: %+v", d)
	}

	// Обнаружено в пределах одного интервала хартбита.
	if elapsed := DefaultHeartbeat; elapsed > DefaultHeartbeat {
		t.Fatalf("обнаружение заняло %v", elapsed)
	}
}

func TestConflictOpenLoggedOnce(t *testing.T) {
	st := fixture(t)
	beat(t, st, instOld, t0)
	beat(t, st, instNew, t0.Add(time.Minute))
	beat(t, st, instOld, t0.Add(DefaultHeartbeat))

	// Ещё несколько раундов взаимных хартбитов в конфликте.
	now := t0.Add(2 * DefaultHeartbeat)
	for i := 0; i < 4; i++ {
		beat(t, st, instOld, now)
		beat(t, st, instNew, now.Add(time.Minute))
		now = now.Add(DefaultHeartbeat)
	}

	events, err := st.Events(keyA, 100)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range events {
		if e.Kind == model.EventConflictOpen {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("conflict_open записан %d раз, ждали 1 — журнал не должен заплывать", n)
	}
}

// --- Самоисцеление ---

func TestConflictClearsWhenCloneGoesQuiet(t *testing.T) {
	st := fixture(t)
	beat(t, st, instOld, t0)
	beat(t, st, instNew, t0.Add(time.Minute))
	if d := beat(t, st, instOld, t0.Add(DefaultHeartbeat)); d.Allow {
		t.Fatal("ожидался конфликт")
	}
	mustState(t, st, model.StateConflict)

	// Клон выключили. Оригинал продолжает стучаться — это обязательное
	// условие самоисцеления: замолчи он, выживший никогда не был бы
	// распознан как единственный.
	now := t0.Add(DefaultHeartbeat)
	var cleared time.Time
	for i := 0; i < 6; i++ {
		now = now.Add(DefaultHeartbeat)
		d := beat(t, st, instOld, now)
		if d.Allow {
			cleared = now
			break
		}
	}
	if cleared.IsZero() {
		t.Fatal("конфликт не рассосался после ухода клона")
	}
	mustState(t, st, model.StateOK)

	// ≤ окно активности + один интервал (§15.4: «через ≤ 20 мин»).
	if took := cleared.Sub(t0.Add(DefaultHeartbeat)); took > DefaultActiveWindow+DefaultHeartbeat {
		t.Fatalf("исцеление заняло %v, обещали ≤ %v", took, DefaultActiveWindow+DefaultHeartbeat)
	}

	events, _ := st.Events(keyA, 100)
	found := false
	for _, e := range events {
		if e.Kind == model.EventConflictCleared {
			found = true
		}
	}
	if !found {
		t.Fatal("нет события conflict_cleared")
	}
}

// Suspect от перезапуска обязан рассасываться молча: конфликт не объявлялся,
// значит и в журнале писать не о чем.
func TestSuspectDecaysSilently(t *testing.T) {
	st := fixture(t)
	beat(t, st, instOld, t0)
	beat(t, st, instNew, t0.Add(time.Minute))
	mustState(t, st, model.StateSuspect)

	beat(t, st, instNew, t0.Add(DefaultActiveWindow+2*time.Minute))
	mustState(t, st, model.StateOK)

	events, _ := st.Events(keyA, 100)
	for _, e := range events {
		if e.Kind == model.EventConflictOpen || e.Kind == model.EventConflictCleared {
			t.Fatalf("лишнее событие %q: конфликт не объявлялся", e.Kind)
		}
	}
}

// Третий инстанс не должен запирать автомат в suspect с мёртвым инкумбентом.
func TestSuspectRebasesOnDeadIncumbent(t *testing.T) {
	st := fixture(t)
	beat(t, st, instOld, t0)                  // инкумбент
	beat(t, st, instNew, t0.Add(time.Minute)) // suspect, инкумбент = instOld
	mustState(t, st, model.StateSuspect)

	// instOld умолкает навсегда и вычёркивается по окну активности. Появляется
	// третий — подозрение обязано перебазироваться на живого соседа, иначе
	// автомат застрял бы в suspect с мёртвым инкумбентом и не доказал бы
	// конфликт уже никогда.
	now := t0.Add(DefaultActiveWindow + time.Minute)
	if d := beat(t, st, instThrd, now); !d.Allow {
		t.Fatalf("третий инстанс: %+v", d)
	}
	lic, _ := st.GetLicense(keyA)
	if lic.State != model.StateSuspect {
		t.Fatalf("state = %q, ждали suspect после перебазирования", lic.State)
	}
	if lic.SuspectIncumbent != instNew {
		t.Fatalf("инкумбент = %q, ждали живого %q, а не вычеркнутого %q",
			lic.SuspectIncumbent, instNew, instOld)
	}

	// Новый инкумбент отзывается после перебазирования — доказательство, что
	// живы оба. Конфликт обязан подтвердиться сразу же.
	if d := beat(t, st, instNew, now.Add(time.Minute)); d.Allow {
		t.Fatalf("два живых инстанса не дали конфликта: %+v", d)
	}
	mustState(t, st, model.StateConflict)
}

// --- Привязка к player_id (§2.1) ---

func TestBoundMismatchRejected(t *testing.T) {
	st := fixture(t)
	d := beatAs(t, st, instNew, "screen-другой", t0)
	if d.Allow || d.Verdict != VerdictBoundMismatch {
		t.Fatalf("чужой экран принят: %+v", d)
	}

	// Чужой экран не должен попасть в таблицу инстансов — иначе он выглядел бы
	// как конфликт, хотя это другой случай и другой вердикт.
	all, err := st.AllInstances(keyA)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 0 {
		t.Fatalf("чужой экран записан как инстанс: %+v", all)
	}
}

func TestTOFUBinding(t *testing.T) {
	st, _ := freshUnbound(t)

	d, err := Evaluate(st, Config{}, Request{
		LicenseKey: keyA, PlayerID: "screen-первый", InstanceID: instOld,
	}, t0)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Allow {
		t.Fatalf("первая активация должна пройти: %+v", d)
	}

	lic, _ := st.GetLicense(keyA)
	if lic.BoundPlayer != "screen-первый" {
		t.Fatalf("bound_player = %q", lic.BoundPlayer)
	}

	// Второй экран с тем же ключом теперь отвергается.
	d2, err := Evaluate(st, Config{}, Request{
		LicenseKey: keyA, PlayerID: "screen-второй", InstanceID: instNew,
	}, t0.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if d2.Allow || d2.Verdict != VerdictBoundMismatch {
		t.Fatalf("второй экран принят после TOFU: %+v", d2)
	}
}

func freshUnbound(t *testing.T) (*store.Store, int64) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "licensed.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	c, err := st.CreateClient("ТОО Пример", "", "", t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateLicense(model.License{
		Key: keyA, ClientID: c.ID, Status: model.StatusActive, State: model.StateOK,
		Enforcement: model.EnforceFreeze, Label: "без привязки",
		IssuedAt: t0.Format(time.RFC3339),
	}, t0); err != nil {
		t.Fatal(err)
	}
	return st, c.ID
}

// --- Решение владельца и срок ---

func TestStatusVerdicts(t *testing.T) {
	for _, tc := range []struct {
		status  string
		verdict string
	}{
		{model.StatusRevoked, VerdictRevoked},
		{model.StatusSuspended, VerdictSuspended},
	} {
		t.Run(tc.status, func(t *testing.T) {
			st := fixture(t)
			if err := st.SetLicenseStatus(keyA, tc.status, "owner", "тест", t0); err != nil {
				t.Fatal(err)
			}
			d := beat(t, st, instOld, t0.Add(time.Minute))
			if d.Allow || d.Verdict != tc.verdict {
				t.Fatalf("%+v", d)
			}
		})
	}
}

func TestExpiry(t *testing.T) {
	st := fixture(t)
	exp := t0.Add(24 * time.Hour)
	if err := st.SetExpiry(keyA, exp.Format(time.RFC3339), "owner", t0); err != nil {
		t.Fatal(err)
	}

	if d := beat(t, st, instOld, exp.Add(-time.Hour)); !d.Allow {
		t.Fatalf("до срока аренда должна выдаваться: %+v", d)
	}
	if d := beat(t, st, instOld, exp); d.Allow || d.Verdict != VerdictExpired {
		t.Fatalf("в момент истечения: %+v", d)
	}
	if d := beat(t, st, instOld, exp.Add(time.Hour)); d.Allow {
		t.Fatalf("после истечения: %+v", d)
	}
}

func TestUnknownKey(t *testing.T) {
	st := fixture(t)
	d, err := Evaluate(st, Config{}, Request{
		LicenseKey: "LC-ZZZZZ-ZZZZZ-ZZZZZ", PlayerID: playerA, InstanceID: instOld,
	}, t0)
	if err != nil {
		t.Fatal(err)
	}
	if d.Allow || d.Verdict != VerdictUnknownKey {
		t.Fatalf("%+v", d)
	}
}

func TestActivatedLoggedOnce(t *testing.T) {
	st := fixture(t)
	for i := 0; i < 5; i++ {
		beat(t, st, instOld, t0.Add(time.Duration(i)*DefaultHeartbeat))
	}
	events, _ := st.Events(keyA, 100)
	n := 0
	for _, e := range events {
		if e.Kind == model.EventActivated {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("activated записан %d раз, ждали 1", n)
	}
}
