// Package notify — best-effort nudge-слой над Core NATS (spec_7.3). Hub на
// изменение плана pull-плеера публикует крошечный «будильник» ledcast.pl.<id> =
// {revision,reason,at}; плеер по нему идёт за бандлом по HTTP (spec_7.2/7.4).
//
// Авторитетный канал — HTTP; NATS лишь снижает задержку. Потеря nudge (экран
// оффлайн) не теряет план: плеер догонит поллингом. Поэтому Core NATS, без
// JetStream, а пустой --nats-url даёт no-op Notifier (nudges выключены).
package notify

import "regexp"

// Notifier публикует nudge затронутым pull-плеерам. Все методы best-effort и
// неблокирующие: ошибка публикации логируется, но не прерывает операцию hub.
type Notifier interface {
	// NudgePlayer шлёт nudge конкретному плееру с уже известной revision.
	NudgePlayer(playerID, revision, reason string)
	// NudgePlayers шлёт nudge каждому id (revision резолвится из плана, 7.2).
	// Не-pull плееры пропускаются реализацией.
	NudgePlayers(ids []string, reason string)
	// NudgeFleet шлёт nudge всем pull-плеерам (окно сдвинулось: ролловер/settings).
	NudgeFleet(reason string)
	// Close закрывает соединение (для nats — дренаж и disconnect).
	Close()
}

// Причины nudge — для наблюдаемости (spec_7.3 §3).
const (
	ReasonCampaignChange = "campaign_change"
	ReasonRollover       = "rollover"
	ReasonSettings       = "settings"
	ReasonManual         = "manual"
)

// subjectPrefix — пространство серии spec_7; плеер подписан на ledcast.pl.<id>.
const subjectPrefix = "ledcast.pl."

// SubjectFor возвращает NATS-subject плана плеера.
func SubjectFor(playerID string) string { return subjectPrefix + playerID }

// subjectSafeRe — id, безопасный как уровень NATS-subject (без '.', '*', '>').
var subjectSafeRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// ValidPlayerID сообщает, годится ли id как subject-уровень (обязательно для
// pull: id уходит в ledcast.pl.<id>). Пустой id — невалиден.
func ValidPlayerID(id string) bool { return subjectSafeRe.MatchString(id) }

// PlanSource отдаёт revision текущего плана pull-плееров (обёртка над
// CompileBundle, 7.2). Инъектируется в nats-Notifier, чтобы пакет notify не знал
// про store/hubclock напрямую.
type PlanSource interface {
	// PullPlayerRevision — revision плана pull-плеера; ok=false если плеер не
	// найден, не в pull-режиме или план не собрался.
	PullPlayerRevision(playerID string) (revision string, ok bool)
	// PullPlayerIDs — id всех pull-плееров реестра.
	PullPlayerIDs() []string
}

// nop — Notifier-заглушка (пустой --nats-url): nudges выключены, поллинг живёт.
type nop struct{}

// Nop возвращает no-op Notifier.
func Nop() Notifier { return nop{} }

func (nop) NudgePlayer(string, string, string) {}
func (nop) NudgePlayers([]string, string)      {}
func (nop) NudgeFleet(string)                  {}
func (nop) Close()                             {}
