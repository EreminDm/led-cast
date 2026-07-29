package api

// Управление доступом клиентов в хаб (spec_18 §9.1, §9.3, §9.6).
//
// Всё, что здесь есть, требует ПОВТОРНОГО подтверждения паролем владельца и
// кодом аутентификатора — сверх активной сессии (§9.2). Это операции, раздающие
// или отбирающие доступ к коммерческому контуру клиента; цена промаха выше, чем
// неудобство.

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"ledcastlicensed/internal/auth"
	"ledcastlicensed/internal/model"
	"ledcastlicensed/internal/store"
)

// tempAlphabet — Crockford без I, L, O, U: временный пароль диктуют по телефону
// и переписывают с бумажки.
const tempAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

func newTempPassword() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	var sb strings.Builder
	for i, b := range buf {
		if i > 0 && i%4 == 0 {
			sb.WriteByte('-')
		}
		sb.WriteByte(tempAlphabet[int(b)%32])
	}
	return sb.String(), nil
}

// confirm проверяет подтверждение владельца из формы (§9.2).
// Второе значение false означает, что редирект с ошибкой уже отправлен.
func (s *server) confirm(w http.ResponseWriter, r *http.Request, back string) bool {
	err := s.Auth.ConfirmOwner(r.PostFormValue("password"), r.PostFormValue("totp"), time.Now())
	switch {
	case err == nil:
		return true
	case errors.Is(err, auth.ErrTOTPReused):
		// Отдельное сообщение обязательно: иначе повтор кода в том же окне
		// выглядит как поломка, а не как защита от переигрывания (§9.2).
		s.back(w, r, back, "", "Код уже использован — дождитесь следующего в приложении")
	default:
		s.back(w, r, back, "", "Пароль или код неверны")
	}
	return false
}

