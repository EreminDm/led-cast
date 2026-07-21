// Package conflict — детектор одновременной работы двух экранов по одной
// лицензии (spec_17 §6).
//
// # Почему не «два инстанса = конфликт»
//
// Наивное правило ломается на обычном перезапуске: плеер перезагрузился,
// получил новый instance_id, а строка старого ещё в окне активности. Легальный
// экран получал бы ложный конфликт после каждой перезагрузки — это неприемлемо
// дороже, чем пропустить клона на лишние пять минут.
//
// # Правило с подтверждением
//
// Конфликт объявляется только при доказательстве, что оба инстанса живы
// одновременно: когда прежний отозвался ПОСЛЕ появления нового.
//
//	ok       — жив один инстанс
//	suspect  — появился второй; презумпция перезапуска, аренда выдаётся
//	conflict — прежний отозвался после появления нового; аренды нет НИКОМУ
//
// Перезагруженный плеер молчит навсегда, поэтому suspect тихо рассасывается.
// Настоящий клон продолжает стучаться и подтверждает конфликт за один интервал.
//
// # Самоисцеление
//
// Когда живым остаётся ровно один инстанс, состояние возвращается в ok само.
// Поэтому плеер обязан продолжать хартбиты и получив отказ: если он замолчит,
// выживший никогда не будет распознан как единственный.
package conflict

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"ledcastlicensed/internal/model"
	"ledcastlicensed/internal/store"
)

// Значения по умолчанию (§6.2).
const (
	DefaultActiveWindow = 15 * time.Minute   // 3 пропущенных хартбита = инстанс мёртв
	DefaultHeartbeat    = 5 * time.Minute    // как часто стучится плеер
	DefaultLeaseTTL     = 7 * 24 * time.Hour // офлайн-запас (решение владельца)
	DefaultRenewAfter   = 6 * time.Hour      // обновлять заранее, не в последний момент

	// mismatchThrottle — неверно настроенный экран стучится каждые пять минут;
	// без ограничителя журнал за сутки стал бы 288 одинаковыми строками.
	mismatchThrottle = time.Hour
)

// Вердикты. Всё, кроме VerdictOK, означает отказ в аренде.
const (
	VerdictOK            = "ok"
	VerdictConflict      = "conflict"
	VerdictRevoked       = "revoked"
	VerdictSuspended     = "suspended"
	VerdictExpired       = "expired"
	VerdictUnknownKey    = "unknown_key"
	VerdictBoundMismatch = "bound_mismatch"
)

// Config — параметры детектора.
type Config struct {
	ActiveWindow time.Duration
	LeaseTTL     time.Duration
	RenewAfter   time.Duration
}

// WithDefaults заполняет незаданные поля значениями по умолчанию.
func (c Config) WithDefaults() Config {
	if c.ActiveWindow <= 0 {
		c.ActiveWindow = DefaultActiveWindow
	}
	if c.LeaseTTL <= 0 {
		c.LeaseTTL = DefaultLeaseTTL
	}
	if c.RenewAfter <= 0 {
		c.RenewAfter = DefaultRenewAfter
	}
	return c
}

// Request — один хартбит.
type Request struct {
	LicenseKey   string // уже нормализованный (licensekey.Normalize)
	PlayerID     string
	InstanceID   string
	HubID        string
	AgentVersion string
	IP           string
}

// Decision — что решил детектор.
type Decision struct {
	Verdict     string
	Allow       bool
	Message     string // человекочитаемо: доедет до админки хаба и, в blackout, на экран
	Enforcement string
	State       string // состояние лицензии ПОСЛЕ оценки
}

func deny(verdict, msg, enforcement, state string) Decision {
	return Decision{Verdict: verdict, Allow: false, Message: msg, Enforcement: enforcement, State: state}
}

