package hubagent

import (
	"encoding/json"
	"time"
)

// loadLoc парсит IANA-TZ; пустая/битая → nil (вызывающий оставляет прежнюю).
func loadLoc(tz string) *time.Location {
	if tz == "" {
		return nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil
	}
	return loc
}

// offsetFromUTC вычисляет offset = serverUTC − localNow по метке времени hub в UTC
// (RFC3339). ok=false, если метка не парсится.
func offsetFromUTC(utc string) (time.Duration, bool) {
	if utc == "" {
		return 0, false
	}
	t, err := time.Parse(time.RFC3339, utc)
	if err != nil {
		return 0, false
	}
	return time.Until(t), true
}

// parseServerTime разбирает ответ GET /api/time (spec_7.1 §5.1).
func parseServerTime(raw []byte) (ServerTime, error) {
	var st ServerTime
	err := json.Unmarshal(raw, &st)
	return st, err
}
