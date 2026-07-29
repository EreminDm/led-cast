// Команда ledcast — backend LED-плеера (§9).
// Один бинарь: REST API, WebSocket-хаб, статика renderer'а.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // встроенная IANA-база TZ: LoadLocation работает и на Windows (нет системной zoneinfo)

	"ledcast/internal/api"
	"ledcast/internal/dayrotation"
	"ledcast/internal/hubagent"
	"ledcast/internal/hubreport"
	"ledcast/internal/ingest"
	"ledcast/internal/licenseagent"
	"ledcast/internal/licenselease"
	"ledcast/internal/mediasync"
	"ledcast/internal/model"
	"ledcast/internal/player"
	"ledcast/internal/scheduler"
	"ledcast/internal/screen"
	"ledcast/internal/state"
	"ledcast/internal/store"
	"ledcast/internal/transfer"
	"ledcast/internal/ws"
)

// version проставляется через -ldflags при сборке; по умолчанию dev.
var version = "dev"

func main() {
	addr := flag.String("addr", ":8080", "HTTP-адрес прослушивания")
	dbPath := flag.String("db", "ledcast.db", "путь к SQLite-базе")
	mediaDir := flag.String("media", "media", "директория библиотеки ассетов")
	ffmpegBin := flag.String("ffmpeg", "ffmpeg", "путь к ffmpeg")
	ffprobeBin := flag.String("ffprobe", "ffprobe", "путь к ffprobe")
	tick := flag.Duration("tick", 10*time.Second, "период тика планировщика")
	nightReload := flag.String("night-reload", "", "ежедневная перезагрузка зон в HH:MM (пусто = выкл)")
	apiToken := flag.String("api-token", os.Getenv("LEDCAST_API_TOKEN"), "bearer-токен для мутирующих /api (spec_2 §6); пусто = открыто")
	maxTransferBytes := flag.Int64("max-transfer-bytes", 2<<30, "лимит размера одной удалённой передачи (spec_3)")
	maxTransfers := flag.Int("max-transfers", 3, "лимит одновременных удалённых передач (spec_3)")
	transferConcurrency := flag.Int("transfer-concurrency", 4, "параллельных чанков при pull-загрузке (spec_3)")
	transferAllowPrivate := flag.Bool("transfer-allow-private", false, "разрешить pull с приватных/loopback адресов (доверенная LAN)")
	playerConfig := flag.String("player-config", "", "путь к player.json {id,name} (spec_5); по умолчанию рядом с БД")
	playerID := flag.String("player-id", "", "id плеера (override player.json/env; spec_5)")
	playerName := flag.String("player-name", "", "имя плеера (override player.json/env; spec_5)")
	analyticsRetention := flag.Duration("analytics-retention", 720*time.Hour, "ретенция аналитики (spec_5); старше — авточистка")
	analyticsShotWidth := flag.Int("analytics-shot-width", 640, "ширина скриншота аналитики, px (даунскейл; spec_5)")
	analyticsSampleEveryN := flag.Int("analytics-sample-every-n", 1, "снимать скриншоты для каждого N-го показа (spec_5); событие пишется всегда")
	hubURL := flag.String("hub-url", os.Getenv("LEDCAST_HUB_URL"), "база hub для pull-раздачи (spec_7.4), напр. https://hub.example.com; пусто = агент выключен")
	hubToken := flag.String("hub-token", os.Getenv("LEDCAST_HUB_TOKEN"), "bearer-токен к hub (/api/... и /media/)")
	licenseKey := flag.String("license-key", os.Getenv("LEDCAST_LICENSE_KEY"), "лицензионный ключ экрана (spec_17); пусто = лицензирование выключено")
	licensePoll := flag.Duration("license-poll", 5*time.Minute, "период лицензионного хартбита (spec_17 §6.2); влияет на скорость обнаружения конфликта и реакции на отзыв")
	hubNATSURL := flag.String("hub-nats-url", os.Getenv("LEDCAST_HUB_NATS_URL"), "NATS для nudge (spec_7.3), напр. tls://nats.example.com:4222; пусто = только поллинг")
	hubNATSCreds := flag.String("hub-nats-creds", os.Getenv("LEDCAST_HUB_NATS_CREDS"), "creds-файл (nkey/JWT) плеера для NATS")
	hubNATSSubject := flag.String("hub-nats-subject", os.Getenv("LEDCAST_HUB_NATS_SUBJECT"),
		"subject nudge из провижн-бандла (spec_18 §6.6.2); пусто = старая схема ledcast.pl.<id>")
	hubPoll := flag.Duration("hub-poll", 60*time.Second, "период HTTP-поллинга плана hub (spec_7.4)")
	hubTimePoll := flag.Duration("hub-time-poll", 5*time.Minute, "период поллинга /api/time hub (spec_7.4)")
	hubAdZone := flag.String("hub-ad-zone", "", "id рекламной зоны для pull-ротации (spec_7.6); пусто = авто по kind==ad")
	hubReportEvery := flag.Duration("hub-report-every", 30*time.Second, "период heartbeat-репорта в hub (spec_7.7)")
	hubSweep := flag.Duration("hub-sweep", 5*time.Minute, "период страхующего sweep media-sync: докачка дрейфа/удалённых с диска файлов + ретеншн-GC (spec_7.5)")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	slog.Info("starting ledcast backend", "version", version, "addr", *addr, "db", *dbPath, "media", *mediaDir)

	// Хранилище (SQLite) + миграции + seed (M2).
	db, err := store.Open(*dbPath)
	if err != nil {
		slog.Error("open store failed", "err", err)
		os.Exit(1)
	}
	defer db.Close()
	if err := db.Seed(*mediaDir); err != nil {
		slog.Error("seed failed", "err", err)
		os.Exit(1)
	}

	// Источник истины + WS-хаб.
	st, err := state.New(db)
	if err != nil {
		slog.Error("init state failed", "err", err)
		os.Exit(1)
	}
	hub := ws.NewHub(st, logger)

	// Ingest-пайплайн (§7). ffmpeg/ffprobe — из флагов/PATH.
	ing := ingest.New(ingest.Config{
		FFmpeg:   *ffmpegBin,
		FFprobe:  *ffprobeBin,
		MediaDir: *mediaDir,
	})

	if *apiToken == "" {
		slog.Warn("api token not set — мутирующие /api открыты (укажите --api-token или LEDCAST_API_TOKEN для продакшена)")
	}

	// Менеджер торрент-подобных передач медиа (spec_3). onAsset уведомляет
	// media-sync (spec_7.5) о готовности докачки (nil-safe до создания агента).
	var syncer *mediasync.Syncer
	transfers := transfer.New(transfer.Config{
		MediaDir:     *mediaDir,
		MaxBytes:     *maxTransferBytes,
		MaxActive:    *maxTransfers,
		Concurrency:  *transferConcurrency,
		AllowPrivate: *transferAllowPrivate,
	}, db, ing, logger, func(a model.Asset) {
		if syncer != nil {
			syncer.OnAssetReady(a)
		}
	})

	// Идентичность плеера (spec_5 §4). Дефолтный конфиг — player.json рядом с БД.
	cfgPath := *playerConfig
	if cfgPath == "" {
		cfgPath = filepath.Join(filepath.Dir(*dbPath), "player.json")
	}
	ident := player.Resolve(cfgPath, *playerID, *playerName)
	slog.Info("player identity", "id", ident.ID, "name", ident.Name)

	// Hub-agent (spec_7.4) создаём до роутера, чтобы отдать renderer'у время hub
	// для info-часов (/api/clock, §13.6). Остальная проводка агента (media-sync,
	// day-scheduler, reporter) — ниже, после старта сервера.
	var agent *hubagent.Agent
	if *hubURL != "" {
		agent = hubagent.New(hubagent.Config{
			HubURL:      *hubURL,
			HubToken:    *hubToken,
			NATSURL:     *hubNATSURL,
			NATSCreds:   *hubNATSCreds,
			NATSSubject: *hubNATSSubject,
			PlayerID:    ident.ID,
			Version:     version,
			Poll:        *hubPoll,
			TimePoll:    *hubTimePoll,
		}, db, transfers, logger)
	}
	// Типизированный nil *Agent нельзя класть в интерфейс напрямую (стал бы non-nil).
	var hubClock api.HubClock
	if agent != nil {
		hubClock = agent
	}
	// Источник недельного плана для /api/plan/week (spec_10) — тот же агент.
	var planSrc api.PlanSource
	if agent != nil {
		planSrc = agent
	}
	// Источник t° для температурного виджета (spec_14 §7) — тот же агент.
	var weatherSrc api.WeatherSource
	if agent != nil {
		weatherSrc = agent
	}
	// Media-sync (spec_7.5) создаём до роутера — /api/plan/sync (spec_10) дёргает его
	// «синхронизировать сейчас». Потребители OnPlan подключаются ниже, после сервера.
	if *hubURL != "" {
		syncer = mediasync.New(mediasync.Config{
			Store: db, Transfers: transfers, HubURL: *hubURL, HubToken: *hubToken, MediaDir: *mediaDir,
			Sweep: *hubSweep, Logger: logger,
		})
	}
	var mediaSyncer api.MediaSyncer
	if syncer != nil {
		mediaSyncer = syncer
	}

	handler := api.Router(api.Deps{
		Version:               version,
		Store:                 db,
		State:                 st,
		Hub:                   hub,
		Ingest:                ing,
		Transfers:             transfers,
		Player:                ident,
		MediaDir:              *mediaDir,
		APIToken:              *apiToken,
		HubClock:              hubClock,
		Plan:                  planSrc,
		Syncer:                mediaSyncer,
		Weather:               weatherSrc,
		AnalyticsShotWidth:    *analyticsShotWidth,
		AnalyticsSampleEveryN: *analyticsSampleEveryN,
	})

	// Планировщик (dayparting, §8). Базовая композиция = текущая активная.
	sched := scheduler.New(db, st, hub, logger, scheduler.Config{
		Base:     st.CompositionID(),
		Interval: *tick,
	})

	srv := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	// Грейсфул-шатдаун по SIGINT/SIGTERM.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go sched.Run(ctx)

	// Поднять менеджер передач: возобновить незавершённые pull-загрузки (spec_3).
	transfers.Start(ctx)

	// Hub-agent (spec_7.4): pull-раздача плана от hub. Агент уже создан выше (до
	// роутера — для /api/clock); здесь подключаем потребителей OnPlan: media-sync
	// (7.5), day-scheduler (7.6), reporter (7.7). Всё это — только при --hub-url.
	if *hubURL != "" {
		// Media-sync (spec_7.5) уже создан до роутера; подключаем потребителей OnPlan:
		// докачка медиа по плану и удержание окна [сегодня..+7].
		agent.OnPlan(syncer.OnPlan)
		go syncer.Run(ctx)

		// Экран (spec_8): по плану строит композицию из разрешения+блоков, заданных
		// на hub, и рассылает рендереру. Применяет только при смене конфигурации.
		agent.OnPlan(screen.New(db, st, hub, logger).OnPlan)

		// Day-scheduler (spec_7.6): по времени hub ставит плейлист текущего дня в
		// ad-зону с гейтом готовности медиа; ротация на суточной границе hub.
		scheduler := dayrotation.New(dayrotation.Config{
			Plan:   agent,
			Media:  syncer,
			Act:    dayrotation.NewLiveActivator(db, st, hub, *hubAdZone, logger),
			Logger: logger,
		})
		syncer.OnReady(scheduler.Notify) // готовность медиа → переоценка дня
		go scheduler.Run(ctx)

		// Лицензионный агент (spec_17 §11.3) — до репортера: его состояние
		// едет в отчёт отдельным блоком. Ключ не задан или в бинарь не вшиты
		// доверенные ключи подписи ⇒ nil, и парк работает как до spec_17.
		lic := newLicenseAgent(*hubURL, *hubToken, ident.ID, *licenseKey, *licensePoll, db, logger)
		var licSrc hubreport.LicenseSource
		if lic != nil {
			licSrc = licenseReportSource{lic, *licenseKey}
		}

		// Репортер (spec_7.7): исходящий снапшот в hub — ack применённой ревизии,
		// heartbeat, что играет и готовность медиа (питает дашборд hub, 7.8).
		reporter := hubreport.New(hubreport.Config{
			HubURL:   *hubURL,
			HubToken: *hubToken,
			PlayerID: ident.ID,
			Every:    *hubReportEvery,
			Plan:     agent,
			Media:    syncer,
			Play:     scheduler,
			Health:   hubreport.NewStoreHealth(db, *mediaDir),
			License:  licSrc,
			Logger:   logger,
		})
		agent.OnPlan(func(hubagent.Plan) { reporter.Notify() }) // ack по применению плана
		syncer.OnReady(reporter.Notify)                         // готовность медиа изменилась
		scheduler.OnChange(reporter.Notify)                     // сменился день/плейлист
		go reporter.Run(ctx)

		if lic != nil {
			runLicenseAgent(ctx, lic, hub, reporter, ident.ID, *licenseKey)
			slog.Info("license-agent enabled", "instance", lic.InstanceID())
		}

		slog.Info("hub-agent enabled", "hub", *hubURL, "player", ident.ID, "nats", *hubNATSURL != "")
		go agent.Run(ctx)
	}

	// Ретенция аналитики (spec_5 §8): чистка событий и файлов скриншотов.
	go analyticsRetentionLoop(ctx, db, *mediaDir, *analyticsRetention)

	// Ночная управляемая перезагрузка зон (§12): борьба с возможными утечками за сутки.
	if *nightReload != "" {
		go nightReloadLoop(ctx, hub, st, *nightReload)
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

// analyticsRetentionLoop удаляет события аналитики старше retention и их файлы
// скриншотов — sweep на старте и далее раз в сутки (spec_5 §8).
func analyticsRetentionLoop(ctx context.Context, db *store.Store, mediaDir string, retention time.Duration) {
	sweep := func() {
		ids, err := db.DeleteOlderThan(time.Now().Add(-retention))
		if err != nil {
			slog.Warn("analytics retention sweep failed", "err", err)
			return
		}
		for _, id := range ids {
			os.RemoveAll(filepath.Join(mediaDir, "analytics", id))
		}
		if len(ids) > 0 {
			slog.Info("analytics retention", "purged", len(ids))
		}
	}
	sweep()
	ticker := time.NewTicker(24 * time.Hour)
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

// nightReloadLoop раз в сутки в HH:MM шлёт reloadZone на все зоны активной композиции.
func nightReloadLoop(ctx context.Context, hub *ws.Hub, st *state.State, hhmm string) {
	parts := strings.SplitN(hhmm, ":", 2)
	if len(parts) != 2 {
		slog.Warn("invalid night-reload time", "value", hhmm)
		return
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		slog.Warn("invalid night-reload time", "value", hhmm)
		return
	}
	for {
		now := time.Now()
		next := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, now.Location())
		if !next.After(now) {
			next = next.Add(24 * time.Hour)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
			for _, z := range st.Composition().Zones {
				hub.ReloadZone(z.ID)
			}
			slog.Info("night zone reload triggered", "at", hhmm)
		}
	}
}

// leasePublicKeys — доверенные публичные ключи подписи аренд (spec_17 §10),
// вшиваются при сборке:
//
//	go build -ldflags "-X main.leasePublicKeys=<base64>[,<base64>]"
//
// Два значения через запятую нужны для ротации: парк обновляется не
// одномоментно, и в момент смены ключа обе подписи обязаны приниматься.
// Пусто (обычная dev-сборка) ⇒ проверять нечем, лицензирование выключено.
var leasePublicKeys = ""

// newLicenseAgent создаёт лицензионного агента, если он сконфигурирован.
//
// Возвращает nil, когда лицензирование выключено — это НОРМАЛЬНЫЙ режим для
// dev-сборки и для парка, развёрнутого до spec_17.
func newLicenseAgent(hubURL, hubToken, playerID, licenseKey string, poll time.Duration,
	db *store.Store, logger *slog.Logger) *licenseagent.Agent {
	if licenseKey == "" {
		return nil
	}
	if leasePublicKeys == "" {
		// Ключ задан, а проверить подпись нечем: это ошибка СБОРКИ, а не
		// конфигурации. Молча работать «как будто всё хорошо» нельзя — иначе
		// лицензирование окажется выключенным ровно там, где его включали.
		slog.Warn("license-key задан, но в бинарь не вшиты ключи подписи аренд — лицензирование выключено",
			"подсказка", `соберите с -ldflags "-X main.leasePublicKeys=<base64>"`)
		return nil
	}
	keys, err := licenselease.ParsePublicKeys(leasePublicKeys)
	if err != nil {
		slog.Error("не разобраны вшитые ключи подписи аренд", "err", err)
		return nil
	}
	return licenseagent.New(licenseagent.Config{
		HubURL: hubURL, HubToken: hubToken, PlayerID: playerID,
		LicenseKey: licenseKey, Version: version, TrustedKeys: keys,
		Interval: poll,
	}, db, logger)
}

// runLicenseAgent подписывает потребителей и запускает цикл.
func runLicenseAgent(ctx context.Context, lic *licenseagent.Agent, wsHub *ws.Hub,
	reporter *hubreport.Reporter, playerID, licenseKey string) {
	lic.OnChange(func(st licenseagent.State) {
		// Состояние едет в отчёт: оператор должен увидеть блокировку в админке
		// хаба РАНЬШЕ, чем заметит её по контенту (spec_17 §8.3).
		if reporter != nil {
			reporter.Notify()
		}
		// Режим blackout (§8.2) — уведомление поверх сцены. Рендерер живёт в
		// отдельном контексте (зоны = iframe), поэтому сигнал идёт по
		// существующему WS-каналу, а не через модуль main-фрейма.
		if wsHub != nil {
			wsHub.Broadcast("license", nil, map[string]any{
				"blocked":   st.Blocked(time.Now()),
				"blackout":  st.Enforcement == licenselease.EnforceBlackout,
				"verdict":   st.Verdict,
				"message":   st.Message,
				"keyTail":   licenseKeyTail(licenseKey),
				"playerId":  playerID,
				"expiresAt": st.ExpiresAt.Format(time.RFC3339),
			})
		}
	})
	go lic.Run(ctx)
}

// licenseReportSource переводит состояние агента в блок отчёта.
//
// Адаптер живёт здесь, а не в агенте: иначе агент зависел бы от репортера,
// хотя связь между ними — вопрос проводки, а не предметной области.
type licenseReportSource struct {
	agent *licenseagent.Agent
	key   string
}

func (s licenseReportSource) LicenseInfo() (hubreport.LicenseInfo, bool) {
	st := s.agent.State()
	if st.Verdict == "" && !st.HasLease {
		return hubreport.LicenseInfo{}, false // ещё ни разу не спрашивали
	}
	info := hubreport.LicenseInfo{
		KeyTail:     licenseKeyTail(s.key),
		State:       st.Verdict,
		Message:     st.Message,
		Enforcement: st.Enforcement,
		Blocked:     st.Blocked(time.Now()),
	}
	if !st.ExpiresAt.IsZero() {
		info.ExpiresAt = st.ExpiresAt.UTC().Format(time.RFC3339)
	}
	if !st.CheckedAt.IsZero() {
		info.CheckedAt = st.CheckedAt.UTC().Format(time.RFC3339)
	}
	return info, true
}

// licenseKeyTail — последняя группа ключа для уведомления на экране: полный
// ключ там не нужен, а хвоста достаточно, чтобы назвать его по телефону.
func licenseKeyTail(key string) string {
	if n := len(key); n >= 5 {
		return key[n-5:]
	}
	return key
}
