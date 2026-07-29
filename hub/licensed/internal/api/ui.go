package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"ledcastlicensed/internal/licensekey"
	"ledcastlicensed/internal/model"
	"ledcastlicensed/internal/store"
	"ledcastlicensed/internal/web"
)

// Страницы панели (spec_17 §9.1).

// licenseRow — строка реестра выпущенных ключей.
type licenseRow struct {
	model.License
	ClientName string
	// Признаки считаются здесь, а не в шаблоне: шаблон не место для правил
	// предметной области.
	Conflict bool
	Blocked  bool
}

func (s *server) clientNames() (map[int64]string, error) {
	clients, err := s.Store.ListClients()
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]string, len(clients))
	for _, c := range clients {
		byID[c.ID] = c.Name
	}
	return byID, nil
}

func (s *server) rows(list []model.License) ([]licenseRow, int, error) {
	byID, err := s.clientNames()
	if err != nil {
		return nil, 0, err
	}
	out := make([]licenseRow, 0, len(list))
	conflicts := 0
	for _, l := range list {
		r := licenseRow{
			License:    l,
			ClientName: byID[l.ClientID],
			Conflict:   l.State == model.StateConflict,
			Blocked:    l.Status != model.StatusActive,
		}
		if r.Conflict {
			conflicts++
		}
		out = append(out, r)
	}
	return out, conflicts, nil
}

// fail отдаёт страницу с сообщением об ошибке, не роняя запрос.
func (s *server) fail(w http.ResponseWriter, r *http.Request, page, title, nav, msg string, err error) {
	if err != nil {
		s.Log.Error("licensed: "+title, "err", err, "path", r.URL.Path)
	}
	p := s.page(r, title, nav)
	p.Error = msg
	s.Web.Render(w, http.StatusInternalServerError, page, p)
}

// --- Реестр ключей (§9.1.2) ---

func (s *server) showLicenses(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListLicenses()
	if err != nil {
		s.fail(w, r, "licenses", "Ключи", "licenses", "Не удалось прочитать реестр.", err)
		return
	}
	rows, conflicts, err := s.rows(list)
	if err != nil {
		s.fail(w, r, "licenses", "Ключи", "licenses", "Не удалось прочитать клиентов.", err)
		return
	}
	p := s.page(r, "Ключи", "licenses")
	p.Notice = r.URL.Query().Get("ok")
	p.Data = struct {
		Rows      []licenseRow
		Conflicts int
	}{rows, conflicts}
	s.Web.Render(w, http.StatusOK, "licenses", p)
}

// --- Конфликты (§9.1) ---

type conflictView struct {
	licenseRow
	Instances []model.Instance
}

func (s *server) showConflicts(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ConflictedLicenses()
	if err != nil {
		s.fail(w, r, "conflicts", "Конфликты", "conflicts", "Не удалось прочитать реестр.", err)
		return
	}
	rows, _, err := s.rows(list)
	if err != nil {
		s.fail(w, r, "conflicts", "Конфликты", "conflicts", "Не удалось прочитать клиентов.", err)
		return
	}
	views := make([]conflictView, 0, len(rows))
	for _, row := range rows {
		inst, err := s.Store.AllInstances(row.Key)
		if err != nil {
			s.fail(w, r, "conflicts", "Конфликты", "conflicts", "Не удалось прочитать инстансы.", err)
			return
		}
		views = append(views, conflictView{licenseRow: row, Instances: inst})
	}
	p := s.page(r, "Конфликты", "conflicts")
	p.Notice = r.URL.Query().Get("ok")
	p.Data = views
	s.Web.Render(w, http.StatusOK, "conflicts", p)
}

// --- Карточка лицензии ---

