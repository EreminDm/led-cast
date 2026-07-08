// Package player — идентичность инстанса плеера (spec_5 §4): id и name из
// конфиг-файла / флагов / env, с фолбэком на hostname.
package player

import (
	"encoding/json"
	"os"
)

// Identity — кто этот плеер (снапшотится в каждое событие аналитики).
type Identity struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Resolve вычисляет идентичность по приоритету:
// hostname (дефолт) < player.json < env < флаги (выше всех).
func Resolve(configPath, flagID, flagName string) Identity {
	host, _ := os.Hostname()
	if host == "" {
		host = "ledcast"
	}
	id, name := host, host

	if configPath != "" {
		if b, err := os.ReadFile(configPath); err == nil {
			var c Identity
			if json.Unmarshal(b, &c) == nil {
				if c.ID != "" {
					id = c.ID
				}
				if c.Name != "" {
					name = c.Name
				}
			}
		}
	}
	if v := os.Getenv("LEDCAST_PLAYER_ID"); v != "" {
		id = v
	}
	if v := os.Getenv("LEDCAST_PLAYER_NAME"); v != "" {
		name = v
	}
	if flagID != "" {
		id = flagID
	}
	if flagName != "" {
		name = flagName
	}
	return Identity{ID: id, Name: name}
}
