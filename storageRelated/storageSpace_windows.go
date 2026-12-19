//go:build windows

package storageRelated

import (
	"syscall"
	"unsafe"
)

var (
	kernel32                = syscall.NewLazyDLL("kernel32.dll")
	procGetDiskFreeSpaceExW = kernel32.NewProc("GetDiskFreeSpaceExW")
)

// freeDiskBytes returns available bytes for the calling user on the volume
// containing dir, via GetDiskFreeSpaceExW.
func freeDiskBytes(dir string) (uint64, bool) {
	p, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return 0, false
	}
	var freeAvailableForUser, totalNumberOfBytes, totalFreeNumberOfBytes uint64
	r, _, _ := procGetDiskFreeSpaceExW.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&freeAvailableForUser)),
		uintptr(unsafe.Pointer(&totalNumberOfBytes)),
		uintptr(unsafe.Pointer(&totalFreeNumberOfBytes)),
	)
	if r == 0 {
		return 0, false
	}
	return freeAvailableForUser, true
}
