package hubreport

import (
	"ledcast/internal/store"
	"ledcast/internal/transfer"
)

// StoreHealth реализует HealthSource поверх store + свободного места медиатеки.
type StoreHealth struct {
	store    *store.Store
	mediaDir string
}

// NewStoreHealth собирает health-источник.
func NewStoreHealth(st *store.Store, mediaDir string) StoreHealth {
	return StoreHealth{store: st, mediaDir: mediaDir}
}

// DiskFreeBytes — свободное место на ФС медиатеки; -1 если не определить.
func (h StoreHealth) DiskFreeBytes() int64 {
	free, err := transfer.FreeBytes(h.mediaDir)
	if err != nil {
		return -1
	}
	return free
}

// TransfersActive — число незавершённых передач (spec_3).
func (h StoreHealth) TransfersActive() int {
	n, err := h.store.CountActiveTransfers()
	if err != nil {
		return 0
	}
	return n
}
