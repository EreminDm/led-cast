// Команда ledcast-licensed — лицензионный сервис и суперадминка владельца
// (spec_17).
//
// Отдельный сервис, а не модуль hub: компрометация или модификация hub не даёт
// возможности чеканить лицензии, потому что приватный ключ подписи (§10) живёт
// в томе, к которому у hub нет доступа. Наружу портов не публикует — единственная
// точка входа Caddy (§9.3).
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"ledcastlicensed/internal/api"
	"ledcastlicensed/internal/auth"
	"ledcastlicensed/internal/conflict"
	"ledcastlicensed/internal/lease"
	"ledcastlicensed/internal/store"
	"ledcastlicensed/internal/web"
)

// version проставляется через -ldflags при сборке.
var version = "dev"

func main() {
	// Админские подкоманды (выпуск ключей, отзыв) обрабатываются до разбора
	// флагов сервиса и завершают процесс сами.
	if runAdmin(os.Args[1:]) {
		return
	}

	addr := flag.String("addr", ":9091", "HTTP-адрес прослушивания")
	dbPath := flag.String("db", "licensed.db", "путь к SQLite-базе лицензий")
	keyPath := flag.String("lease-key", "lease-key.ed25519", "путь к приватному ключу подписи аренд (§10)")
	hubToken := flag.String("hub-token", os.Getenv("LICENSED_HUB_TOKEN"),
		"общий секрет hub → сервис для /v1/heartbeat; пусто = машинный путь открыт (только dev)")
	activeWindow := flag.Duration("active-window", conflict.DefaultActiveWindow,
		"окно активности инстанса: молчит дольше — считается мёртвым (§6.2)")
	leaseTTL := flag.Duration("lease-ttl", conflict.DefaultLeaseTTL,
		"срок аренды — офлайн-запас экрана (§6.2)")
	renewAfter := flag.Duration("renew-after", conflict.DefaultRenewAfter,
		"через сколько плееру советуют обновить аренду")
	secureCookie := flag.Bool("secure-cookie", envBool("LICENSED_SECURE_COOKIE", true),
		"флаг Secure у сессионной куки; false ТОЛЬКО для отладки по http")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	signer, created, err := lease.LoadOrCreate(*keyPath)
	if err != nil {
		logger.Error("ключ подписи аренд", "err", err, "path", *keyPath)
		os.Exit(1)
	}
	if created {
		// Первый старт: ключа не было, он только что создан. Это единственный
		// момент, когда стоит крикнуть про бэкап — потеря файла означает, что
		// ни один экран в мире больше не получит аренду (§10).
		logger.Warn("создан НОВЫЙ ключ подписи аренд — сделайте офлайн-бэкап",
			"path", *keyPath)
	}
	// Публичный ключ печатается всегда: он не секрет, а вшивать его в плеер
	// (-ldflags -X) приходится при каждой сборке.
	logger.Info("публичный ключ аренд (для сборки плеера)", "publicKey", signer.PublicKeyBase64())

	st, err := store.Open(*dbPath)
	if err != nil {
		logger.Error("открытие базы", "err", err, "path", *dbPath)
		os.Exit(1)
	}
	defer st.Close()

	if *hubToken == "" {
		logger.Warn("LICENSED_HUB_TOKEN не задан — /v1/heartbeat открыт; не для прода")
	}

	renderer, err := web.New()
	if err != nil {
		logger.Error("шаблоны", "err", err)
		os.Exit(1)
	}

	if ok, err := st.HasCredentials(); err != nil {
		logger.Error("проверка учётных данных", "err", err)
		os.Exit(1)
	} else if !ok {
		// Панель поднимается, но войти в неё нельзя. Это лучше, чем не
		// подниматься вовсе: машинный путь /v1/heartbeat обязан работать и до
		// того, как владелец настроил себе вход, — иначе первая же установка
		// сервиса погасила бы обновления на всех экранах.
		logger.Warn("вход в суперадминку НЕ НАСТРОЕН — выполните: ledcast-licensed init -db " + *dbPath)
	}

	handler, err := api.Router(api.Deps{
		Store:  st,
		Signer: signer,
		Conflict: conflict.Config{
			ActiveWindow: *activeWindow,
			LeaseTTL:     *leaseTTL,
			RenewAfter:   *renewAfter,
		},
		HubToken: *hubToken,
		Auth:     auth.New(st),
		Web:      renderer,
		Secure:   *secureCookie,
		Log:      logger,
		Version:  version,
	})
	if err != nil {
		logger.Error("роутер", "err", err)
		os.Exit(1)
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		logger.Info("licensed запущен", "addr", *addr, "db", *dbPath,
			"leaseTTL", *leaseTTL, "activeWindow", *activeWindow, "version", version)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http", "err", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		logger.Error("остановка", "err", err)
	}
	logger.Info("licensed остановлен")
}

// envBool читает булеву настройку из окружения — так её задаёт docker-compose,
// которому переопределять весь CMD ради одного флага неудобно.
//
// Значение разбирается строго: непонятная строка НЕ трактуется как «выключено».
// Ошибиться здесь опаснее обычного — молча выключенный Secure у сессионной куки
// не проявляется никак, кроме того, что кука поедет по открытому HTTP.
func envBool(name string, def bool) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "":
		return def
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		// До создания логгера ещё далеко (флаги разбираются раньше), поэтому
		// пишем прямо в stderr и остаёмся на безопасном умолчании.
		os.Stderr.WriteString("licensed: непонятное значение " + name + " — беру умолчание\n")
		return def
	}
}
