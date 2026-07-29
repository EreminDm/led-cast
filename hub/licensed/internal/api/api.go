// Package api — HTTP-слой лицензионного сервиса (spec_17 §11.1).
//
// Два раздела с принципиально разными гейтами:
//
//	/v1/*  — машинный путь, только для hub, гейт LICENSED_HUB_TOKEN;
//	/*     — UI владельца, гейт сессии (§9.2, задача T17.7).
//
// Знание LICENSED_HUB_TOKEN не даёт ничего, кроме права пересылать хартбиты:
// UI-маршруты для него закрыты.
package api

import (
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"ledcastlicensed/internal/auth"
	"ledcastlicensed/internal/conflict"
	"ledcastlicensed/internal/lease"
	"ledcastlicensed/internal/licensekey"
	"ledcastlicensed/internal/store"
	"ledcastlicensed/internal/web"
)

// Deps — зависимости роутера.
type Deps struct {
	Store    *store.Store
	Signer   *lease.Signer
	Conflict conflict.Config
	HubToken string // общий секрет hub → сервис; пусто = машинный путь открыт (только dev)
	Auth     *auth.Service
	Web      *web.Renderer
	// Secure выключает флаг Secure у куки для локальной отладки по http.
	// В проде обязан быть true — иначе сессия поедет открытым текстом.
	Secure  bool
	Log     *slog.Logger
	Version string
}

type server struct {
	Deps
}

// Router собирает дерево маршрутов.
//
// Два раздела с принципиально разными гейтами: /v1 — машинный путь для hub под
// общим секретом, всё остальное — панель владельца под сессией. Знание
// LICENSED_HUB_TOKEN не открывает панель, и наоборот.
func Router(d Deps) (http.Handler, error) {
	if d.Log == nil {
		d.Log = slog.Default()
	}
	d.Conflict = d.Conflict.WithDefaults()
	s := &server{Deps: d}

	static, err := web.StaticHandler()
	if err != nil {
		return nil, err
	}

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)

	// Машинный путь: без web-заголовков и без сессии.
	r.Route("/v1", func(v1 chi.Router) {
		v1.Get("/health", s.health)
		v1.Group(func(g chi.Router) {
			g.Use(s.requireHubToken)
			g.Post("/heartbeat", s.heartbeat)
			// Синхронизация учёток и состояния клиентов (spec_18 §5.3).
			// Тот же машинный путь и тот же секрет: входящего пути в контур
			// суперадминки не появляется.
			g.Post("/accounts/sync", s.accountsSync)
			// Гашение билета на просмотр контура (spec_18 §10). Тем же
			// направлением: хаб спрашивает, сервис отвечает.
			g.Post("/owner-view/redeem", s.redeemOwnerView)
		})
	})

	// Панель.
	r.Group(func(ui chi.Router) {
		ui.Use(web.SecurityHeaders)

		ui.Handle("/static/*", http.StripPrefix("/static/", static))

		ui.Get("/login", s.showLogin)
		ui.Post("/login", s.doLogin)
		ui.Get("/recover", s.showRecover)
		ui.Post("/recover", s.doRecover)

		ui.Group(func(in chi.Router) {
			in.Use(s.requireSession)
			in.Use(s.requireCSRF)

			in.Get("/", s.showLicenses)
			in.Get("/conflicts", s.showConflicts)
			in.Get("/events", s.showEvents)

			in.Get("/clients", s.showClients)
			in.Post("/clients", s.addClient)

			// Доступ клиентов в хаб (spec_18 §9.1, §9.3, §9.6). Каждое
			// действие требует повторного подтверждения владельца (§9.2).
			in.Get("/client/{id}", s.showClient)
			in.Post("/client/{id}/accounts", s.addHubAccount)
			in.Post("/client/{id}/accounts/{uid}/{action}", s.hubAccountAction)
			in.Post("/client/{id}/delete", s.deleteTenant)
			in.Post("/client/{id}/view", s.openOwnerView)

			in.Get("/mint", s.showMint)
			in.Post("/mint", s.doMint)

			in.Get("/license/{key}", s.showLicense)
			in.Post("/license/{key}/{action}", s.licenseAction)

			in.Post("/logout", s.doLogout)
		})
	})
	return r, nil
}

