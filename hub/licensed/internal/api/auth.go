package api

import (
	"errors"
	"net/http"
	"time"

	"ledcastlicensed/internal/auth"
	"ledcastlicensed/internal/web"
)

// HTTP-слой входа (spec_17 §9.2) и восстановления (§9.5).

// sessionToken достаёт токен из куки.
func (s *server) sessionToken(r *http.Request) string {
	c, err := r.Cookie(auth.SessionCookieName(s.Secure))
	if err != nil {
		return ""
	}
	return c.Value
}

// setSessionCookie выставляет куку в самой строгой форме, допустимой в текущем
// режиме (см. auth.SessionCookieName — имя связано с наличием Secure).
func setSessionCookie(w http.ResponseWriter, token string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName(secure),
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(auth.SessionTTL.Seconds()),
	})
}

func clearSessionCookie(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName(secure),
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}

// requireSession — гейт всей панели.
func (s *server) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := s.sessionToken(r)
		if err := s.Auth.Session(tok, time.Now()); err != nil {
			clearSessionCookie(w, s.Secure)
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireCSRF защищает мутирующие запросы.
//
// SameSite=Strict — первая линия, но полагаться только на неё нельзя: она
// зависит от поведения браузера, а токен проверяется нами.
func (s *server) requireCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "битая форма", http.StatusBadRequest)
			return
		}
		if !auth.CheckCSRF(s.sessionToken(r), r.PostFormValue("csrf")) {
			s.Log.Warn("licensed: не сошёлся CSRF", "path", r.URL.Path, "ip", clientIP(r))
			http.Error(w, "запрос отклонён", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// page собирает общую обёртку с CSRF-токеном текущей сессии.
func (s *server) page(r *http.Request, title, nav string) web.Page {
	return web.Page{Title: title, Nav: nav, CSRF: auth.CSRFToken(s.sessionToken(r))}
}

// --- /login ---

func (s *server) showLogin(w http.ResponseWriter, r *http.Request) {
	// Уже вошедшего не держим на форме входа.
	if err := s.Auth.Session(s.sessionToken(r), time.Now()); err == nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.Web.Render(w, http.StatusOK, "login", web.Page{Title: "Вход"})
}

func (s *server) doLogin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "битая форма", http.StatusBadRequest)
		return
	}
	ip := clientIP(r)
	now := time.Now()
	password := r.PostFormValue("password")

	// Ветка восстановления по коду (§9.5, уровень 1).
	if r.PostFormValue("mode") == "recovery" {
		tok, reset, err := s.Auth.LoginWithRecovery(ip, password, r.PostFormValue("code"), now)
		if err != nil {
			s.renderLoginError(w, err)
			return
		}
		setSessionCookie(w, tok, s.Secure)
		s.showSecrets(w, reset)
		return
	}

	tok, err := s.Auth.Login(ip, password, r.PostFormValue("totp"), now)
	if err != nil {
		s.renderLoginError(w, err)
		return
	}
	setSessionCookie(w, tok, s.Secure)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// renderLoginError показывает единственную формулировку на все причины отказа.
//
// Сказать «неверный код» значило бы подтвердить, что пароль подошёл, — это
// половина работы за атакующего. Исключение — лимит попыток: там честный ответ
// ничего не выдаёт, зато экономит владельцу нервы.
func (s *server) renderLoginError(w http.ResponseWriter, err error) {
	msg := "Пароль или код не подошли."
	code := http.StatusUnauthorized
	if errors.Is(err, auth.ErrLimited) {
		msg = "Слишком много попыток. " + err.Error()
		code = http.StatusTooManyRequests
	}
	s.Web.Render(w, code, "login", web.Page{Title: "Вход", Error: msg})
}

func (s *server) doLogout(w http.ResponseWriter, r *http.Request) {
	_ = s.Auth.Logout(s.sessionToken(r))
	clearSessionCookie(w, s.Secure)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// --- /recover (break-glass, §9.5 уровень 2) ---

func (s *server) showRecover(w http.ResponseWriter, r *http.Request) {
	t := r.URL.Query().Get("t")
	if t == "" {
		// Без токена страницы не существует: угадывать нечего.
		http.NotFound(w, r)
		return
	}
	s.Web.Render(w, http.StatusOK, "recover", web.Page{
		Title: "Восстановление доступа", Data: t,
	})
}

func (s *server) doRecover(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "битая форма", http.StatusBadRequest)
		return
	}
	t := r.PostFormValue("t")
	pw := r.PostFormValue("password")

	fail := func(msg string) {
		s.Web.Render(w, http.StatusBadRequest, "recover", web.Page{
			Title: "Восстановление доступа", Error: msg, Data: t,
		})
	}
	if pw != r.PostFormValue("confirm") {
		fail("Пароли не совпали.")
		return
	}
	if n := len([]rune(pw)); n < minPasswordRunes {
		// Считаем руны, а не байты: кириллическая буква занимает два байта, и
		// байтовая проверка пропустила бы пароль из семи символов. Эта ошибка
		// уже была допущена в CLI — здесь она не повторяется.
		fail("Пароль слишком короткий — нужно не меньше 12 символов.")
		return
	}

	tok, reset, err := s.Auth.ConsumeBreakGlass(t, pw, clientIP(r), time.Now())
	if err != nil {
		fail("Ссылка недействительна: она одноразовая и живёт 15 минут.")
		return
	}
	setSessionCookie(w, tok, s.Secure)
	s.showSecrets(w, reset)
}

// minPasswordRunes дублирует границу из CLI. Значение одно и то же и должно
// таким остаться.
const minPasswordRunes = 12

// showSecrets показывает новый второй фактор и коды — один раз.
func (s *server) showSecrets(w http.ResponseWriter, reset auth.Reset) {
	s.Web.Render(w, http.StatusOK, "secrets", web.Page{
		Title: "Сохраните это сейчас",
		Data: struct {
			TOTPFormatted string
			RecoveryCodes []string
		}{
			TOTPFormatted: auth.FormatSecret(reset.TOTPSecret),
			RecoveryCodes: reset.RecoveryCodes,
		},
	})
}