// Evaluate оценивает хартбит и обновляет наблюдаемое состояние лицензии.
//
// now передаётся аргументом, а не берётся из time.Now(): автомат обязан быть
// воспроизводимым в тестах, иначе проверить переходы, разнесённые на часы и
// сутки, невозможно.
func Evaluate(st *store.Store, cfg Config, req Request, now time.Time) (Decision, error) {
	cfg = cfg.WithDefaults()

	lic, err := st.GetLicense(req.LicenseKey)
	if errors.Is(err, store.ErrNotFound) {
		// Ключ неизвестен: записываем факт, но экономно — иначе перебор ключей
		// раздует журнал.
		_ = st.AddEventThrottled(model.Event{
			At: now.UTC().Format(time.RFC3339), Kind: VerdictUnknownKey,
			Detail: fmt.Sprintf("ключ %s от экрана %s", req.LicenseKey, req.PlayerID),
		}, now, mismatchThrottle)
		return deny(VerdictUnknownKey, "Лицензионный ключ не зарегистрирован.", "", ""), nil
	}
	if err != nil {
		return Decision{}, err
	}

	// --- Привязка к player_id (§2.1) ---
	//
	// Проверяется ДО учёта инстанса: чужой экран не должен попасть в таблицу
	// инстансов, иначе два разных экрана с одним ключом выглядели бы как
	// конфликт, хотя это другой случай и другой вердикт.
	switch {
	case lic.BoundPlayer == "":
		// TOFU: ключ выпущен без указания экрана и замыкается на первый
		// предъявивший (§2.1).
		if err := st.BindLicense(req.LicenseKey, req.PlayerID, now, model.EventBound,
			"system", "первая активация: "+req.PlayerID); err != nil {
			return Decision{}, err
		}
		lic.BoundPlayer = req.PlayerID

	case lic.BoundPlayer != req.PlayerID:
		_ = st.AddEventThrottled(model.Event{
			At: now.UTC().Format(time.RFC3339), LicenseKey: req.LicenseKey,
			Kind: model.EventBoundMismatch, InstanceID: req.InstanceID,
			Detail: fmt.Sprintf("предъявлен экраном %s, привязан к %s", req.PlayerID, lic.BoundPlayer),
		}, now, mismatchThrottle)
		return deny(VerdictBoundMismatch,
			"Лицензия принадлежит другому экрану.", lic.Enforcement, lic.State), nil
	}

	// --- Учёт инстанса ---
	if _, err := st.PruneInstances(req.LicenseKey, now.Add(-cfg.ActiveWindow)); err != nil {
		return Decision{}, err
	}
	if err := st.TouchInstance(model.Instance{
		LicenseKey: req.LicenseKey, InstanceID: req.InstanceID, PlayerID: req.PlayerID,
		HubID: req.HubID, AgentVersion: req.AgentVersion, LastIP: req.IP,
	}, now); err != nil {
		return Decision{}, err
	}

	// --- Решение владельца и срок ---
	//
	// Проверяются после учёта инстанса (наблюдение ведём всегда), но до
	// автомата: у отозванной лицензии состояние конфликта смысла не имеет и
	// плодило бы события на ровном месте.
	switch lic.Status {
	case model.StatusRevoked:
		return deny(VerdictRevoked, "Лицензия отозвана.", lic.Enforcement, lic.State), nil
	case model.StatusSuspended:
		return deny(VerdictSuspended, "Лицензия приостановлена.", lic.Enforcement, lic.State), nil
	}
	if lic.ExpiresAt != "" {
		exp, err := time.Parse(time.RFC3339, lic.ExpiresAt)
		if err != nil {
			return Decision{}, fmt.Errorf("лицензия %s: неразбираемый expires_at %q: %w",
				lic.Key, lic.ExpiresAt, err)
		}
		if !now.Before(exp) {
			return deny(VerdictExpired,
				"Срок действия лицензии истёк "+exp.Format("2006-01-02")+".",
				lic.Enforcement, lic.State), nil
		}
	}

	// --- Автомат (§6.2) ---
	state, decisionVerdict, err := advance(st, cfg, lic, req, now)
	if err != nil {
		return Decision{}, err
	}
	if decisionVerdict == VerdictConflict {
		return deny(VerdictConflict,
			"Обнаружен второй экран с этой лицензией. Работа приостановлена у обоих "+
				"до тех пор, пока в сети не останется один.", lic.Enforcement, state), nil
	}

	// Первая выданная аренда — заметное событие, пишем его ровно один раз.
	has, err := st.HasEvent(req.LicenseKey, model.EventActivated)
	if err != nil {
		return Decision{}, err
	}
	if !has {
		if err := st.AddEvent(model.Event{
			At: now.UTC().Format(time.RFC3339), LicenseKey: req.LicenseKey,
			Kind: model.EventActivated, InstanceID: req.InstanceID,
			Detail: "экран " + req.PlayerID,
		}); err != nil {
			return Decision{}, err
		}
	}

	return Decision{Verdict: VerdictOK, Allow: true, Enforcement: lic.Enforcement, State: state}, nil
}

