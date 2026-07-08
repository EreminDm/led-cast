package store

import (
	"path/filepath"
	"testing"

	"ledcasthub/internal/model"
)

func TestSettingsDefaultsAndRoundTrip(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	// Дефолты из миграции 0006.
	got, err := db.GetSettings()
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.TZ != model.DefaultTZ || got.ClockOffsetSec != 0 {
		t.Fatalf("defaults: got %+v", got)
	}

	// Round-trip валидной TZ + offset.
	if err := db.SetSettings(model.Settings{TZ: "Europe/Amsterdam", ClockOffsetSec: -120}); err != nil {
		t.Fatalf("set: %v", err)
	}
	got, _ = db.GetSettings()
	if got.TZ != "Europe/Amsterdam" || got.ClockOffsetSec != -120 {
		t.Fatalf("round-trip: got %+v", got)
	}

	// Невалидная TZ отклоняется, значение не меняется.
	if err := db.SetSettings(model.Settings{TZ: "Mars/Olympus", ClockOffsetSec: 5}); err != ErrBadTimezone {
		t.Fatalf("expected ErrBadTimezone, got %v", err)
	}
	got, _ = db.GetSettings()
	if got.TZ != "Europe/Amsterdam" || got.ClockOffsetSec != -120 {
		t.Fatalf("after bad tz mutated: %+v", got)
	}
}

func TestPullSettingsRoundTripAndNormalize(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	// Дефолты pull-настроек: пустой URL, горизонт 8.
	got, _ := db.GetSettings()
	if got.PublicBaseURL != "" || got.PlanHorizonDays != model.DefaultPlanHorizonDays {
		t.Fatalf("pull defaults: %+v", got)
	}

	// Хвостовой слэш URL обрезается; горизонт округляется в диапазон.
	if err := db.SetSettings(model.Settings{TZ: "UTC", PublicBaseURL: "https://hub.example.com/", PlanHorizonDays: 14}); err != nil {
		t.Fatalf("set: %v", err)
	}
	got, _ = db.GetSettings()
	if got.PublicBaseURL != "https://hub.example.com" || got.PlanHorizonDays != 14 {
		t.Fatalf("round-trip: %+v", got)
	}

	// Горизонт < 1 → дефолт; > max → cap.
	if err := db.SetSettings(model.Settings{TZ: "UTC", PlanHorizonDays: 0}); err != nil {
		t.Fatal(err)
	}
	if got, _ = db.GetSettings(); got.PlanHorizonDays != model.DefaultPlanHorizonDays {
		t.Fatalf("clamp low: %d", got.PlanHorizonDays)
	}
	if err := db.SetSettings(model.Settings{TZ: "UTC", PlanHorizonDays: 999}); err != nil {
		t.Fatal(err)
	}
	if got, _ = db.GetSettings(); got.PlanHorizonDays != model.MaxPlanHorizonDays {
		t.Fatalf("clamp high: %d", got.PlanHorizonDays)
	}
}
