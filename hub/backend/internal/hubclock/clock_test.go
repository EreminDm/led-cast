package hubclock

import (
	"testing"
	"time"
)

func TestClockTZAndNow(t *testing.T) {
	c, err := New("Asia/Almaty", 0)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if c.Location().String() != "Asia/Almaty" {
		t.Fatalf("tz: %s", c.Location().String())
	}
	loc, _ := time.LoadLocation("Asia/Almaty")
	if d := c.Now().Sub(time.Now().In(loc)); d > 2*time.Second || d < -2*time.Second {
		t.Fatalf("Now() off by %v", d)
	}
	if c.OffsetSec() != 0 {
		t.Fatalf("offset: %d", c.OffsetSec())
	}
}

func TestClockOffsetShiftsDate(t *testing.T) {
	// +25 часов гарантированно переносит календарную дату на завтра.
	c, err := New("UTC", 25*3600)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	want := time.Now().UTC().Add(25 * time.Hour).Format("2006-01-02")
	if got := c.Today(); got != want {
		t.Fatalf("Today with +25h: got %s want %s", got, want)
	}
	if c.OffsetSec() != 25*3600 {
		t.Fatalf("offset: %d", c.OffsetSec())
	}
}

func TestClockReloadAndBadTZ(t *testing.T) {
	c, _ := New("UTC", 0)

	if err := c.Reload("Europe/Amsterdam", -3600); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if c.Location().String() != "Europe/Amsterdam" || c.OffsetSec() != -3600 {
		t.Fatalf("after reload: tz=%s off=%d", c.Location().String(), c.OffsetSec())
	}

	// Невалидная TZ: New и Reload возвращают ошибку, состояние не меняется.
	if _, err := New("Mars/Olympus", 0); err == nil {
		t.Fatal("New: expected error on bad tz")
	}
	if err := c.Reload("Mars/Olympus", 5); err == nil {
		t.Fatal("Reload: expected error on bad tz")
	}
	if c.Location().String() != "Europe/Amsterdam" || c.OffsetSec() != -3600 {
		t.Fatalf("state mutated after bad reload: tz=%s off=%d", c.Location().String(), c.OffsetSec())
	}
}
