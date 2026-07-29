package api

// Вход клиентов в хаб (spec_18 §7). Сессионная кука вместо общего bearer:
// хабу нужно знать, КТО пришёл, а не только что предъявивший знает секрет.

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"ledcasthub/internal/auth"
	"ledcasthub/internal/model"
	"ledcasthub/internal/store"
)

// ctxKey — тип ключа контекста, чтобы не столкнуться с чужими ключами.
type ctxKey int

const ctxIdentity ctxKey = iota

// identityFrom достаёт личность из контекста запроса.
func identityFrom(r *http.Request) (auth.Identity, bool) {
	id, ok := r.Context().Value(ctxIdentity).(auth.Identity)
	return id, ok
}

// scoped — область видимости запроса (spec_18 §6.2).
//
// ЕДИНСТВЕННЫЙ способ добраться до тенантных данных из хендлера. Тенант здесь
// не параметр, а свойство запроса: его нельзя ни забыть, ни взять из тела или
// query — там его просто нет.
//
// Второе значение false означает, что ответ уже написан.
func (s *server) scoped(w http.ResponseWriter, r *http.Request) (*store.Scoped, bool) {
	id, ok := identityFrom(r)
	if !ok || id.Scoped == nil {
		writeAPIError(w, http.StatusUnauthorized, "UNAUTHORIZED", "нужен вход", nil)
		return nil, false
	}
	return id.Scoped, true
}

// withScope кладёт готовую область видимости в контекст. Используется плеерными
// путями, где тенант выводится из строки плеера, а не из сессии (§2.4).
func withScope(r *http.Request, sc *store.Scoped) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), ctxIdentity, auth.Identity{Scoped: sc}))
}

// sessionToken читает токен сессии из куки.
func (s *server) sessionToken(r *http.Request) string {
	c, err := r.Cookie(auth.SessionCookieName(s.d.SecureCookie))
	if err != nil {
		return ""
	}
	return c.Value
}

// setSessionCookie выставляет куку сессии.
//
// HttpOnly — страница не должна иметь доступа к токену, иначе CSRF-схема
// (§7.1) теряет основание. SameSite=Strict — первая линия против межсайтовых
// запросов.
func (s *server) setSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName(s.d.SecureCookie),
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.d.SecureCookie,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(auth.SessionTTL / time.Second),
	})
}

func (s *server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName(s.d.SecureCookie),
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.d.SecureCookie,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}

// clientIP берёт адрес запроса. chi/middleware.RealIP уже разобрал
// X-Forwarded-For, поэтому здесь достаточно RemoteAddr.
func clientIP(r *http.Request) string {
	if h := r.RemoteAddr; h != "" {
		if i := lastIndexByte(h, ':'); i > 0 {
			return h[:i]
		}
		return h
	}
	return ""
}

func lastIndexByte(s string, c byte) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == c {
			return i
		}
	}
	return -1
}

// --- Хендлеры ---

type loginRequest struct {
	Login    string `json:"login"`
	Password string `json:"password"`
}

type meResponse struct {
	User   model.User   `json:"user"`
	Tenant model.Tenant `json:"tenant"`
	// CSRF — токен для мутирующих запросов (§7.1). Выводится из токена сессии,
	// поэтому не хранится на сервере.
	CSRF string `json:"csrf"`
	// OwnerView — идёт ли просмотр от имени владельца (§10). SPA рисует по нему
	// заметную плашку: человек обязан видеть, что он не в своей сессии.
	OwnerView bool `json:"ownerView"`
}

// doLogin — POST /api/auth/login.
func (s *server) doLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid body", nil)
		return
	}
	now := time.Now()
	tok, u, err := s.d.Auth.Login(req.Login, req.Password, clientIP(r), r.UserAgent(), now)
	switch {
	case errors.Is(err, auth.ErrLimited):
		// 429 отдаём честно: лимит — не «неверный пароль», и человек, попавший
		// под backoff, обязан понять, что ему надо подождать, а не гадать.
		writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
		return
	case errors.Is(err, auth.ErrDenied):
		// Один и тот же ответ на неверный логин, неверный пароль, отключённую
		// учётку и заблокированного клиента (§7.3).
		writeAPIError(w, http.StatusUnauthorized, "UNAUTHORIZED", "неверный логин или пароль", nil)
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "login failed")
		return
	}
	s.setSessionCookie(w, tok)
	writeJSON(w, http.StatusOK, map[string]any{
		"mustChange": u.MustChange,
		"csrf":       auth.CSRFToken(tok),
	})
}

