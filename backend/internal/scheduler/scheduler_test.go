package scheduler

import (
	"testing"
	"time"

	"ledcast/internal/model"
)

// 2026-06-26 — пятница (Weekday=5); 2026-06-27 — суббота (6).
func at(y, m, d, hh, mm int) time.Time {
	return time.Date(y, time.Month(m), d, hh, mm, 0, 0, time.UTC)
}

func TestWindowActive(t *testing.T) {
	cases := []struct {
		name string
		w    model.Window
		t    time.Time
		want bool
	}{
		{"in window Fri", model.Window{Days: []int{5}, Start: "10:00", End: "12:00"}, at(2026, 6, 26, 11, 0), true},
		{"before window", model.Window{Days: []int{5}, Start: "10:00", End: "12:00"}, at(2026, 6, 26, 9, 0), false},
		{"end exclusive", model.Window{Days: []int{5}, Start: "10:00", End: "12:00"}, at(2026, 6, 26, 12, 0), false},
		{"wrong day", model.Window{Days: []int{6}, Start: "10:00", End: "12:00"}, at(2026, 6, 26, 11, 0), false},
		{"empty days = any day", model.Window{Days: nil, Start: "10:00", End: "12:00"}, at(2026, 6, 27, 11, 0), true},
		// окно через полночь, день относится к началу (пятница 22:00–06:00)
		{"overnight before midnight", model.Window{Days: []int{5}, Start: "22:00", End: "06:00"}, at(2026, 6, 26, 23, 0), true},
		{"overnight after midnight", model.Window{Days: []int{5}, Start: "22:00", End: "06:00"}, at(2026, 6, 27, 5, 0), true},
		{"overnight outside", model.Window{Days: []int{5}, Start: "22:00", End: "06:00"}, at(2026, 6, 27, 7, 0), false},
		{"overnight wrong start day", model.Window{Days: []int{5}, Start: "22:00", End: "06:00"}, at(2026, 6, 26, 21, 0), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := windowActive(c.w, c.t); got != c.want {
				t.Fatalf("windowActive(%+v, %v) = %v, want %v", c.w, c.t, got, c.want)
			}
		})
	}
}

func TestParseHM(t *testing.T) {
	cases := map[string]int{"00:00": 0, "10:30": 630, "23:59": 1439, "bad": -1, "24:00": -1, "10:99": -1}
	for in, want := range cases {
		if got := parseHM(in); got != want {
			t.Errorf("parseHM(%q) = %d, want %d", in, got, want)
		}
	}
}
