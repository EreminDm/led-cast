package api

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"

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
		p, err := s.d.Store.GetPlayer(id)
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
		next.ServeHTTP(w, r)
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

// requireMediaAuth — гейт файл-сервера /media/* (spec_7.9 §3.3). Активен только
// когда задан --media-token: тогда bearer обязан быть либо media-token, либо
// валидным pull-токеном любого плеера парка («свой среди парка» — медиа не
// секретны per-player). Анонимный доступ → 401. Без --media-token — открыт
// (dev/доверенная сеть; превью admin грузятся <img>-тегами без заголовков).
func (s *server) requireMediaAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.d.MediaToken == "" {
			next.ServeHTTP(w, r)
			return
		}
		tok := bearerToken(r.Header.Get("Authorization"))
		if tok == "" {
			writeAPIError(w, http.StatusUnauthorized, "UNAUTHORIZED", "missing media token", nil)
			return
		}
		if ctEq(tok, s.d.MediaToken) {
			next.ServeHTTP(w, r)
			return
		}
		if _, ok := s.d.Store.PlayerIDByToken(tok); ok {
			next.ServeHTTP(w, r)
			return
		}
		writeAPIError(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid media token", nil)
	})
}

// ensurePullToken генерирует pull-токен для pull-плеера, если его ещё нет
// (spec_7.9 §3.1). push-плеерам токен не нужен (hub сам к ним ходит).
func ensurePullToken(p *model.Player) {
	if p.Mode == model.PlayerModePull && p.PullToken == "" {
		p.PullToken = genToken()
	}
}