// doLogout — POST /api/auth/logout.
func (s *server) doLogout(w http.ResponseWriter, r *http.Request) {
	tok := s.sessionToken(r)
	if id, ok := identityFrom(r); ok {
		_ = s.d.Store.AddEvent(model.HubEvent{
			TenantID: id.User.TenantID, UserID: id.User.ID,
			Kind: model.EventLogout, IP: clientIP(r),
		})
	}
	_ = s.d.Auth.Logout(tok)
	s.clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

// getMe — GET /api/auth/me: кто я, в каком клиенте и CSRF-токен.
func (s *server) getMe(w http.ResponseWriter, r *http.Request) {
	id, ok := identityFrom(r)
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "UNAUTHORIZED", "нет сессии", nil)
		return
	}
	writeJSON(w, http.StatusOK, meResponse{
		User:      id.User,
		Tenant:    id.Tenant,
		CSRF:      auth.CSRFToken(s.sessionToken(r)),
		OwnerView: id.Session.Kind == model.SessionOwnerView,
	})
}

type passwordRequest struct {
	Current string `json:"current"`
	New     string `json:"new"`
	Confirm string `json:"confirm"`
}

// changePassword — POST /api/auth/password: смена пароля с двойным вводом.
func (s *server) changePassword(w http.ResponseWriter, r *http.Request) {
	id, ok := identityFrom(r)
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "UNAUTHORIZED", "нет сессии", nil)
		return
	}
	var req passwordRequest
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid body", nil)
		return
	}
	now := time.Now()
	tok, err := s.d.Auth.ChangePassword(id.User, req.Current, req.New, req.Confirm,
		s.sessionToken(r), clientIP(r), r.UserAgent(), now)
	switch {
	case errors.Is(err, auth.ErrDenied):
		writeAPIError(w, http.StatusUnauthorized, "UNAUTHORIZED", "текущий пароль неверен", nil)
		return
	case errors.Is(err, auth.ErrPasswordMismatch):
		writeAPIError(w, http.StatusBadRequest, "PASSWORD_MISMATCH", "пароль и подтверждение не совпадают", nil)
		return
	case errors.Is(err, auth.ErrPasswordShort):
		writeAPIError(w, http.StatusBadRequest, "PASSWORD_SHORT",
			"пароль должен быть не короче 12 символов", nil)
		return
	case errors.Is(err, auth.ErrPasswordSame):
		writeAPIError(w, http.StatusBadRequest, "PASSWORD_SAME",
			"новый пароль совпадает с текущим", nil)
		return
	case errors.Is(err, auth.ErrPasswordObvious):
		writeAPIError(w, http.StatusBadRequest, "PASSWORD_OBVIOUS",
			"такой пароль слишком легко подобрать", nil)
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "change password failed")
		return
	}
	// Сессия провёрнута: браузер обязан получить новую куку, иначе следующий
	// же запрос уйдёт со старым токеном, который только что погашен.
	s.setSessionCookie(w, tok)
	writeJSON(w, http.StatusOK, map[string]any{"csrf": auth.CSRFToken(tok)})
}

// --- Middleware ---

// requireSession пускает только с живой сессией и кладёт личность в контекст.
func (s *server) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := s.d.Auth.Resolve(s.sessionToken(r), time.Now())
		if err != nil {
			writeAPIError(w, http.StatusUnauthorized, "UNAUTHORIZED", "нужен вход", nil)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxIdentity, id)))
	})
}

