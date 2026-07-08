//go:build windows

package transfer

// freeBytes на Windows не реализован через syscall.Statfs — возвращаем -1,
// что означает «проверку места пропустить» (см. Manager.checkDisk).
func freeBytes(string) (int64, error) {
	return -1, nil
}
