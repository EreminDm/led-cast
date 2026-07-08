//go:build !windows

package transfer

import "syscall"

// freeBytes возвращает свободное место (в байтах) на ФС, содержащей path.
func freeBytes(path string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return int64(uint64(st.Bavail) * uint64(st.Bsize)), nil
}
