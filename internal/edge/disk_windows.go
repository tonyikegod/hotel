package edge

import (
	"path/filepath"
	"syscall"
	"unsafe"
)

func diskSpace(dir string) (uint64, bool) {
	path, err := filepath.Abs(dir)
	if err != nil {
		return 0, false
	}
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, false
	}
	var free uint64
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")
	ok, _, _ := proc.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&free)), 0, 0)
	return free, ok != 0
}
