package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// fakeClock — источник времени hub для теста getClock.
type fakeClock struct {
	now time.Time
	tz  string
}

func (f fakeClock) HubNow() time.Time { return f.now }
func (f fakeClock) HubTZ() string     { return f.tz }

type clockResp struct {
	EpochMs int64  `json:"epochMs"`
	TZ      string `json:"tz"`
	Source  string `json:"source"`
}

// В pull-режиме /api/clock отдаёт время hub (offset+TZ) — источник для info-часов.
func TestGetClockHub(t *testing.T) {
	now := time.Date(2026, 7, 8, 15, 4, 5, 0, time.UTC)
	s := &server{d: Deps{HubClock: fakeClock{now: now, tz: "Asia/Almaty"}}}
	rec := httptest.NewRecorder()
	s.getClock(rec, httptest.NewRequest(http.MethodGet, "/api/clock", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d", rec.Code)
	}
	var b clockResp
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatalf("json: %v", err)
	}
	if b.Source != "hub" {
		t.Errorf("source = %q, want hub", b.Source)
	}
	if b.TZ != "Asia/Almaty" {
		t.Errorf("tz = %q, want Asia/Almaty", b.TZ)
	}
	if b.EpochMs != now.UnixMilli() {
		t.Errorf("epochMs = %d, want %d", b.EpochMs, now.UnixMilli())
	}
}

// Без hub — локальные часы: source=local, tz пуст (renderer берёт зону браузера).
func TestGetClockLocal(t *testing.T) {
	s := &server{d: Deps{}}
	before := time.Now().UnixMilli()
	rec := httptest.NewRecorder()
	s.getClock(rec, httptest.NewRequest(http.MethodGet, "/api/clock", nil))
	after := time.Now().UnixMilli()

	var b clockResp
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatalf("json: %v", err)
	}
	if b.Source != "local" {
		t.Errorf("source = %q, want local", b.Source)
	}
	if b.TZ != "" {
		t.Errorf("tz = %q, want empty", b.TZ)
	}
	if b.EpochMs < before || b.EpochMs > after {
		t.Errorf("epochMs %d not in [%d,%d]", b.EpochMs, before, after)
	}
}
