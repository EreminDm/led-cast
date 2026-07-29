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
	// NudgeTenant шлёт nudge pull-плеерам ОДНОГО клиента (окно сдвинулось:
	// ролловер/settings).
	//
	// Метода, будящего весь физический парк, здесь нет намеренно (spec_18
	// §6.6.1): он уходил мимо Scoped, и кнопка «Раздать» у одного клиента
	// поднимала экраны всех остальных. Владельцу для ролловера доступен обход
	// по тенантам — это явный цикл, а не одна незаметная строка.
	NudgeTenant(tenantID, reason string)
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

// Пространство subject'ов серии spec_7 с сегментом клиента (spec_18 §6.6.2).
//
// Было: ledcast.pl.<id> — и креды выдавались на подписку ledcast.pl.>, то есть
// НА ВЕСЬ ПАРК. Экран клиента B, имея свои же креды, подписывался на subject
// любого экрана клиента A и узнавал, какие экраны у конкурента есть, когда у
// них меняется план и по какой причине. Для наружной рекламы это коммерческий
// сигнал, а не техническая мелочь.
//
// Стало: ledcast.<tenant>.pl.<id>, а креды выдаются на ledcast.<tenant>.pl.>.
// Граница проведена по клиенту, а не по экрану: per-player креды потребовали бы
// чеканить и ротировать их на каждый экран ради защиты клиента от самого себя.
const (
	subjectRoot   = "ledcast."
	subjectPlayer = ".pl."
	// legacyPrefix — схема до spec_18. Публикуется параллельно на переходный
	// период, пока парк не перепровижинен.
	legacyPrefix = "ledcast.pl."
)

// SubjectFor возвращает NATS-subject плана плеера в контуре клиента.
func SubjectFor(tenantID, playerID string) string {
	return subjectRoot + tenantID + subjectPlayer + playerID
}

// LegacySubjectFor — subject старой схемы (без сегмента клиента).
//
// Нужен только на переходный период: экран, ещё не перепровижиненный, подписан
// на него, и без параллельной публикации выкат тихо ломает nudge. Проявилось бы
// это как «планы стали приезжать с задержкой в полчаса» — по такой жалобе
// причину не найти.
func LegacySubjectFor(playerID string) string { return legacyPrefix + playerID }

// subjectSafeRe — id, безопасный как уровень NATS-subject (без '.', '*', '>').
var subjectSafeRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// ValidPlayerID сообщает, годится ли id как subject-уровень (обязательно для
// pull: id уходит в ledcast.<tenant>.pl.<id>). Пустой id — невалиден.
func ValidPlayerID(id string) bool { return subjectSafeRe.MatchString(id) }

// PlanSource отдаёт revision текущего плана pull-плееров (обёртка над
// CompileBundle, 7.2). Инъектируется в nats-Notifier, чтобы пакет notify не знал
// про store/hubclock напрямую.
type PlanSource interface {
	// PullPlayerRevision — revision плана pull-плеера; ok=false если плеер не
	// найден, не в pull-режиме или план не собрался.
	PullPlayerRevision(playerID string) (revision string, ok bool)
	// PullPlayerIDsFor — id pull-плееров одного клиента.
	PullPlayerIDsFor(tenantID string) []string
	// TenantOfPlayer — клиент-владелец экрана; пусто, если экран неизвестен.
	// Нужен, чтобы собрать subject: он теперь несёт сегмент клиента (§6.6.2).
	TenantOfPlayer(playerID string) string
}

// nop — Notifier-заглушка (пустой --nats-url): nudges выключены, поллинг живёт.
type nop struct{}

// Nop возвращает no-op Notifier.
func Nop() Notifier { return nop{} }

func (nop) NudgePlayer(string, string, string) {}
func (nop) NudgePlayers([]string, string)      {}
func (nop) NudgeTenant(string, string)         {}
func (nop) Close()                             {}
