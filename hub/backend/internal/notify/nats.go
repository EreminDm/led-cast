package notify

import (
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/nats-io/nats.go"
)

// Config — параметры подключения публикатора hub к NATS (spec_7.3 §6).
type Config struct {
	URL   string // напр. tls://nats.example.com:4222; пусто = no-op
	Creds string // путь к creds-файлу (nkey/JWT) публикатора
	Token string // альтернатива creds — токен (простой деплой)
	// DualPublish дублирует nudge в старый subject без сегмента клиента
	// (spec_18 §6.6.2). Нужен, пока парк не перепровижинен: иначе выкат тихо
	// ломает nudge у ещё не обновлённых экранов.
	DualPublish bool
}

// natsNotifier — реализация Notifier поверх Core NATS.
type natsNotifier struct {
	nc          *nats.Conn
	src         PlanSource
	logger      *slog.Logger
	dualPublish bool
}

// nudge — payload сообщения ledcast.<tenant>.pl.<id> (spec_7.3 §3).
type nudge struct {
	Revision string `json:"revision"`
	Reason   string `json:"reason"`
	At       string `json:"at"` // RFC3339 UTC — момент публикации
}

// New подключается к NATS по cfg и возвращает Notifier. Пустой cfg.URL → Nop
// (nudges выключены — брокер опционален для корректности). Соединение
// авто-reconnect'ится средствами nats.go; публикация нефатальна.
func New(cfg Config, src PlanSource, logger *slog.Logger) (Notifier, error) {
	if cfg.URL == "" {
		return Nop(), nil
	}
	if logger == nil {
		logger = slog.Default()
	}
	opts := []nats.Option{
		nats.Name("ledcast-hub"),
		// NATS опционален для корректности (spec_7.3 §2): недоступный на старте
		// брокер не роняет hub — соединение устанавливается и переустанавливается
		// в фоне, а поллинг (7.4) работает независимо.
		nats.RetryOnFailedConnect(true),
		nats.MaxReconnects(-1), // бесконечный reconnect: hub долгоживущий
		nats.ReconnectWait(2 * time.Second),
		nats.DisconnectErrHandler(func(_ *nats.Conn, err error) {
			logger.Warn("nats disconnected", "err", err)
		}),
		nats.ReconnectHandler(func(nc *nats.Conn) {
			logger.Info("nats reconnected", "url", nc.ConnectedUrl())
		}),
		// Асинхронные ошибки брокера. Без этого обработчика они пропадают
		// бесследно: nats.go сообщает о нарушении прав НЕ через возврат
		// Publish (тот всегда nil), а сюда.
		//
		// Именно так и вышло при выкате spec_18: у хаба остались права
		// публикации только на старую схему (ledcast.pl.>), каждый nudge в
		// ledcast.<tenant>.pl.<id> отбрасывался брокером, а хаб считал, что
		// разослал. Обнаружилось только подпиской со стороны. Такое обязано
		// кричать в лог.
		nats.ErrorHandler(func(_ *nats.Conn, sub *nats.Subscription, err error) {
			subject := ""
			if sub != nil {
				subject = sub.Subject
			}
			if errors.Is(err, nats.ErrPermissionViolation) {
				logger.Error("NATS ОТКАЗАЛ В ПРАВАХ — nudge не доходит до экранов;"+
					" проверьте права пользователя hub (nsc describe user --account APP --name hub)",
					"subject", subject, "err", err)
				return
			}
			logger.Error("ошибка NATS", "subject", subject, "err", err)
		}),
	}
	switch {
	case cfg.Creds != "":
		opts = append(opts, nats.UserCredentials(cfg.Creds))
	case cfg.Token != "":
		opts = append(opts, nats.Token(cfg.Token))
	}
	nc, err := nats.Connect(cfg.URL, opts...)
	if err != nil {
		return nil, err // конфиг-ошибка (кривой URL/creds), а не недоступный сервер
	}
	if nc.IsConnected() {
		logger.Info("nats connected", "url", nc.ConnectedUrl())
	} else {
		logger.Warn("nats not yet reachable — connecting in background", "url", cfg.URL)
	}
	if cfg.DualPublish {
		logger.Warn("двойная публикация nudge включена — переходный период spec_18 §6.6.2;" +
			" снять после перепровижининга всего парка")
	}
	return &natsNotifier{nc: nc, src: src, logger: logger, dualPublish: cfg.DualPublish}, nil
}

// publish отправляет один nudge; ошибки best-effort (лог, без прерывания).
func (n *natsNotifier) publish(playerID, revision, reason string) {
	if revision == "" {
		return
	}
	payload, err := json.Marshal(nudge{Revision: revision, Reason: reason, At: time.Now().UTC().Format(time.RFC3339)})
	if err != nil {
		n.logger.Warn("nudge marshal failed", "player", playerID, "err", err)
		return
	}
	tenant := n.src.TenantOfPlayer(playerID)
	if tenant == "" {
		n.logger.Warn("nudge пропущен: у экрана нет клиента", "player", playerID)
		return
	}
	if err := n.nc.Publish(SubjectFor(tenant, playerID), payload); err != nil {
		n.logger.Warn("nudge publish failed", "player", playerID, "reason", reason, "err", err)
		return
	}
	// Переходный период (spec_18 §6.6.2): экран, ещё не перепровижиненный,
	// подписан на старый subject. Публикуем в оба, пока флаг включён; снимать
	// его — отдельным осознанным шагом после перепровижининга всего парка.
	if n.dualPublish {
		if err := n.nc.Publish(LegacySubjectFor(playerID), payload); err != nil {
			n.logger.Warn("legacy nudge publish failed", "player", playerID, "err", err)
		}
	}
	n.logger.Debug("nudge published", "player", playerID, "tenant", tenant,
		"reason", reason, "revision", revision)
}

func (n *natsNotifier) NudgePlayer(playerID, revision, reason string) {
	n.publish(playerID, revision, reason)
}

func (n *natsNotifier) NudgePlayers(ids []string, reason string) {
	for _, id := range ids {
		if rev, ok := n.src.PullPlayerRevision(id); ok {
			n.publish(id, rev, reason)
		}
	}
}

func (n *natsNotifier) NudgeTenant(tenantID, reason string) {
	for _, id := range n.src.PullPlayerIDsFor(tenantID) {
		if rev, ok := n.src.PullPlayerRevision(id); ok {
			n.publish(id, rev, reason)
		}
	}
}

func (n *natsNotifier) Close() {
	if n.nc != nil {
		_ = n.nc.Drain() // дослать буфер перед disconnect
	}
}
