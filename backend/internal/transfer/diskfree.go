package transfer

// FreeBytes — свободное место (в байтах) на ФС, содержащей path. Экспортированная
// обёртка над per-OS freeBytes для health-репорта плеера (spec_7.7).
func FreeBytes(path string) (int64, error) { return freeBytes(path) }
