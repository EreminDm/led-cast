// Команда ledcast-hub — control-plane над парком плееров (spec_6).
// Один бинарь: REST API (реестр, кампании, компиляция, раздача) + admin-SPA.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"ledcasthub/internal/accounts"
	"ledcasthub/internal/api"
	"ledcasthub/internal/auth"
	"ledcasthub/internal/distribute"
	"ledcasthub/internal/hubclock"
	"ledcasthub/internal/licensedclient"
	"ledcasthub/internal/media"
	"ledcasthub/internal/model"
	"ledcasthub/internal/notify"
	"ledcasthub/internal/playerapi"
	"ledcasthub/internal/store"
	"ledcasthub/internal/weatherclient"
)

// version проставляется через -ldflags при сборке; по умолчанию dev.
var version = "dev"

// main инициализирует зависимости (БД, медиатека, distributor, HTTP-сервер),
// запускает фоновые горутины (пинг, суточный ролловер) и ждёт SIGINT/SIGTERM.
func main() {
	// Подкоманда управления учётками (spec_18 §11.4) — разбирается до флагов
	// сервера, у неё собственный набор.
	if len(os.Args) > 1 && os.Args[1] == "user" {
		os.Exit(runUserCLI(os.Args[2:]))
	}

	addr := flag.String("addr", ":9090", "HTTP-адрес прослушивания")
	dbPath := flag.String("db", "hub.db", "путь к SQLite-базе hub")
	mediaDir := flag.String("media", "hub-media", "директория медиатеки креативов")
	ffmpegBin := flag.String("ffmpeg", "ffmpeg", "путь к ffmpeg (медиатека hub)")
	ffprobeBin := flag.String("ffprobe", "ffprobe", "путь к ffprobe (медиатека hub)")
	apiToken := flag.String("api-token", os.Getenv("LEDCAST_HUB_TOKEN"), "bearer-токен для мутирующих /api; пусто = открыто")
	pingEvery := flag.Duration("ping-every", 30*time.Second, "период фонового пинга плееров (0 = выкл)")
	autoSync := flag.Bool("auto-sync", false, "авто-раздача затронутых плееров при изменении кампании (spec_6 §8)")
	dailyReroll := flag.String("daily-rollover", "", "суточная пересборка+раздача парка в HH:MM (пусто = выкл)")
	natsURL := flag.String("nats-url", os.Getenv("LEDCAST_NATS_URL"), "NATS для nudge pull-плеерам (spec_7.3), напр. tls://nats.example.com:4222; пусто = выкл")
	natsCreds := flag.String("nats-creds", os.Getenv("LEDCAST_NATS_CREDS"), "путь к creds-файлу публикатора hub (nkey/JWT)")
	natsToken := flag.String("nats-token", os.Getenv("LEDCAST_NATS_TOKEN"), "токен NATS (альтернатива --nats-creds)")
	pullOffline := flag.Duration("pull-offline-after", 90*time.Second, "pull-плеер offline, если репорт старше (spec_7.8)")
	mediaToken := flag.String("media-token", os.Getenv("LEDCAST_MEDIA_TOKEN"), "bearer для /media (spec_7.9 §3.3); пусто = /media открыт (dev/доверенная сеть)")
	reportMin := flag.Duration("report-min-interval", 5*time.Second, "мин. интервал между репортами одного плеера — rate-cap (spec_7.9 §5)")
	natsPublicURL := flag.String("nats-public-url", "", "публичный URL брокера для конфига плеера в /provision (spec_7.9 §4.1); пусто = значение --nats-url")
	natsCredsDir := flag.String("nats-creds-dir", os.Getenv("LEDCAST_NATS_CREDS_DIR"), "каталог creds-файлов <tenant>.creds для /provision (spec_7.9 §4.1, spec_18 §6.6.2); пусто = не выдаём")
	nudgeDual := flag.Bool("nudge-dual-publish", os.Getenv("LEDCAST_NUDGE_DUAL_PUBLISH") == "1",
		"дублировать nudge в старый subject ledcast.pl.<id> на переходный период (spec_18 §6.6.2)")
	weatherURL := flag.String("weather-url", os.Getenv("WEATHER_URL"), "URL weather-сервиса для температурного виджета (spec_14 §7), напр. http://weather:8090; пусто = фича выключена")
	licensedURL := flag.String("licensed-url", os.Getenv("LICENSED_URL"), "URL лицензионного сервиса (spec_17 §11.2), напр. http://licensed:9091; пусто = лицензирование выключено")
	licensedToken := flag.String("licensed-token", os.Getenv("LICENSED_HUB_TOKEN"), "общий секрет hub → лицензионный сервис (spec_17 §9.3)")
	hubID := flag.String("hub-id", os.Getenv("LEDCAST_HUB_ID"), "имя этого хаба в журнале лицензий; пусто = hostname")
	accountsPoll := flag.Duration("accounts-poll", envDuration("LEDCAST_ACCOUNTS_POLL", time.Minute),
		"период синхронизации учёток с суперадминкой (spec_18 §5.3)")
	secureCookie := flag.Bool("secure-cookie", os.Getenv("LEDCAST_SECURE_COOKIE") != "0",
		"флаг Secure у сессионной куки (spec_18 §7.1); 0 — только для локальной отладки по http")
	flag.Parse()

	// natsPublicURL по умолчанию совпадает с адресом, к которому подключается сам
	// hub — плеер обычно ходит на тот же брокер (может отличаться при NAT/split-DNS).
	if *natsPublicURL == "" {
		*natsPublicURL = *natsURL
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)
	slog.Info("starting ledcast hub", "version", version, "addr", *addr, "db", *dbPath)

	if err := os.MkdirAll(*mediaDir, 0o755); err != nil {
		slog.Error("mkdir media failed", "err", err)
		os.Exit(1)
	}

	db, err := store.Open(*dbPath)
	if err != nil {
		slog.Error("open store failed", "err", err)
		os.Exit(1)
	}
	defer db.Close()

	// Единый источник времени hub (spec_7.1): TZ парка + ручной сдвиг из настроек.
	settings, err := db.GetSettings()
	if err != nil {
		slog.Error("load settings failed", "err", err)
		os.Exit(1)
	}
	clock, err := hubclock.New(settings.TZ, settings.ClockOffsetSec)
	if err != nil {
		slog.Error("init hub clock failed", "err", err, "tz", settings.TZ)
		os.Exit(1)
	}
	if settings.ClockOffsetSec != 0 {
		slog.Warn("hub clock manual offset active", "offsetSec", settings.ClockOffsetSec)
	}
	slog.Info("hub clock", "tz", settings.TZ, "now", clock.Now().Format(time.RFC3339))

	if *apiToken == "" {
		slog.Warn("hub token not set — мутирующие /api открыты (укажите --api-token или LEDCAST_HUB_TOKEN для продакшена)")
	}
	if *mediaToken == "" {
		slog.Warn("media token not set — /media открыт анонимно (укажите --media-token для публичного файл-сервера, spec_7.9 §3.3)")
	} else {
		slog.Info("media auth enabled — /media требует media-token или pull-токен плеера")
	}

	lib := media.New(media.Config{FFmpeg: *ffmpegBin, FFprobe: *ffprobeBin, MediaDir: *mediaDir})
	dist := distribute.New(*mediaDir, logger)

	// Nudge-слой (spec_7.3): при заданном --nats-url публикует
	// ledcast.<tenant>.pl.<id>
	// pull-плеерам; пусто → no-op (HTTP-поллинг 7.4 продолжает работать).
	notifier, err := notify.New(
		notify.Config{URL: *natsURL, Creds: *natsCreds, Token: *natsToken, DualPublish: *nudgeDual},
		api.NewPlanNudgeSource(db, clock), logger)
	if err != nil {
		slog.Error("connect nats failed", "err", err, "url", *natsURL)
		os.Exit(1)
	}
	defer notifier.Close()
	if *natsURL != "" {
		slog.Info("nudge layer enabled (NATS)", "url", *natsURL)
	} else {
		slog.Info("nudge layer disabled (no --nats-url) — HTTP polling only")
	}

	handler := api.Router(api.Deps{
		Version:       version,
		Store:         db,
		Media:         lib,
		Distributor:   dist,
		Clock:         clock,
		Notifier:      notifier,
		MediaDir:      *mediaDir,
		APIToken:      *apiToken,
		MediaToken:    *mediaToken,
		AutoSync:      *autoSync,
		PullOffline:   *pullOffline,
		ReportMin:     *reportMin,
		NATSPublicURL: *natsPublicURL,
		NATSCredsDir:  *natsCredsDir,
		Weather:       weatherclient.New(*weatherURL),
		Licensed:      licensedclient.New(*licensedURL, *licensedToken, hubName(*hubID)),
		Auth:          auth.New(db),
		SecureCookie:  *secureCookie,
	})

	srv := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if *pingEvery > 0 {
		go pingLoop(ctx, db, *pingEvery, *pullOffline)
	}
	// Синхронизация учёток и состояния клиентов с суперадминкой (spec_18 §5.3).
	// Без LICENSED_URL просто не запускается: учётки тогда только из CLI.
	go (&accounts.Worker{
		Store:    db,
		Client:   licensedclient.New(*licensedURL, *licensedToken, hubName(*hubID)),
		MediaDir: *mediaDir,
		Every:    *accountsPoll,
		Log:      logger,
	}).Run(ctx)
	if *dailyReroll != "" {
		go dailyRolloverLoop(ctx, db, dist, notifier, clock, *dailyReroll)
	}

	go func() {
		slog.Info("http listening", "addr", *addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("http server failed", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("graceful shutdown failed", "err", err)
		os.Exit(1)
	}
	slog.Info("stopped")
}

// dailyRolloverLoop раз в сутки в HH:MM (по времени hub, spec_7.1) пересобирает и
// раздаёт весь push-парк на новый день (spec_6 §8) и шлёт nudge pull-парку —
// окно [сегодня..+7] сдвинулось (spec_7.3 §5).
func dailyRolloverLoop(ctx context.Context, db *store.Store, dist *distribute.Distributor, notifier notify.Notifier, clock *hubclock.Clock, hhmm string) {
	var h, m int
	if _, err := fmt.Sscanf(hhmm, "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		slog.Warn("invalid daily-rollover time", "value", hhmm)
		return
	}
	for {
		now := clock.Now()
		next := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, clock.Location())
		if !next.After(now) {
			next = next.Add(24 * time.Hour)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
			date := clock.Today()
			slog.Info("daily rollover: syncing fleet", "date", date)
			// Суточный ролловер — операция ВЛАДЕЛЬЦА, поэтому обходит клиентов
			// явным циклом (spec_18 §6.6.1). Раньше это были два вызова по
			// всему парку разом; теперь границы клиентов видны в коде.
			tenants, err := db.ListTenants()
			if err != nil {
				slog.Warn("daily rollover: list tenants failed", "err", err)
				continue
			}
			for _, t := range tenants {
				if t.Status != model.TenantActive {
					continue
				}
				dist.SyncAll(ctx, db.For(t.ID), date)
				notifier.NudgeTenant(t.ID, notify.ReasonRollover)
			}
		}
	}
}

// pingLoop раз в интервал обновляет статус online/offline всех плееров реестра.
// push-плееры пингуются по baseURL; pull-плееры (spec_7.8) — по свежести
// последнего репорта (пинг для них недоступен): молчание дольше offlineAfter →
// offline.
func pingLoop(ctx context.Context, db *store.Store, every, offlineAfter time.Duration) {
	sweep := func() {
		// Пинг — фоновая работа владельца по всему парку: обходим клиентов и
		// работаем в границах каждого (spec_18 §6.2).
		tenants, err := db.ListTenants()
		if err != nil {
			slog.Warn("ping sweep: list tenants failed", "err", err)
			return
		}
		var players []model.Player
		scopeOf := map[string]*store.Scoped{}
		for _, t := range tenants {
			if t.Status != model.TenantActive {
				continue
			}
			sc := db.For(t.ID)
			list, err := sc.ListPlayers()
			if err != nil {
				slog.Warn("ping sweep: list players failed", "tenant", t.ID, "err", err)
				continue
			}
			for _, p := range list {
				scopeOf[p.ID] = sc
			}
			players = append(players, list...)
		}
		for _, p := range players {
			sc := scopeOf[p.ID]
			if p.Mode == model.PlayerModePull {
				// Онлайн по свежести репорта: устарел → offline (lastSeen сохраняем).
				if rt, ok, err := sc.GetRuntime(p.ID); err == nil && ok {
					if time.Since(rt.ReportedAt) > offlineAfter && p.Status != model.PlayerOffline {
						reported := rt.ReportedAt
						if err := sc.SetPlayerStatus(p.ID, model.PlayerOffline, &reported); err != nil {
							slog.Warn("ping sweep: set pull offline failed", "player", p.ID, "err", err)
						}
					}
				}
				continue
			}
			if p.BaseURL == "" {
				continue
			}
			status := model.PlayerOnline
			var seen *time.Time
			if err := playerapi.New(p.BaseURL, p.APIToken).Ping(ctx); err != nil {
				status = model.PlayerOffline
			} else {
				now := time.Now().UTC()
				seen = &now
			}
			if err := sc.SetPlayerStatus(p.ID, status, seen); err != nil {
				slog.Warn("ping sweep: set status failed", "player", p.ID, "err", err)
			}
		}
	}
	sweep()
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sweep()
		}
	}
}

// hubName — имя хаба для журнала лицензий (spec_17 §7.1). Пусто → hostname:
// пометка нужна, только когда хабов станет несколько, и до тех пор она должна
// заполняться сама, не требуя ещё одной обязательной переменной окружения.
func hubName(explicit string) string {
	if explicit != "" {
		return explicit
	}
	host, err := os.Hostname()
	if err != nil || host == "" {
		return "hub"
	}
	return host
}

// envDuration читает длительность из окружения; пусто или мусор → значение по
// умолчанию. Отдельная функция, потому что flag.Duration не умеет env напрямую.
func envDuration(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}
