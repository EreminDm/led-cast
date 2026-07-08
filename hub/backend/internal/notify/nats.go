package notify

import (
	"encoding/json"
	"log/slog"
	"time"

	"github.com/nats-io/nats.go"
)

// Config — параметры подключения публикатора hub к NATS (spec_7.3 §6).
type Config struct {
	URL   string // напр. tls://nats.example.com:4222; пусто = no-op
	Creds string // путь к creds-файлу (nkey/JWT) публикатора
	Token string // альтернатива creds — токен (простой деплой)
}

// natsNotifier — реализация Notifier поверх Core NATS.
type natsNotifier struct {
	nc     *nats.Conn
	src    PlanSource
	logger *slog.Logger
}

// nudge — payload сообщения ledcast.pl.<id> (spec_7.3 §3).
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
	return &natsNotifier{nc: nc, src: src, logger: logger}, nil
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
	if err := n.nc.Publish(SubjectFor(playerID), payload); err != nil {
		n.logger.Warn("nudge publish failed", "player", playerID, "reason", reason, "err", err)
		return
	}
	n.logger.Debug("nudge published", "player", playerID, "reason", reason, "revision", revision)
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

func (n *natsNotifier) NudgeFleet(reason string) {
	for _, id := range n.src.PullPlayerIDs() {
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
