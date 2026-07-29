package api

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"ledcasthub/internal/model"
)

// genToken возвращает крипто-стойкий hex-токен (32 байта → 64 hex-символа).
// Используется как per-player pull-токен (spec_7.9 §3.1).
func genToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand на поддерживаемых ОС не падает; при сбое — паника лучше
		// молчаливо слабого токена.
		panic("crypto/rand failed: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// ctEq — constant-time сравнение строк (защита от тайминг-атак на токен).
func ctEq(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// requirePlayerAuth — гейт per-player эндпоинтов (spec_7.9 §3.2): GET /plan и
// POST /report. Bearer обязан совпасть с players[id].pull_token (constant-time).
// Путь {id} и токен связаны: нет токена → 401; чужой/битый токен на своём {id} →
// 403. Плеер видит и трогает только своё.
func (s *server) requirePlayerAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		// Плеер про клиентов не знает и не должен узнать (spec_18 §2.4): тенант
		// выводится ИЗ СТРОКИ ПЛЕЕРА, а не из запроса. Дальше по цепочке всё
		// идёт уже через Scoped, поэтому кампания чужого клиента физически не
		// может попасть в план этого экрана.
		tenant, err := s.d.Store.TenantOfPlayer(id)
		if err != nil {
			writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "player not found", nil)
			return
		}
		sc := s.d.Store.For(tenant)
		p, err := sc.GetPlayer(id)
		if err != nil {
			writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "player not found", nil)
			return
		}
		tok := bearerToken(r.Header.Get("Authorization"))
		if tok == "" {
			writeAPIError(w, http.StatusUnauthorized, "UNAUTHORIZED", "missing player token", nil)
			return
		}
		// Пустой pull_token у плеера трактуем как «доступ закрыт» (не совпадёт ни
		// с чем): токен обязан быть выдан провижинингом.
		if p.PullToken == "" || !ctEq(tok, p.PullToken) {
			writeAPIError(w, http.StatusForbidden, "FORBIDDEN", "player token mismatch", nil)
			return
		}
		next.ServeHTTP(w, withScope(r, sc))
	})
}

// requireAdmin — жёсткий админский гейт (spec_7.9 §4.1): токен обязателен на
// любой метод, включая GET. Для эндпоинтов, отдающих секреты (/provision,
// /rotate-token) — иначе их GET читался бы без токена (requireToken пускает GET).
// Пустой --api-token → открыто (dev), как и остальной админский API.
func (s *server) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.d.APIToken == "" {
			next.ServeHTTP(w, r)
			return
		}
		if !ctEq(bearerToken(r.Header.Get("Authorization")), s.d.APIToken) {
			writeAPIError(w, http.StatusUnauthorized, "UNAUTHORIZED", "admin token required", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireMediaAuth — гейт файл-сервера /media/* (spec_7.9 §3.3, spec_18 §7.4).
//
// ⚠️ Здесь была межклиентская дыра, и её стоит помнить. Прежняя версия
// принимала pull-токен ЛЮБОГО плеера парка; в комментарии это было записано
// прямым текстом: «свой среди парка» — медиа не секретны per-player. Для
// одноклиентского хаба это было верно. С появлением клиентов это стало чтением
// чужого: экран клиента B, зная путь, скачивал креатив клиента A. Путь
// неугадываем, но он не секрет — он едет в плане и виден в админке.
//
// Теперь предъявитель обязан принадлежать тому же клиенту, что и файл:
//
//	media-token   — владелец, доступ ко всему;
//	pull-токен    — только к файлам своего клиента;
//	сессия        — только к файлам своего клиента (превью в админке).
//
// Без --media-token гейт выключен целиком (dev/доверенная сеть).
func (s *server) requireMediaAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.d.MediaToken == "" {
			next.ServeHTTP(w, r)
			return
		}
		// Владельческий токен — сквозной доступ, тенант не проверяется.
		tok := bearerToken(r.Header.Get("Authorization"))
		if tok != "" && ctEq(tok, s.d.MediaToken) {
			next.ServeHTTP(w, r)
			return
		}

		tenant, ok := s.mediaRequester(r, tok)
		if !ok {
			writeAPIError(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid media token", nil)
			return
		}
		// Путь запроса → ассет → его клиент. Не совпало или файла нет — 404, а
		// не 403: чужой объект обязан быть неотличим от несуществующего (§6.4).
		rel := strings.TrimPrefix(r.URL.Path, "/media/")
		owner, err := s.d.Store.TenantOfAssetPath(rel)
		if err != nil || owner != tenant {
			writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "not found", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// mediaRequester определяет клиента, от имени которого пришёл запрос за файлом:
// по pull-токену экрана либо по сессии пользователя.
func (s *server) mediaRequester(r *http.Request, tok string) (string, bool) {
	if tok != "" {
		if id, ok := s.d.Store.PlayerIDByToken(tok); ok {
			tenant, err := s.d.Store.TenantOfPlayer(id)
			return tenant, err == nil
		}
		return "", false
	}
	if s.d.Auth == nil {
		return "", false
	}
	ident, err := s.d.Auth.Resolve(s.sessionToken(r), time.Now())
	if err != nil {
		return "", false
	}
	return ident.User.TenantID, true
}

// ensurePullToken генерирует pull-токен для pull-плеера, если его ещё нет
// (spec_7.9 §3.1). push-плеерам токен не нужен (hub сам к ним ходит).
func ensurePullToken(p *model.Player) {
	if p.Mode == model.PlayerModePull && p.PullToken == "" {
		p.PullToken = genToken()
	}
}