// back — редирект с сообщением. Сообщения едут в query, потому что формы здесь
// обычные POST-редиректы без JS.
func (s *server) back(w http.ResponseWriter, r *http.Request, path, ok, errMsg string) {
	q := url.Values{}
	if ok != "" {
		q.Set("ok", ok)
	}
	if errMsg != "" {
		q.Set("err", errMsg)
	}
	target := path
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// clientPath — адрес карточки клиента.
func clientPath(id int64) string { return "/client/" + strconv.FormatInt(id, 10) }

// showClient — карточка клиента с блоком «Доступ в хаб» (§9.1).
func (s *server) showClient(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	c, err := s.Store.GetClient(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	uid, _ := s.Store.TenantUID(id)
	accounts, err := s.Store.ListHubAccounts(id)
	if err != nil {
		s.fail(w, r, "client", "Клиент", "clients", "Не удалось прочитать учётки.", err)
		return
	}
	local, err := s.Store.ListLocalAccounts(id)
	if err != nil {
		s.fail(w, r, "client", "Клиент", "clients", "Не удалось прочитать роспись хаба.", err)
		return
	}
	quota, _ := s.Store.ActiveLicenseCount(id)
	sum, _ := s.Store.TenantStates()
	deleting := false
	for _, t := range sum {
		if t.ClientID == id && t.Status == "deleted" {
			deleting = true
		}
	}

	p := s.page(r, "Клиент · "+c.Name, "clients")
	p.Notice = r.URL.Query().Get("ok")
	p.Error = r.URL.Query().Get("err")
	p.Data = map[string]any{
		"Client":    c,
		"UID":       uid,
		"Accounts":  accounts,
		"Local":     local,
		"Quota":     quota,
		"Deleting":  deleting,
		"NewSecret": r.URL.Query().Get("secret"),
		"NewLogin":  r.URL.Query().Get("login"),
		"ViewToken": r.URL.Query().Get("view"),
	}
	s.Web.Render(w, http.StatusOK, "client", p)
}

// addHubAccount — POST /client/{id}/accounts: завести учётку клиенту.
func (s *server) addHubAccount(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	back := clientPath(id)
	if !s.confirm(w, r, back) {
		return
	}
	login := strings.ToLower(strings.TrimSpace(r.PostFormValue("login")))
	role := r.PostFormValue("role")
	if login == "" || !model.ValidRole(role) {
		s.back(w, r, back, "", "Укажите логин и роль")
		return
	}

	pw, err := newTempPassword()
	if err != nil {
		s.back(w, r, back, "", "Не удалось сгенерировать пароль")
		return
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		s.back(w, r, back, "", "Не удалось захэшировать пароль")
		return
	}
	uid, err := store.NewAccountID()
	if err != nil {
		s.back(w, r, back, "", "Не удалось сгенерировать идентификатор")
		return
	}
	now := time.Now()
	_, err = s.Store.CreateHubAccount(model.HubAccount{
		ID: uid, ClientID: id, Login: login, Role: role,
		Status: model.AccountActive, PwEpoch: 1, TempHash: hash,
		Note: strings.TrimSpace(r.PostFormValue("note")),
	}, now)
	if errors.Is(err, store.ErrLoginTaken) {
		s.back(w, r, back, "", "Логин уже занят — он уникален по всем клиентам")
		return
	}
	if err != nil {
		s.back(w, r, back, "", "Не удалось завести учётку")
		return
	}
	_ = s.Store.AddEvent(model.Event{At: now.UTC().Format(time.RFC3339),
		Kind: model.EventHubUserCreated, Actor: "owner",
		Detail: fmt.Sprintf("%s · %s", login, role)})

	// Пароль показывается ОДИН раз (§9.1) и нигде не сохраняется: в базе только
	// Argon2id-хэш. Едет в query, потому что следующий шаг — редирект.
	s.showSecret(w, r, back, login, pw)
}

// showSecret редиректит на карточку с одноразовым паролем.
func (s *server) showSecret(w http.ResponseWriter, r *http.Request, back, login, secret string) {
	q := url.Values{}
	q.Set("login", login)
	q.Set("secret", secret)
	http.Redirect(w, r, back+"?"+q.Encode(), http.StatusSeeOther)
}

// hubAccountAction — POST /client/{id}/accounts/{uid}/{action}.
func (s *server) hubAccountAction(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	back := clientPath(id)
	if !s.confirm(w, r, back) {
		return
	}
	uid := chi.URLParam(r, "uid")
	acc, err := s.Store.GetHubAccount(uid)
	if err != nil || acc.ClientID != id {
		s.back(w, r, back, "", "Учётка не найдена")
		return
	}
	now := time.Now()

	switch chi.URLParam(r, "action") {
	case "reset":
		pw, err := newTempPassword()
		if err != nil {
			s.back(w, r, back, "", "Не удалось сгенерировать пароль")
			return
		}
		hash, err := auth.HashPassword(pw)
		if err != nil {
			s.back(w, r, back, "", "Не удалось захэшировать пароль")
			return
		}
		if err := s.Store.ResetHubAccountPassword(uid, hash); err != nil {
			s.back(w, r, back, "", "Не удалось сбросить пароль")
			return
		}
		_ = s.Store.AddEvent(model.Event{At: now.UTC().Format(time.RFC3339),
			Kind: model.EventHubUserReset, Actor: "owner", Detail: acc.Login})
		s.showSecret(w, r, back, acc.Login, pw)
		return

	case "disable", "enable":
		status := model.AccountDisabled
		if chi.URLParam(r, "action") == "enable" {
			status = model.AccountActive
		}
		if err := s.Store.SetHubAccountStatus(uid, status); err != nil {
			s.back(w, r, back, "", "Не удалось сменить статус")
			return
		}
		_ = s.Store.AddEvent(model.Event{At: now.UTC().Format(time.RFC3339),
			Kind: model.EventHubUserDisabled, Actor: "owner",
			Detail: acc.Login + " → " + status})
		s.back(w, r, back, "Статус учётки изменён", "")
		return

	case "role":
		role := r.PostFormValue("role")
		if !model.ValidRole(role) {
			s.back(w, r, back, "", "Неизвестная роль")
			return
		}
		if err := s.Store.SetHubAccountRole(uid, role); err != nil {
			s.back(w, r, back, "", "Не удалось сменить роль")
			return
		}
		_ = s.Store.AddEvent(model.Event{At: now.UTC().Format(time.RFC3339),
			Kind: model.EventHubUserRoleChanged, Actor: "owner",
			Detail: acc.Login + " → " + role})
		s.back(w, r, back, "Роль изменена", "")
		return
	}
	s.back(w, r, back, "", "Неизвестное действие")
}

// deleteTenant — POST /client/{id}/delete: удалить контур клиента (§9.6).
//
// Три шага, и ни один не сокращается: сводка (её показывает шаблон), пароль с
// кодом (§9.2) и ввод названия клиента вручную. Последнее — по образцу отзыва
// лицензии, где требуется хвост ключа: промах мышью здесь стоит дороже, чем
// где-либо ещё в системе.
func (s *server) deleteTenant(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	back := clientPath(id)
	c, err := s.Store.GetClient(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if !s.confirm(w, r, back) {
		return
	}
	if strings.TrimSpace(r.PostFormValue("name")) != c.Name {
		s.back(w, r, back, "", "Название клиента введено неточно — удаление отменено")
		return
	}
	now := time.Now()
	if err := s.Store.RequestTenantDelete(id, now); err != nil {
		s.back(w, r, back, "", "Не удалось запланировать удаление")
		return
	}
	_ = s.Store.AddEvent(model.Event{At: now.UTC().Format(time.RFC3339),
		Kind: model.EventTenantDeleteAsked, Actor: "owner", Detail: c.Name})
	// Исполняет ХАБ — данные там. Владелец видит «запланировано», пока хаб не
	// подтвердит; догадываться ему не приходится.
	s.back(w, r, back,
		"Удаление запланировано — хаб выполнит его при ближайшей синхронизации", "")
}

// --- Режим наблюдения владельца (spec_18 §10) ---

// ownerViewTTL — окно на то, чтобы открыть выданную ссылку. Не продлевается.
const ownerViewTTL = 15 * time.Minute

// openOwnerView — POST /client/{id}/view: выдать билет на просмотр контура.
//
// НЕ подмена клиента, а отдельный режим: строго read-only, с плашкой в
// интерфейсе и следом в обоих журналах. Подмена сделала бы действия владельца
// неотличимыми от действий клиента, и разбор инцидента развалился бы.
//
// Билет гасит ХАБ через машинный путь /v1 — направление «хаб опрашивает»
// сохраняется, входящего пути в контур суперадминки не появляется.
func (s *server) openOwnerView(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	back := clientPath(id)
	c, err := s.Store.GetClient(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if !s.confirm(w, r, back) {
		return
	}
	tok, err := auth.NewSessionToken()
	if err != nil {
		s.back(w, r, back, "", "Не удалось выпустить билет")
		return
	}
	now := time.Now()
	if err := s.Store.CreateOwnerViewTicket(auth.HashToken(tok), id, now, now.Add(ownerViewTTL)); err != nil {
		s.back(w, r, back, "", "Не удалось выпустить билет")
		return
	}
	_ = s.Store.AddEvent(model.Event{At: now.UTC().Format(time.RFC3339),
		Kind: model.EventOwnerViewOpened, Actor: "owner", Detail: c.Name})

	q := url.Values{}
	q.Set("view", tok)
	http.Redirect(w, r, back+"?"+q.Encode(), http.StatusSeeOther)
}

// redeemOwnerView — POST /v1/owner-view/redeem под LICENSED_HUB_TOKEN.
//
// Гасит билет и сообщает хабу, чей контур открывать. Одноразовость — на стороне
// базы: между проверкой и гашением нет окна.
func (s *server) redeemOwnerView(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "BAD_REQUEST"})
		return
	}
	_, uid, err := s.Store.RedeemOwnerViewTicket(auth.HashToken(req.Token), time.Now())
	if err != nil || uid == "" {
		// Истёкший, использованный и выдуманный билет неотличимы: подсказывать,
		// какой именно, незачем.
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "NOT_FOUND"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"tenantUid": uid})
}
