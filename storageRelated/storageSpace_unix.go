//go:build !windows

package storageRelated

import "syscall"

// freeDiskBytes returns available bytes (for unprivileged users) on the
// filesystem holding dir, via statfs.
func freeDiskBytes(dir string) (uint64, bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, false
	}
	return st.Bavail * uint64(st.Bsize), true
}
