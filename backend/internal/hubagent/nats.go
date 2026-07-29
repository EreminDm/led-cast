package hubagent

import (
	"context"
	"time"

	"github.com/nats-io/nats.go"
)

// legacySubjectFor — subject плана плеера по схеме ДО spec_18.
//
// Используется, только когда хаб не прислал subject в провижн-бандле, — то
// есть на парке, поднятом до многоклиентности. Хаб на переходный период
// публикует в оба subject'а, поэтому такой экран продолжает получать nudge.
func legacySubjectFor(playerID string) string { return "ledcast.pl." + playerID }

// connectNATS подписывает агента на свой nudge-subject (spec_7.3). Пустой
// NATSURL или ошибка коннекта → чистый поллинг (nudge недоступен, не критично).
// Каждый nudge и каждый reconnect дают kick() (забрать план по HTTP).
func (a *Agent) connectNATS(ctx context.Context) {
	if a.cfg.NATSURL == "" {
		a.log.Info("hub-agent: NATS disabled — HTTP polling only")
		return
	}
	opts := []nats.Option{
		nats.Name("ledcast-player-" + a.cfg.PlayerID),
		nats.RetryOnFailedConnect(true), // недоступный брокер не мешает старту
		nats.MaxReconnects(-1),
		nats.ReconnectWait(2 * time.Second),
		nats.DisconnectErrHandler(func(_ *nats.Conn, err error) {
			a.log.Warn("hub-agent: nats disconnected", "err", err)
		}),
		nats.ReconnectHandler(func(nc *nats.Conn) {
			// После разрыва план мог измениться — догоняем по HTTP.
			a.log.Info("hub-agent: nats reconnected", "url", nc.ConnectedUrl())
			a.kick()
		}),
	}
	if a.cfg.NATSCreds != "" {
		opts = append(opts, nats.UserCredentials(a.cfg.NATSCreds))
	}
	nc, err := nats.Connect(a.cfg.NATSURL, opts...)
	if err != nil {
		a.log.Warn("hub-agent: nats connect failed — polling only", "err", err)
		return
	}
	// Subject берём тот, что выдал хаб: он несёт сегмент клиента, а креды
	// клиента не дают подписаться на чужой контур (spec_18 §6.6.2).
	subj := a.cfg.NATSSubject
	if subj == "" {
		subj = legacySubjectFor(a.cfg.PlayerID)
		a.log.Warn("hub-agent: subject не задан — старая схема; перепровижиньте экран (spec_18 §6.6.2)",
			"subject", subj)
	}
	if _, err := nc.Subscribe(subj, func(_ *nats.Msg) {
		// Источник истины — HTTP: nudge лишь будит забор бандла.
		a.kick()
	}); err != nil {
		a.log.Warn("hub-agent: nats subscribe failed — polling only", "subject", subj, "err", err)
		nc.Close()
		return
	}
	a.nc = nc
	a.log.Info("hub-agent: nats subscribed", "subject", subj, "connected", nc.IsConnected())

	// Закрыть соединение при отмене контекста.
	go func() {
		<-ctx.Done()
		_ = nc.Drain()
	}()
}