// --- Гейт машинного пути ---

func (s *server) requireHubToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.HubToken == "" {
			next.ServeHTTP(w, r) // dev-режим: секрет не задан
			return
		}
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(got), []byte(s.HubToken)) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "UNAUTHORIZED"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// --- /v1/health ---

func (s *server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"version":   s.Version,
		"now":       time.Now().UTC().Format(time.RFC3339),
		"publicKey": s.Signer.PublicKeyBase64(),
	})
}

// --- /v1/heartbeat ---

type heartbeatRequest struct {
	LicenseKey   string `json:"licenseKey"`
	PlayerID     string `json:"playerId"`
	InstanceID   string `json:"instanceId"`
	Nonce        string `json:"nonce"`
	AgentVersion string `json:"agentVersion"`
	PlayerNow    string `json:"playerNow"`
	// Проставляются хабом при ретрансляции.
	HubID string `json:"hubId"`
	IP    string `json:"ip"`
}

type heartbeatResponse struct {
	Verdict    string          `json:"verdict"`
	Lease      json.RawMessage `json:"lease,omitempty"`
	LeaseSig   string          `json:"leaseSig,omitempty"`
	RenewAfter string          `json:"renewAfter,omitempty"`
	// Enforcement дублируется наружу и при отказе: плееру нужно знать, гасить
	// экран или только замораживать план (§8).
	Enforcement string `json:"enforcement,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Message     string `json:"message,omitempty"`
}

func (s *server) heartbeat(w http.ResponseWriter, r *http.Request) {
	var req heartbeatRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "BAD_REQUEST"})
		return
	}
	if req.PlayerID == "" || req.InstanceID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "MISSING_FIELDS"})
		return
	}

	// Ключ нормализуется здесь, а не в детекторе: детектор работает с
	// каноническим видом и не должен знать про опечатки и регистр.
	key, err := licensekey.Normalize(req.LicenseKey)
	if err != nil {
		writeJSON(w, http.StatusOK, heartbeatResponse{
			Verdict: conflict.VerdictUnknownKey,
			Reason:  "bad_key_format",
			Message: "Лицензионный ключ введён с ошибкой.",
		})
		return
	}

	ip := req.IP
	if ip == "" {
		ip = clientIP(r)
	}

	now := time.Now().UTC()
	dec, err := conflict.Evaluate(s.Store, s.Conflict, conflict.Request{
		LicenseKey: key, PlayerID: req.PlayerID, InstanceID: req.InstanceID,
		HubID: req.HubID, AgentVersion: req.AgentVersion, IP: ip,
	}, now)
	if err != nil {
		s.Log.Error("licensed: оценка хартбита", "err", err, "key", licensekey.Tail(key), "player", req.PlayerID)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "INTERNAL"})
		return
	}

	if !dec.Allow {
		s.Log.Info("licensed: отказ", "verdict", dec.Verdict,
			"key", licensekey.Tail(key), "player", req.PlayerID, "instance", req.InstanceID)
		writeJSON(w, http.StatusOK, heartbeatResponse{
			Verdict: dec.Verdict, Reason: dec.Verdict,
			Message: dec.Message, Enforcement: dec.Enforcement,
		})
		return
	}

	sg, _, err := s.Signer.Issue(key, req.PlayerID, dec.Enforcement, req.Nonce, now, s.Conflict.LeaseTTL)
	if err != nil {
		s.Log.Error("licensed: подпись аренды", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "INTERNAL"})
		return
	}
	writeJSON(w, http.StatusOK, heartbeatResponse{
		Verdict:     conflict.VerdictOK,
		Lease:       sg.Raw,
		LeaseSig:    sg.Sig,
		RenewAfter:  now.Add(s.Conflict.RenewAfter).Format(time.RFC3339),
		Enforcement: dec.Enforcement,
	})
}

// --- Вспомогательное ---

// clientIP берёт адрес из X-Forwarded-For, доверяя ТОЛЬКО последнему звену.
//
// Заголовок дописывается каждым прокси по пути, и всё, что левее последнего
// элемента, прислал клиент — доверять этому нельзя: иначе подделкой заголовка
// обходится любой учёт по адресу.
func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[len(parts)-1])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