func (s *server) showLicense(w http.ResponseWriter, r *http.Request) {
	key, lic, ok := s.lookupLicense(w, r)
	if !ok {
		return
	}
	byID, err := s.clientNames()
	if err != nil {
		s.fail(w, r, "license", "Лицензия", "licenses", "Не удалось прочитать клиентов.", err)
		return
	}
	instances, err := s.Store.AllInstances(key)
	if err != nil {
		s.fail(w, r, "license", "Лицензия", "licenses", "Не удалось прочитать инстансы.", err)
		return
	}
	events, err := s.Store.Events(key, 100)
	if err != nil {
		s.fail(w, r, "license", "Лицензия", "licenses", "Не удалось прочитать журнал.", err)
		return
	}

	p := s.page(r, "Лицензия "+licensekey.Tail(key), "licenses")
	p.Notice = r.URL.Query().Get("ok")
	p.Error = r.URL.Query().Get("err")
	p.Data = struct {
		L          model.License
		ClientName string
		Instances  []model.Instance
		Events     []model.Event
		Conflict   bool
		Active     bool
	}{lic, byID[lic.ClientID], instances, events,
		lic.State == model.StateConflict, lic.Status == model.StatusActive}
	s.Web.Render(w, http.StatusOK, "license", p)
}

// lookupLicense разбирает ключ из пути и достаёт лицензию.
func (s *server) lookupLicense(w http.ResponseWriter, r *http.Request) (string, model.License, bool) {
	key, err := licensekey.Normalize(chi.URLParam(r, "key"))
	if err != nil {
		http.NotFound(w, r)
		return "", model.License{}, false
	}
	lic, err := s.Store.GetLicense(key)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return "", model.License{}, false
	}
	if err != nil {
		s.fail(w, r, "licenses", "Ключи", "licenses", "Не удалось прочитать лицензию.", err)
		return "", model.License{}, false
	}
	return key, lic, true
}

// backTo возвращает на карточку с сообщением.
//
// Сообщение уезжает в query и приезжает обратно в шаблон. Экранирование —
// стандартным url.QueryEscape, а не самодельной заменой символов: свой
// «почти правильный» экранировщик рано или поздно пропустит то, чего не ждали.
// В HTML значение попадает через html/template, который экранирует сам.
func backTo(w http.ResponseWriter, r *http.Request, key, param, msg string) {
	http.Redirect(w, r, "/license/"+key+"?"+param+"="+url.QueryEscape(msg), http.StatusSeeOther)
}

// --- Действия над лицензией ---