// requirePasswordChanged закрывает всё, кроме смены пароля и выхода, пока
// временный пароль не сменён (spec_18 §7.2).
//
// Гейт стоит ЗДЕСЬ, а не в SPA: проверка на фронте — подсказка пользователю, а
// не защита, и curl её не видит.
func (s *server) requirePasswordChanged(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := identityFrom(r)
		if ok && id.User.MustChange {
			writeAPIError(w, http.StatusConflict, "PASSWORD_CHANGE_REQUIRED",
				"нужно сменить временный пароль", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireCSRF сверяет одноразовый токен на мутирующих запросах.
//
// SameSite=Strict — первая линия, этот токен — вторая. Читающие методы не
// проверяются: они ничего не меняют, а требовать заголовок на GET означало бы
// сломать переходы по ссылкам.
func (s *server) requireCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if !auth.CheckCSRF(s.sessionToken(r), r.Header.Get("X-CSRF-Token")) {
			writeAPIError(w, http.StatusForbidden, "CSRF", "csrf token mismatch", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireRole пускает только роли не ниже указанной (spec_18 §8).
func (s *server) requireRole(min string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, ok := identityFrom(r)
			if !ok || !model.RoleAtLeast(id.User.Role, min) {
				writeAPIError(w, http.StatusForbidden, "FORBIDDEN", "недостаточно прав", nil)
				return
			}
			// Режим наблюдения владельца (§10) — строго read-only, независимо
			// от того, какую роль несёт подставленная учётка.
			if id.Session.Kind == model.SessionOwnerView && !isRead(r.Method) {
				writeAPIError(w, http.StatusForbidden, "READ_ONLY",
					"режим наблюдения: изменения недоступны", nil)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func isRead(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// requireOwner — ручки, которые не принадлежат ни одному клиенту (spec_18 §8.1).
//
// Единственный оставшийся потребитель общего bearer'а: настройки парка (TZ,
// сдвиг часов, publicBaseUrl, горизонт плана) — инфраструктура, а не данные
// клиента. Меняет их владелец: через CLI, суперадминку или этим токеном.
//
// Пустой токен → закрыто наглухо, а НЕ открыто. Это разворот прежнего
// поведения: раньше пустой --api-token означал «дев-режим, пускаем всех», и
// именно так продакшен однажды и оказался открытым (§2.1). Умолчание обязано
// быть безопасным.
func (s *server) requireOwner(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.d.APIToken == "" || !ctEq(bearerToken(r.Header.Get("Authorization")), s.d.APIToken) {
			writeAPIError(w, http.StatusForbidden, "OWNER_ONLY",
				"настройки парка меняет владелец хаба", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// listEvents — GET /api/events: лента журнала клиента (spec_18 §7.5).
func (s *server) listEvents(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scoped(w, r)
	if !ok {
		return
	}
	limit := 0
	if v := r.URL.Query().Get("limit"); v != "" {
		limit, _ = strconv.Atoi(v)
	}
	events, err := sc.Events(limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list events failed")
		return
	}
	writeJSON(w, http.StatusOK, events)
}

// tenantEvent — короткая запись в журнал от имени текущего пользователя.
func (s *server) tenantEvent(r *http.Request, kind, target, detail string) {
	id, ok := identityFrom(r)
	if !ok {
		return
	}
	_ = s.d.Store.AddEvent(model.HubEvent{
		TenantID: id.User.TenantID, UserID: id.User.ID,
		Kind: kind, Target: target, IP: clientIP(r), Detail: detail,
	})
}

// ensureStoreErr переводит store.ErrNotFound в 404 — единообразно и без
// подтверждения существования чужих объектов (§6.4).
func isNotFound(err error) bool { return errors.Is(err, store.ErrNotFound) }

// ownerViewTTL — сколько живёт режим наблюдения (spec_18 §10). Не продлевается.
const ownerViewTTL = 30 * time.Minute

// ownerView — GET /admin/owner-view?t=<билет>: открыть контур клиента на
// просмотр от имени владельца (spec_18 §10).
//
// НЕ подмена клиента. Сессия помечена SessionOwnerView, и requireRole режет
// любую мутацию независимо от роли; в интерфейсе висит плашка. Подмена сделала
// бы действия владельца неотличимыми от действий клиента в журнале, и разбор
// инцидента развалился бы.
//
// Клиент ВИДИТ факт входа — событие пишется в его журнал намеренно. Скрытый
// просмотр коммерческих данных клиента — это то, что однажды придётся
// объяснять.
func (s *server) ownerView(w http.ResponseWriter, r *http.Request) {
	if s.d.Licensed == nil || !s.d.Licensed.Enabled() || s.d.Auth == nil {
		http.NotFound(w, r)
		return
	}
	token := r.URL.Query().Get("t")
	if token == "" {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	tenant, err := s.d.Licensed.RedeemOwnerView(ctx, token)
	if err != nil || tenant == "" {
		// Истёкший, использованный и выдуманный билет неотличимы.
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "билет недействителен", nil)
		return
	}
	if _, err := s.d.Store.GetTenant(tenant); err != nil {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "клиент не найден", nil)
		return
	}
	tok, err := s.d.Auth.StartOwnerView(tenant, clientIP(r), r.UserAgent(), ownerViewTTL, time.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "owner view failed")
		return
	}
	s.setSessionCookie(w, tok)
	http.Redirect(w, r, "/admin/", http.StatusSeeOther)
}