// advance выполняет переход автомата и возвращает новое состояние и вердикт.
func advance(st *store.Store, cfg Config, lic model.License, req Request, now time.Time) (string, string, error) {
	live, err := st.LiveInstances(req.LicenseKey, now.Add(-cfg.ActiveWindow))
	if err != nil {
		return "", "", err
	}
	others := make([]model.Instance, 0, len(live))
	for _, in := range live {
		if in.InstanceID != req.InstanceID {
			others = append(others, in)
		}
	}

	// Единственный живой инстанс — что бы ни было раньше, теперь всё чисто.
	if len(others) == 0 {
		switch lic.State {
		case model.StateConflict:
			if err := st.SetLicenseState(req.LicenseKey, model.StateOK, "", ""); err != nil {
				return "", "", err
			}
			if err := st.AddEvent(model.Event{
				At: now.UTC().Format(time.RFC3339), LicenseKey: req.LicenseKey,
				Kind: model.EventConflictCleared, InstanceID: req.InstanceID,
				Detail: "остался один инстанс, работа возобновлена",
			}); err != nil {
				return "", "", err
			}
		case model.StateSuspect:
			// Прежний инстанс вымер, не отозвавшись: это был перезапуск.
			// Событие не пишем — конфликт так и не объявлялся, писать не о чем.
			if err := st.SetLicenseState(req.LicenseKey, model.StateOK, "", ""); err != nil {
				return "", "", err
			}
		}
		return model.StateOK, VerdictOK, nil
	}

	switch lic.State {
	case model.StateConflict:
		return model.StateConflict, VerdictConflict, nil

	case model.StateSuspect:
		incumbentAlive := req.InstanceID == lic.SuspectIncumbent
		for _, in := range others {
			if in.InstanceID == lic.SuspectIncumbent {
				incumbentAlive = true
			}
		}
		if !incumbentAlive {
			// Инкумбент вымер, но кто-то ещё жив (третий инстанс). Подозрение
			// начинается заново с актуальным соседом — иначе застряли бы в
			// suspect с мёртвым инкумбентом и никогда не доказали конфликт.
			return model.StateSuspect, VerdictOK, st.SetLicenseState(
				req.LicenseKey, model.StateSuspect,
				now.UTC().Format(time.RFC3339), others[0].InstanceID)
		}

		since, err := time.Parse(time.RFC3339, lic.SuspectSince)
		if err != nil {
			return "", "", fmt.Errorf("лицензия %s: неразбираемый suspect_since %q: %w",
				lic.Key, lic.SuspectSince, err)
		}
		if req.InstanceID == lic.SuspectIncumbent && now.After(since) {
			// Прежний инстанс отозвался ПОСЛЕ появления нового — оба живы.
			// Это и есть доказательство.
			if err := st.SetLicenseState(req.LicenseKey, model.StateConflict,
				lic.SuspectSince, lic.SuspectIncumbent); err != nil {
				return "", "", err
			}
			ids := []string{req.InstanceID}
			for _, in := range others {
				ids = append(ids, in.InstanceID)
			}
			if err := st.AddEvent(model.Event{
				At: now.UTC().Format(time.RFC3339), LicenseKey: req.LicenseKey,
				Kind: model.EventConflictOpen, InstanceID: req.InstanceID,
				Detail: "одновременно активны: " + strings.Join(ids, ", "),
			}); err != nil {
				return "", "", err
			}
			return model.StateConflict, VerdictConflict, nil
		}
		// Новичок стучится снова, прежний пока молчит — подозрение держим,
		// аренду выдаём.
		return model.StateSuspect, VerdictOK, nil

	default: // StateOK
		// Второй инстанс появился впервые. Презумпция перезапуска: аренда
		// выдаётся, конфликт не объявляется — доказательства ещё нет.
		return model.StateSuspect, VerdictOK, st.SetLicenseState(
			req.LicenseKey, model.StateSuspect,
			now.UTC().Format(time.RFC3339), others[0].InstanceID)
	}
}
