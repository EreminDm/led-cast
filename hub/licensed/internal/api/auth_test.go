package api

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"ledcastlicensed/internal/auth"
)

const uiPassword = "правильный-конь-батарейка"

// browser — клиент с кукисами и без автоматических редиректов: нам важно
// видеть сами 303/302, а не то, куда они привели.
func browser(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// initUI настраивает вход и возвращает клиент и TOTP-секрет.
func initUI(t *testing.T, r *rig) (*http.Client, string) {
	t.Helper()
	svc := auth.New(r.store)
	reset, err := svc.Initialize(uiPassword, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return browser(t), reset.TOTPSecret
}

func currentCode(t *testing.T, secret string) string {
	t.Helper()
	c, err := auth.CurrentTOTP(secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// login проходит вход и оставляет куку в jar клиента.
func login(t *testing.T, r *rig, cl *http.Client, secret string) {
	t.Helper()
	resp, err := cl.PostForm(r.srv.URL+"/login", url.Values{
		"password": {uiPassword}, "totp": {currentCode(t, secret)},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("вход не удался: код %d", resp.StatusCode)
	}
}

// csrfFrom вытаскивает токен из формы выхода на главной странице.
func csrfFrom(t *testing.T, r *rig, cl *http.Client) string {
	t.Helper()
	resp, err := cl.Get(r.srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body := readAll(t, resp)
	const marker = `name="csrf" value="`
	i := strings.Index(body, marker)
	if i < 0 {
		t.Fatal("на странице нет CSRF-токена")
	}
	rest := body[i+len(marker):]
	j := strings.IndexByte(rest, '"')
	if j < 0 {
		t.Fatal("CSRF-токен не разобран")
	}
	return rest[:j]
}

func readAll(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// assertSessionCookie проверяет, что кука выставлена и её имя согласовано с
// собственными атрибутами.
//
// Последнее — не педантизм. Префикс __Host- это ОБЕЩАНИЕ о свойствах куки, и
// клиент, встретивший его без Secure, обязан выбросить куку целиком. Именно так
// и случилось при первой сборке: панель отдавала __Host- без Secure в
// отладочном режиме, curl молча ничего не сохранял, и войти было нельзя.
// cookiejar из stdlib правила префиксов НЕ проверяет, поэтому тест, смотревший
// только на наличие куки, эту поломку пропустил.
func assertSessionCookie(t *testing.T, resp *http.Response) {
	t.Helper()
	for _, c := range resp.Cookies() {
		if c.Name != auth.SessionCookieSecure && c.Name != auth.SessionCookieDev {
			continue
		}
		if c.Value == "" {
			t.Fatal("пустая сессионная кука")
		}
		if !c.HttpOnly {
			t.Error("кука не HttpOnly — станет доступна скрипту")
		}
		if c.SameSite != http.SameSiteStrictMode {
			t.Error("кука не SameSite=Strict")
		}
		if c.Path != "/" {
			t.Errorf("Path = %q, ждали /", c.Path)
		}
		if c.Name == auth.SessionCookieSecure && !c.Secure {
			t.Fatalf("кука названа %q, но без Secure — браузер её отбросит целиком",
				c.Name)
		}
		if c.Domain != "" {
			t.Errorf("Domain = %q; префикс __Host- запрещает Domain", c.Domain)
		}
		return
	}
	t.Fatal("сессионная кука не выставлена")
}

// Имя куки обязано соответствовать режиму в обе стороны.
func TestCookieNameMatchesSecurity(t *testing.T) {
	if got := auth.SessionCookieName(true); got != auth.SessionCookieSecure {
		t.Errorf("в проде имя %q", got)
	}
	if got := auth.SessionCookieName(false); got != auth.SessionCookieDev {
		t.Errorf("в отладке имя %q", got)
	}
	if strings.HasPrefix(auth.SessionCookieDev, "__Host-") {
		t.Fatal("отладочное имя носит префикс __Host-, обещания которого не выполняются")
	}
	if !strings.HasPrefix(auth.SessionCookieSecure, "__Host-") {
		t.Fatal("в проде потерян префикс __Host-")
	}
}

// В прод-режиме кука обязана быть __Host- И Secure одновременно.
//
// Смотрим прямо на Set-Cookie, а не через jar: cookiejar из stdlib правила
// префиксов не проверяет и именно поэтому пропустил невалидную куку в первой
// сборке. Браузер и curl её отбрасывали, и войти было нельзя.
func TestSecureModeCookieIsValid(t *testing.T) {
	r := setupSecure(t)
	cl, secret := initUI(t, r)

	resp, err := cl.PostForm(r.srv.URL+"/login", url.Values{
		"password": {uiPassword}, "totp": {currentCode(t, secret)},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("код %d", resp.StatusCode)
	}

	var found bool
	for _, c := range resp.Cookies() {
		if c.Name != auth.SessionCookieSecure {
			continue
		}
		found = true
		if !c.Secure {
			t.Error("__Host- без Secure — клиент отбросит куку целиком")
		}
		if c.Path != "/" {
			t.Errorf("__Host- требует Path=/, получили %q", c.Path)
		}
		if c.Domain != "" {
			t.Errorf("__Host- запрещает Domain, получили %q", c.Domain)
		}
	}
	if !found {
		t.Fatalf("в прод-режиме не выставлена кука %q", auth.SessionCookieSecure)
	}
}

// Панель не должна открываться никому без сессии — это главное свойство.
func TestPanelRequiresSession(t *testing.T) {
	r := setup(t)
	cl := browser(t)

	for _, path := range []string{"/", "/licenses", "/clients", "/anything"} {
		resp, err := cl.Get(r.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		// Либо редирект на вход, либо 404 — но никогда 200 с содержимым.
		if resp.StatusCode == http.StatusOK {
			t.Errorf("%s отдал 200 без сессии", path)
		}
		if resp.StatusCode == http.StatusSeeOther {
			if loc := resp.Header.Get("Location"); loc != "/login" {
				t.Errorf("%s: редирект на %q, ждали /login", path, loc)
			}
		}
	}
}

func TestLoginFlow(t *testing.T) {
	r := setup(t)
	cl, secret := initUI(t, r)

	t.Run("форма входа открыта", func(t *testing.T) {
		resp, err := cl.Get(r.srv.URL + "/login")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("код %d", resp.StatusCode)
		}
	})

	t.Run("неверные данные", func(t *testing.T) {
		resp, err := cl.PostForm(r.srv.URL+"/login", url.Values{
			"password": {"не тот"}, "totp": {"000000"},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("код %d, ждали 401", resp.StatusCode)
		}
		body := readAll(t, resp)
		// Формулировка обязана быть одна на все причины: «неверный код»
		// подтвердило бы, что пароль подошёл.
		if strings.Contains(body, "код не подошёл") || strings.Contains(body, "пароль неверен") {
			t.Fatal("сообщение выдаёт, какой фактор не сошёлся")
		}
	})

	t.Run("верные данные", func(t *testing.T) {
		resp, err := cl.PostForm(r.srv.URL+"/login", url.Values{
			"password": {uiPassword}, "totp": {currentCode(t, secret)},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("код %d, ждали 303", resp.StatusCode)
		}
		assertSessionCookie(t, resp)
	})

	t.Run("панель открылась", func(t *testing.T) {
		resp, err := cl.Get(r.srv.URL + "/")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("код %d", resp.StatusCode)
		}
		body := readAll(t, resp)
		if !strings.Contains(body, "Выпущенные ключи") {
			t.Fatal("на главной нет реестра ключей")
		}
		if !strings.Contains(body, r.key) {
			t.Fatal("выпущенный ключ не показан")
		}
	})
}

func TestLogoutEndsSession(t *testing.T) {
	r := setup(t)
	cl, secret := initUI(t, r)
	login(t, r, cl, secret)

	// Выход — мутирующее действие, значит нужен CSRF-токен со страницы.
	csrf := csrfFrom(t, r, cl)
	resp, err := cl.PostForm(r.srv.URL+"/logout", url.Values{"csrf": {csrf}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("код %d", resp.StatusCode)
	}

	after, err := cl.Get(r.srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	after.Body.Close()
	if after.StatusCode == http.StatusOK {
		t.Fatal("панель открыта после выхода")
	}
}

// Без CSRF-токена мутирующий запрос обязан отлетать, даже с живой сессией.
func TestCSRFRequired(t *testing.T) {
	r := setup(t)
	cl, secret := initUI(t, r)
	login(t, r, cl, secret)

	for name, form := range map[string]url.Values{
		"без токена": {},
		"пустой":     {"csrf": {""}},
		"чужой":      {"csrf": {"0123456789abcdef0123456789abcdef"}},
	} {
		resp, err := cl.PostForm(r.srv.URL+"/logout", form)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: код %d, ждали 403", name, resp.StatusCode)
		}
	}
}

// Страница восстановления не существует без токена: угадывать нечего.
func TestRecoverNeedsToken(t *testing.T) {
	r := setup(t)
	cl := browser(t)
	resp, err := cl.Get(r.srv.URL + "/recover")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("код %d, ждали 404", resp.StatusCode)
	}
}

func TestBreakGlassOverHTTP(t *testing.T) {
	r := setup(t)
	cl, _ := initUI(t, r)

	tok, _, err := auth.New(r.store).IssueBreakGlass(time.Now())
	if err != nil {
		t.Fatal(err)
	}

	// Страница открывается по ссылке.
	resp, err := cl.Get(r.srv.URL + "/recover?t=" + tok)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("код %d", resp.StatusCode)
	}

	t.Run("короткий пароль отвергнут", func(t *testing.T) {
		// Кириллица: семь букв — 14 байт. Байтовая проверка пропустила бы.
		resp, err := cl.PostForm(r.srv.URL+"/recover", url.Values{
			"t": {tok}, "password": {"коротко"}, "confirm": {"коротко"},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("код %d, ждали 400", resp.StatusCode)
		}
	})

	t.Run("пароли не совпали", func(t *testing.T) {
		resp, err := cl.PostForm(r.srv.URL+"/recover", url.Values{
			"t": {tok}, "password": {"новый-длинный-пароль"}, "confirm": {"другой-длинный-пароль"},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("код %d", resp.StatusCode)
		}
	})

	t.Run("успешное восстановление", func(t *testing.T) {
		const newPw = "новый-длинный-пароль-владельца"
		resp, err := cl.PostForm(r.srv.URL+"/recover", url.Values{
			"t": {tok}, "password": {newPw}, "confirm": {newPw},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("код %d", resp.StatusCode)
		}
		body := readAll(t, resp)
		// Новые секреты показываются ровно один раз — здесь.
		if !strings.Contains(body, "Сохраните это сейчас") {
			t.Fatal("не показана страница с новыми секретами")
		}
		if !strings.Contains(body, "Коды восстановления") {
			t.Fatal("не показаны новые коды восстановления")
		}
		assertSessionCookie(t, resp)
	})

	t.Run("ссылка одноразовая", func(t *testing.T) {
		resp, err := cl.PostForm(r.srv.URL+"/recover", url.Values{
			"t": {tok}, "password": {"ещё-один-длинный-пароль"}, "confirm": {"ещё-один-длинный-пароль"},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Fatal("ссылка сработала повторно")
		}
	})
}

// Заголовки безопасности — то, что защищает панель от чужой страницы.
func TestSecurityHeaders(t *testing.T) {
	r := setup(t)
	cl := browser(t)
	resp, err := cl.Get(r.srv.URL + "/login")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	csp := resp.Header.Get("Content-Security-Policy")
	// На панели нет ни строчки JS, поэтому запрет может быть предельным.
	// Если это правило когда-нибудь ослабят, тест обязан упасть.
	if !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("CSP не запрещает всё по умолчанию: %q", csp)
	}
	if !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("CSP разрешает вставку в чужой фрейм: %q", csp)
	}
	for h, want := range map[string]string{
		"X-Frame-Options":        "DENY",
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "no-referrer",
		"Cache-Control":          "no-store",
	} {
		if got := resp.Header.Get(h); got != want {
			t.Errorf("%s = %q, ждали %q", h, got, want)
		}
	}
}

// Машинный путь не должен пускать по сессии, а панель — по токену хаба.
func TestPlanesAreSeparate(t *testing.T) {
	r := setup(t)
	cl, secret := initUI(t, r)
	login(t, r, cl, secret)

	t.Run("сессия не открывает /v1/heartbeat", func(t *testing.T) {
		resp, err := cl.PostForm(r.srv.URL+"/v1/heartbeat", url.Values{})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("код %d, ждали 401", resp.StatusCode)
		}
	})

	t.Run("токен хаба не открывает панель", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, r.srv.URL+"/", nil)
		req.Header.Set("Authorization", "Bearer "+hubToken)
		resp, err := browser(t).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Fatal("панель открылась по токену хаба")
		}
	})
}
