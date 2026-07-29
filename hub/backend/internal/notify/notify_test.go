package notify

import "testing"

func TestValidPlayerID(t *testing.T) {
	good := []string{"p5", "ekran-5-abaya", "screen_1", "AB-cd_9"}
	bad := []string{"", "bad.id", "a b", "звезда", "a.b.c", "a*b", "x>y", "a/b"}
	for _, id := range good {
		if !ValidPlayerID(id) {
			t.Errorf("expected %q valid", id)
		}
	}
	for _, id := range bad {
		if ValidPlayerID(id) {
			t.Errorf("expected %q invalid", id)
		}
	}
}

func TestSubjectFor(t *testing.T) {
	// Subject несёт сегмент клиента (spec_18 §6.6.2): креды клиента не дают
	// подписаться на чужой контур.
	if got := SubjectFor("t_ABC", "p5"); got != "ledcast.t_ABC.pl.p5" {
		t.Fatalf("subject: %q", got)
	}
	// Старая схема остаётся доступной на переходный период: без параллельной
	// публикации выкат тихо ломает nudge у ещё не перепровижиненных экранов.
	if got := LegacySubjectFor("p5"); got != "ledcast.pl.p5" {
		t.Fatalf("legacy subject: %q", got)
	}
}

func TestNopNotifierNoPanic(t *testing.T) {
	n := Nop()
	// Все методы безопасны и ничего не делают (нет NATS-соединения).
	n.NudgePlayer("p5", "rev", ReasonManual)
	n.NudgePlayers([]string{"p5"}, ReasonCampaignChange)
	n.NudgeTenant("t_TEST", ReasonRollover)
	n.Close()
}