func (s *server) licenseAction(w http.ResponseWriter, r *http.Request) {
	key, lic, ok := s.lookupLicense(w, r)
	if !ok {
		return
	}
	now := time.Now()
	action := chi.URLParam(r, "action")

	switch action {
	case "suspend":
		if err := s.Store.SetLicenseStatus(key, model.StatusSuspended, "owner",
			r.PostFormValue("reason"), now); err != nil {
			backTo(w, r, key, "err", "Не удалось приостановить.")
			return
		}
		backTo(w, r, key, "ok", "Лицензия приостановлена.")

	case "resume":
		if err := s.Store.SetLicenseStatus(key, model.StatusActive, "owner",
			r.PostFormValue("reason"), now); err != nil {
			backTo(w, r, key, "err", "Не удалось возобновить.")
			return
		}
		backTo(w, r, key, "ok", "Лицензия возобновлена.")

	case "revoke":
		// Отзыв гасит обновления у клиента, поэтому требует подтверждения
		// вводом хвоста ключа (§9.1.2): промах мышью здесь стоит дорого.
		if licensekey.Tail(key) != strings.ToUpper(strings.TrimSpace(r.PostFormValue("tail"))) {
			backTo(w, r, key, "err", "Хвост ключа не совпал — отзыв отменён.")
			return
		}
		if err := s.Store.SetLicenseStatus(key, model.StatusRevoked, "owner",
			r.PostFormValue("reason"), now); err != nil {
			backTo(w, r, key, "err", "Не удалось отозвать.")
			return
		}
		backTo(w, r, key, "ok", "Лицензия отозвана.")

	case "enforcement":
		mode := r.PostFormValue("mode")
		if mode != model.EnforceFreeze && mode != model.EnforceBlackout {
			backTo(w, r, key, "err", "Неизвестный режим.")
			return
		}
		if err := s.Store.SetEnforcement(key, mode, now); err != nil {
			backTo(w, r, key, "err", "Не удалось сменить режим.")
			return
		}
		backTo(w, r, key, "ok", "Режим принуждения изменён.")

	case "expiry":
		until := strings.TrimSpace(r.PostFormValue("until"))
		var expires string
		if until != "" {
			d, err := time.Parse("2006-01-02", until)
			if err != nil {
				backTo(w, r, key, "err", "Дата не разобрана.")
				return
			}
			// Конец указанного дня: «до 31 января» означает, что 31-го ещё
			// работает. Показываем обратно тоже включительно (см. web.expiry).
			expires = d.Add(24 * time.Hour).UTC().Format(time.RFC3339)
		}
		if err := s.Store.SetExpiry(key, expires, "owner", now); err != nil {
			backTo(w, r, key, "err", "Не удалось изменить срок.")
			return
		}
		backTo(w, r, key, "ok", "Срок действия изменён.")

	case "rebind":
		player := strings.TrimSpace(r.PostFormValue("player"))
		if player == "" {
			backTo(w, r, key, "err", "Укажите player_id.")
			return
		}
		if player == lic.BoundPlayer {
			backTo(w, r, key, "ok", "Привязка не изменилась.")
			return
		}
		detail := fmt.Sprintf("%s → %s", orDash(lic.BoundPlayer), player)
		if err := s.Store.BindLicense(key, player, now, model.EventRebound, "owner", detail); err != nil {
			backTo(w, r, key, "err", "Не удалось перепривязать.")
			return
		}
		// Инстансы прежнего экрана к новой привязке отношения не имеют.
		if _, err := s.Store.DropInstances(key, ""); err != nil {
			s.Log.Error("licensed: очистка инстансов после перепривязки", "err", err)
		}
		backTo(w, r, key, "ok", "Лицензия перепривязана на "+player+".")

	case "resolve":
		inst := strings.TrimSpace(r.PostFormValue("instance"))
		if err := s.Store.ResolveConflict(key, inst, now); err != nil {
			backTo(w, r, key, "err", "Не удалось разрешить конфликт: "+err.Error())
			return
		}
		backTo(w, r, key, "ok", "Конфликт разрешён, признан один инстанс.")

	default:
		http.NotFound(w, r)
	}
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

// --- Клиенты ---

func (s *server) showClients(w http.ResponseWriter, r *http.Request) {
	clients, err := s.Store.ListClients()
	if err != nil {
		s.fail(w, r, "clients", "Клиенты", "clients", "Не удалось прочитать клиентов.", err)
		return
	}
	list, err := s.Store.ListLicenses()
	if err != nil {
		s.fail(w, r, "clients", "Клиенты", "clients", "Не удалось прочитать реестр.", err)
		return
	}
	type clientRow struct {
		model.Client
		Keys      int
		Conflicts int
		// Accounts — сколько учёток заведено клиенту (spec_18 §9.1). Показывается
		// в списке, чтобы «выдал ли я им доступ» не требовало открывать карточку.
		Accounts int
	}
	rows := make([]clientRow, 0, len(clients))
	for _, c := range clients {
		row := clientRow{Client: c}
		for _, l := range list {
			if l.ClientID != c.ID {
				continue
			}
			row.Keys++
			if l.State == model.StateConflict {
				row.Conflicts++
			}
		}
		if accs, err := s.Store.ListHubAccounts(c.ID); err == nil {
			row.Accounts = len(accs)
		}
		rows = append(rows, row)
	}
	p := s.page(r, "Клиенты", "clients")
	p.Notice = r.URL.Query().Get("ok")
	p.Error = r.URL.Query().Get("err")
	p.Data = rows
	s.Web.Render(w, http.StatusOK, "clients", p)
}

func (s *server) addClient(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PostFormValue("name"))
	if name == "" {
		http.Redirect(w, r, "/clients?err=Укажите+название", http.StatusSeeOther)
		return
	}
	_, err := s.Store.CreateClient(name, strings.TrimSpace(r.PostFormValue("contact")),
		strings.TrimSpace(r.PostFormValue("note")), time.Now())
	if err != nil {
		// UNIQUE на имени — единственная ожидаемая ошибка здесь.
		http.Redirect(w, r, "/clients?err=Такой+клиент+уже+есть", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/clients?ok=Клиент+заведён", http.StatusSeeOther)
}

// --- Выпуск ключа (§9.1.1) ---

func (s *server) showMint(w http.ResponseWriter, r *http.Request) {
	clients, err := s.Store.ListClients()
	if err != nil {
		s.fail(w, r, "mint", "Выпуск ключа", "licenses", "Не удалось прочитать клиентов.", err)
		return
	}
	p := s.page(r, "Выпуск ключа", "licenses")
	p.Error = r.URL.Query().Get("err")
	p.Data = struct {
		Clients []model.Client
		Today   string
	}{clients, time.Now().Format("2006-01-02")}
	s.Web.Render(w, http.StatusOK, "mint", p)
}

func (s *server) doMint(w http.ResponseWriter, r *http.Request) {
	bad := func(msg string) {
		http.Redirect(w, r, "/mint?err="+url.QueryEscape(msg), http.StatusSeeOther)
	}

	clientID := int64(0)
	if _, err := fmt.Sscan(r.PostFormValue("client"), &clientID); err != nil || clientID == 0 {
		bad("Выберите клиента")
		return
	}
	if _, err := s.Store.GetClient(clientID); err != nil {
		bad("Клиент не найден")
		return
	}
	label := strings.TrimSpace(r.PostFormValue("label"))
	if label == "" {
		bad("Укажите метку экрана")
		return
	}
	enforcement := r.PostFormValue("enforcement")
	if enforcement != model.EnforceFreeze && enforcement != model.EnforceBlackout {
		enforcement = model.EnforceFreeze
	}

	var expires string
	if until := strings.TrimSpace(r.PostFormValue("until")); until != "" {
		d, err := time.Parse("2006-01-02", until)
		if err != nil {
			bad("Дата не разобрана")
			return
		}
		expires = d.Add(24 * time.Hour).UTC().Format(time.RFC3339)
	}

	key, err := licensekey.New(nil)
	if err != nil {
		s.fail(w, r, "mint", "Выпуск ключа", "licenses", "Не удалось отчеканить ключ.", err)
		return
	}
	now := time.Now()
	lic := model.License{
		Key: key, ClientID: clientID, Status: model.StatusActive, State: model.StateOK,
		Enforcement: enforcement, Label: label,
		IssuedAt:    now.UTC().Format(time.RFC3339),
		ExpiresAt:   expires,
		BoundPlayer: strings.TrimSpace(r.PostFormValue("player")),
		Note:        strings.TrimSpace(r.PostFormValue("note")),
	}
	if lic.BoundPlayer != "" {
		lic.BoundAt = lic.IssuedAt
	}
	if err := s.Store.CreateLicense(lic, now); err != nil {
		s.fail(w, r, "mint", "Выпуск ключа", "licenses", "Не удалось сохранить лицензию.", err)
		return
	}

	client, _ := s.Store.GetClient(clientID)
	p := s.page(r, "Ключ выпущен", "licenses")
	p.Data = struct {
		L          model.License
		ClientName string
	}{lic, client.Name}
	// Ключ показывается крупно и один раз: выпуск должен быть осознанным
	// событием, а не фоновым кликом (§9.1.1).
	s.Web.Render(w, http.StatusOK, "minted", p)
}

// --- Журнал ---

func (s *server) showEvents(w http.ResponseWriter, r *http.Request) {
	events, err := s.Store.Events(r.URL.Query().Get("key"), 300)
	if err != nil {
		s.fail(w, r, "events", "Журнал", "events", "Не удалось прочитать журнал.", err)
		return
	}
	p := s.page(r, "Журнал", "events")
	p.Data = struct {
		Events []model.Event
		Key    string
	}{events, r.URL.Query().Get("key")}
	s.Web.Render(w, http.StatusOK, "events", p)
}

var _ = web.Page{}
